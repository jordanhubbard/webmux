//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type fixture struct {
	path             string
	mu               sync.Mutex
	calls            []string
	afterReply       func(*websocket.Conn, string)
	initializeResult json.RawMessage
}

func TestNativeStatusProjectionIsBoundedAndExcludedFromCatalogIdentity(t *testing.T) {
	base := `{"id":"owned","cwd":"/owned","createdAt":42,"threadSource":null,"ephemeral":false`
	var canonical []byte
	for _, test := range []struct{ raw, want string }{
		{"", "unknown"}, {`,"status":null`, "unknown"},
		{`,"status":{"type":"active","activeFlags":["waitingOnApproval"]}`, "active"},
		{`,"status":{"type":"idle"}`, "idle"},
		{`,"status":{"type":"notLoaded"}`, "notLoaded"},
		{`,"status":{"type":"systemError"}`, "systemError"},
		{`,"status":{"type":"future"}`, "unknown"},
		{`,"status":{"type":true}`, "unknown"},
		{`,"status":{"TYPE":"active"}`, "unknown"},
		{`,"status":{"type":"active","Type":"idle"}`, "unknown"},
		{`,"status":"active"`, "unknown"},
	} {
		var thread Thread
		if err := json.Unmarshal([]byte(base+test.raw+`}`), &thread); err != nil {
			t.Fatal(err)
		}
		if thread.ObservedStatus() != test.want {
			t.Fatalf("wrong projection for %s", test.raw)
		}
		raw, err := json.Marshal(thread)
		if err != nil {
			t.Fatal(err)
		}
		if canonical == nil {
			canonical = raw
		}
		if string(raw) != string(canonical) {
			t.Fatal("runtime activity changed catalog identity")
		}
	}
}

func daemon(t *testing.T, respond func(string, map[string]json.RawMessage) string) *fixture {
	t.Helper()
	root, err := os.MkdirTemp("", "webmux-codex-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	f := &fixture{path: filepath.Join(root, "daemon.sock")}
	listener, err := net.Listen("unix", f.path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(f.path, 0600); err != nil {
		t.Fatal(err)
	}
	var connsMu sync.Mutex
	var conns []*websocket.Conn
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rpc" {
			http.NotFound(w, r)
			return
		}
		c, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		connsMu.Lock()
		conns = append(conns, c)
		connsMu.Unlock()
		defer c.Close()
		for {
			var request map[string]json.RawMessage
			if c.ReadJSON(&request) != nil {
				return
			}
			var method string
			json.Unmarshal(request["method"], &method)
			f.mu.Lock()
			f.calls = append(f.calls, method)
			f.mu.Unlock()
			if method == "initialized" {
				continue
			}
			if method == "initialize" {
				f.mu.Lock()
				result := append(json.RawMessage(nil), f.initializeResult...)
				f.mu.Unlock()
				if len(result) == 0 {
					result = json.RawMessage(`{"userAgent":"fixture"}`)
				}
				reply, _ := json.Marshal(map[string]any{"id": 1, "result": result})
				c.WriteMessage(websocket.TextMessage, reply)
				continue
			}
			raw := respond(method, request)
			if raw == "fixture:notification-flood" {
				for i := 0; i < maxNotifications+1; i++ {
					if c.WriteMessage(websocket.TextMessage, []byte(`{"method":"thread/changed","params":{}}`)) != nil {
						return
					}
				}
				continue
			}
			if raw != "" {
				if c.WriteMessage(websocket.TextMessage, []byte(raw)) != nil {
					return
				}
				f.mu.Lock()
				after := f.afterReply
				f.mu.Unlock()
				if after != nil {
					after(c, method)
				}
			}
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() {
		server.Close()
		connsMu.Lock()
		defer connsMu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return f
}
func (f *fixture) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}
func dial(t *testing.T, f *fixture) *Client {
	t.Helper()
	c, e := Dial(context.Background(), f.path)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

const threadJSON = `{"id":"thread-1","sessionId":"tree-other","cwd":"/owned","createdAt":12,"threadSource":"user","ephemeral":false,"name":"Fixture","status":{"type":"active"},"turns":[{"private":"ignored"}]}`

func TestMetadataWireIsBoundedAndDoesNotResume(t *testing.T) {
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		var params map[string]any
		json.Unmarshal(r["params"], &params)
		switch method {
		case "thread/list":
			if params["limit"] != float64(metadataPageSize) || params["archived"] != false || params["cursor"] != "next" {
				t.Errorf("unexpected list params: %v", params)
			}
			return `{"id":2,"result":{"data":[` + threadJSON + `],"nextCursor":null}}`
		case "thread/read":
			if !reflect.DeepEqual(params, map[string]any{"threadId": "thread-1", "includeTurns": false}) {
				t.Errorf("unexpected read params")
			}
			return `{"id":3,"result":{"thread":` + threadJSON + `}}`
		}
		t.Errorf("unexpected method %s", method)
		return ""
	})
	c := dial(t, f)
	page, e := c.List(context.Background(), "next")
	if e != nil || len(page.Data) != 1 {
		t.Fatalf("list: %v", e)
	}
	th, e := c.ReadThread(context.Background(), "thread-1")
	if e != nil || th.ID != "thread-1" {
		t.Fatalf("read: %v", e)
	}
	encoded, _ := json.Marshal(th)
	for _, field := range []string{"status", "active", "sessionId", "tree-other", "turns", "private"} {
		if strings.Contains(string(encoded), field) {
			t.Errorf("unexpected projected field %s", field)
		}
	}
	if !reflect.DeepEqual(f.methods(), []string{"initialize", "initialized", "thread/list", "thread/read"}) {
		t.Fatal(f.methods())
	}
}

func TestMalformedNativeRepliesCloseWithoutReplay(t *testing.T) {
	cases := map[string]string{
		"missing-source":      `{"id":2,"result":{"data":[{"id":"x","cwd":"/owned","createdAt":1}],"nextCursor":null}}`,
		"missing-created":     `{"id":2,"result":{"data":[{"id":"x","cwd":"/owned","threadSource":"user"}],"nextCursor":null}}`,
		"oversized":           strings.Repeat("x", maxMessage+1),
		"notification-flood":  "fixture:notification-flood",
		"wrong-id":            `{"id":9,"result":{"data":[],"nextCursor":null}}`,
		"duplicate-id":        `{"id":2,"id":2,"result":{"data":[],"nextCursor":null}}`,
		"both-result-error":   `{"id":2,"result":{},"error":{}}`,
		"null-result":         `{"id":2,"result":null}`,
		"missing-page":        `{"id":2,"result":{}}`,
		"duplicate-native-id": `{"id":2,"result":{"data":[` + threadJSON + `,` + threadJSON + `],"nextCursor":null}}`,
		"wrong-native-kind":   `{"id":2,"result":{"data":[{"id":"x","cwd":"relative","createdAt":1}],"nextCursor":null}}`,
		"approval-request":    `{"id":77,"method":"item/permissions/requestApproval","params":{}}`,
		"duplicate-nested":    `{"id":2,"result":{"data":[],"data":[],"nextCursor":null}}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			f := daemon(t, func(string, map[string]json.RawMessage) string { return raw })
			c := dial(t, f)
			if _, e := c.List(context.Background(), ""); e == nil {
				t.Fatal("accepted invalid native reply")
			}
			if _, e := c.List(context.Background(), ""); e == nil {
				t.Fatal("reused closed connection")
			}
			methods := f.methods()
			n := 0
			for _, m := range methods {
				if m == "thread/list" {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("replayed request: %v", methods)
			}
		})
	}
}

func TestTimeoutAndCancellationDoNotReplay(t *testing.T) {
	for _, cancelFirst := range []bool{false, true} {
		t.Run(map[bool]string{true: "pre-cancel", false: "in-flight"}[cancelFirst], func(t *testing.T) {
			f := daemon(t, func(string, map[string]json.RawMessage) string { return "" })
			c := dial(t, f)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
			defer cancel()
			if cancelFirst {
				cancel()
			}
			start := time.Now()
			if _, e := c.List(ctx, ""); e == nil {
				t.Fatal("accepted missing response")
			}
			if time.Since(start) > time.Second {
				t.Fatal("ignored cancellation")
			}
			if cancelFirst {
				for _, method := range f.methods() {
					if method == "thread/list" {
						t.Fatal("pre-cancelled read dispatched")
					}
				}
				return
			}
			if _, e := c.List(context.Background(), ""); e == nil {
				t.Fatal("connection survived uncertain request")
			}
		})
	}
}

func TestIdentityAndSocketSecurity(t *testing.T) {
	f := daemon(t, func(string, map[string]json.RawMessage) string {
		return `{"id":3,"result":{"thread":` + threadJSON + `}} `
	})
	c := dial(t, f)
	if _, e := c.ReadThread(context.Background(), "another-id"); !errors.Is(e, ErrProtocol) {
		t.Fatalf("accepted wrong native thread: %v", e)
	}
	if e := os.Chmod(f.path, 0666); e != nil {
		t.Fatal(e)
	}
	if _, e := Dial(context.Background(), f.path); !errors.Is(e, ErrUnavailable) {
		t.Fatalf("accepted writable socket: %v", e)
	}
}

func TestProtectedSymlinkAndReplacement(t *testing.T) {
	f := daemon(t, func(string, map[string]json.RawMessage) string {
		return `{"id":2,"result":{"data":[],"nextCursor":null}}`
	})
	link := filepath.Join(filepath.Dir(f.path), "control.sock")
	if e := os.Symlink(f.path, link); e != nil {
		t.Fatal(e)
	}
	c, e := Dial(context.Background(), link)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if _, e = c.List(context.Background(), ""); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(link); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(filepath.Join(filepath.Dir(f.path), "missing"), link); e != nil {
		t.Fatal(e)
	}
	if _, e = c.List(context.Background(), ""); !errors.Is(e, ErrUnavailable) {
		t.Fatal("accepted replaced endpoint")
	}
	n := 0
	for _, m := range f.methods() {
		if m == "thread/list" {
			n++
		}
	}
	if n != 1 {
		t.Fatal("dispatched after endpoint replacement")
	}
}

func TestNoArbitraryRPCAndNotificationFlood(t *testing.T) {
	f := daemon(t, func(string, map[string]json.RawMessage) string {
		return `{"method":"thread/status/changed","params":{}}`
	})
	c := dial(t, f)
	var result any
	if e := c.call(context.Background(), 8, "turn/start", map[string]any{}, &result); !errors.Is(e, ErrProtocol) {
		t.Fatal("arbitrary RPC accepted")
	}
	for _, m := range f.methods() {
		if m == "turn/start" {
			t.Fatal("mutation dispatched")
		}
	}
	// Use an explicit short deadline: one notification cannot keep the read alive.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, e := c.List(ctx, ""); e == nil {
		t.Fatal("notification accepted as inventory")
	}
}

func TestUniqueJSON(t *testing.T) {
	for _, raw := range []string{`{"a":1,"a":2}`, `{"a":{"b":1,"b":2}}`, `{}{}`, strings.Repeat("[", 34) + "0" + strings.Repeat("]", 34)} {
		if uniqueJSON([]byte(raw)) {
			t.Fatalf("accepted invalid/ambiguous envelope")
		}
	}
	if !uniqueJSON([]byte(`{"id":1,"result":{"data":[]}}`)) {
		t.Fatal("rejected valid envelope")
	}
}

func TestNativeUnicodeIdentity(t *testing.T) {
	for _, raw := range []string{`{"id":"\ud800"}`, `{"id":"\udc00"}`, `{"id":"\ud800x"}`} {
		if uniqueJSON([]byte(raw)) {
			t.Fatal("accepted unpaired native surrogate")
		}
	}
	if !uniqueJSON([]byte(`{"id":"\ud83d\ude00"}`)) {
		t.Fatal("rejected valid surrogate pair")
	}
}

// TestNativeMetadataReadOnlyCompatibility is explicitly opt-in: it reads at most
// one ordinary and one indexed metadata page from this OS owner's daemon. It never creates,
// resumes, attaches, mutates or restarts a session, and emits no native records.
func TestNativeMetadataReadOnlyCompatibility(t *testing.T) {
	path := os.Getenv("OMNI_CODEX_METADATA_PROBE_SOCKET")
	if os.Getenv("OMNI_CODEX_METADATA_PROBE") != "owner-read-only" || path == "" {
		t.Skip("explicit owned read-only daemon probe not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Dial(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	page, err := client.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Data) > metadataPageSize {
		t.Fatal("native metadata bound exceeded")
	}
	indexed, err := client.ListIndexed(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("metadata compatibility verified; ordinary_page_records=%d indexed_page_records=%d; no execution-state projection", len(page.Data), len(indexed.Data))
}
