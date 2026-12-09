//go:build unix

package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

type nativeCodexHTTPFixture struct {
	steerThreadID         atomic.Value
	activityLoaded        atomic.Value
	activityGoalStatus    atomic.Value
	activityFlags         atomic.Value
	activityNotifications chan map[string]any
	workerBindingHook     atomic.Value
	itemsOverride         atomic.Value
	backgroundOverride    atomic.Value
	backgroundReject      atomic.Bool
	taskCwd               atomic.Value
	steered               []map[string]any
	loseSteerReply        atomic.Bool
	rejectSteer           atomic.Bool
	taskGoalCreation      atomic.Int64
	taskGoalStatus        atomic.Value
	taskTurnStatus        atomic.Value
	taskHook              atomic.Value
	itemsHook             atomic.Value
	createHook            atomic.Value
	loseCreateReply       atomic.Bool
	createdCwd            atomic.Value
	emitReview            atomic.Bool
	reviewResponses       atomic.Int64
	humanReviews          atomic.Bool
	statusType            atomic.Value
	indexedExtra          atomic.Bool
	slowListDelay         atomic.Int64
	slowListCount         atomic.Int64
	partialCatalog        atomic.Bool
	allUnverifiable       atomic.Bool
	queuedMu              sync.Mutex
	queued                []map[string]any
	loseQueueReply        atomic.Bool
	holdQueue             atomic.Bool
	queueStarted          chan struct{}
	queueRelease          chan struct{}
	s                     *Server
	handler               http.Handler
	key                   string
	profile               codexRuntimeProfile
	producer              string
	mu                    sync.Mutex
	calls                 []string
	listStarted           chan struct{}
	listRelease           chan struct{}
	nextHold              atomic.Bool
	createdAt             atomic.Int64
}

func (f *nativeCodexHTTPFixture) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}
func (f *nativeCodexHTTPFixture) thread(id string) map[string]any {
	var source any
	ephemeral := false
	if id == "native-private" {
		source = "cooperating.private.future:fixture"
	}
	if id == "native-ephemeral" {
		ephemeral = true
	}
	cwd := "/owned"
	if value := f.taskCwd.Load(); value != nil {
		cwd = value.(string)
	}
	if id == "created-independent" {
		if value := f.createdCwd.Load(); value != nil {
			cwd = value.(string)
		}
	}
	if f.partialCatalog.Load() {
		cwd = filepath.Dir(f.producer)
		if id == "unverifiable-native" || f.allUnverifiable.Load() {
			cwd = filepath.Join(cwd, "missing-private-catalog")
		}
	}
	status := "active"
	if value := f.statusType.Load(); value != nil {
		status = value.(string)
	}
	return map[string]any{"id": id, "sessionId": "different-tree-id", "cwd": cwd, "createdAt": f.createdAt.Load(),
		"name": "Native fixture", "threadSource": source, "ephemeral": ephemeral, "status": map[string]any{"type": status, "activeFlags": func() []string {
			if v := f.activityFlags.Load(); v != nil {
				return v.([]string)
			}
			return []string{}
		}()}}
}
func newNativeCodexHTTPFixture(t *testing.T) *nativeCodexHTTPFixture {
	t.Helper()
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	f := &nativeCodexHTTPFixture{activityNotifications: make(chan map[string]any, 8), s: s, handler: h, key: commonTerminalGrant(t, s), listStarted: make(chan struct{}, 1), listRelease: make(chan struct{})}
	f.createdAt.Store(42)
	f.queueStarted = make(chan struct{}, 1)
	f.queueRelease = make(chan struct{})
	dir, e := os.MkdirTemp("", "wm-codex-api-")
	if e != nil {
		t.Fatal(e)
	}
	dir, e = filepath.EvalSymlinks(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "daemon.sock")
	f.producer = filepath.Join(dir, "reservations.json")
	f.writeProducer(t, []string{"native-legacy"})
	listener, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(socket, 0600); e != nil {
		t.Fatal(e)
	}
	var connMu sync.Mutex
	var connections []*websocket.Conn
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		connMu.Lock()
		connections = append(connections, c)
		connMu.Unlock()
		defer c.Close()
		var writeMu sync.Mutex
		writeJSON := func(v any) error { writeMu.Lock(); defer writeMu.Unlock(); return c.WriteJSON(v) }
		done := make(chan struct{})
		defer close(done)
		go func() {
			for {
				select {
				case value := <-f.activityNotifications:
					if writeJSON(value) != nil {
						return
					}
				case <-done:
					return
				}
			}
		}()
		for {
			var request struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params map[string]any  `json:"params"`
				Result json.RawMessage `json:"result"`
			}
			if c.ReadJSON(&request) != nil {
				return
			}
			f.mu.Lock()
			f.calls = append(f.calls, request.Method)
			f.mu.Unlock()
			var result any
			switch request.Method {
			case "initialize":
				if capabilities, ok := request.Params["capabilities"].(map[string]any); ok {
					f.humanReviews.Store(capabilities["requiredHumanApproval"] == true)
				}
				result = map[string]any{"userAgent": "owned-fixture"}
			case "initialized":
				continue
			case "":
				if string(request.ID) != "77" || len(request.Result) == 0 {
					t.Error("review lost exact native ID/result")
					return
				}
				f.reviewResponses.Add(1)
				writeJSON(map[string]any{"method": "serverRequest/resolved", "params": map[string]any{"threadId": "public-one", "requestId": 77}})
				continue
			case "thread/loaded/list":
				ids := []string{}
				if value := f.activityLoaded.Load(); value != nil {
					ids = value.([]string)
				}
				result = map[string]any{"data": ids, "nextCursor": nil}
			case "thread/list":
				if delay := f.slowListDelay.Load(); delay > 0 && f.slowListCount.Add(1) <= 2 {
					time.Sleep(time.Duration(delay))
				}
				expectedLimit := float64(100)
				if request.Params["useStateDbOnly"] == true {
					expectedLimit = 100
				}
				if request.Params["limit"] != expectedLimit || request.Params["archived"] != false {
					t.Error("native catalog lost fixed bounds")
				}
				if f.nextHold.CompareAndSwap(true, false) {
					f.listStarted <- struct{}{}
					select {
					case <-f.listRelease:
					case <-time.After(5 * time.Second):
						return
					}
				}
				rows := []map[string]any{}
				var next any
				if request.Params["cursor"] == nil {
					rows = append(rows, f.thread("public-one"), f.thread("native-private"), f.thread("native-legacy"), f.thread("native-ephemeral"))
					next = "native-private-continuation"
					if f.partialCatalog.Load() {
						rows = append(rows, f.thread("unverifiable-native"))
					}
				} else if request.Params["cursor"] == "native-private-continuation" {
					rows = append(rows, f.thread("public-two"))
				} else {
					t.Error("foreign native cursor forwarded")
					return
				}
				if request.Params["useStateDbOnly"] == true && request.Params["cursor"] == nil && f.indexedExtra.Load() {
					rows = append(rows, f.thread("indexed-only"))
				}
				result = map[string]any{"data": rows, "nextCursor": next}
			case "thread/read":
				if request.Params["includeTurns"] != false {
					t.Error("metadata read requested transcript")
				}
				id, _ := request.Params["threadId"].(string)
				result = map[string]any{"thread": f.thread(id)}
			case "mcpServer/tool/call":
				hook := f.workerBindingHook.Load()
				if hook == nil {
					c.WriteJSON(map[string]any{"id": request.ID, "error": map[string]any{"code": -32601, "message": "binding unconfigured"}})
					continue
				}
				value, e := hook.(func(map[string]any) (any, error))(request.Params)
				if e != nil {
					c.WriteJSON(map[string]any{"id": request.ID, "error": map[string]any{"code": -32602, "message": "binding refused"}})
					continue
				}
				result = map[string]any{"structuredContent": value}
			case "thread/backgroundTerminals/list":
				if len(request.Params) != 2 || request.Params["limit"] != float64(32) {
					t.Error("unbounded background observation")
				}
				if f.backgroundReject.Load() {
					writeJSON(map[string]any{"id": request.ID, "error": map[string]any{"code": -32601, "message": "unsupported optional read"}})
					continue
				}
				result = map[string]any{"data": []any{}}
				if value := f.backgroundOverride.Load(); value != nil {
					result = value
				}
			case "thread/goal/get":
				if hook := f.taskHook.Load(); hook != nil {
					hook.(func())()
				}
				created := f.taskGoalCreation.Load()
				if created == 0 {
					created = 100
				}
				status := "active"
				if value := f.activityGoalStatus.Load(); value != nil {
					status = value.(string)
				}
				if value := f.taskGoalStatus.Load(); value != nil {
					status = value.(string)
				}
				result = map[string]any{"goal": map[string]any{"threadId": request.Params["threadId"], "createdAt": created, "objective": "PRIVATE_NATIVE_ORIGINAL_SCOPE", "status": status, "tokensUsed": 123, "timeUsedSeconds": 45}}
			case "turn/steer":
				expectedThread := "public-one"
				if v := f.steerThreadID.Load(); v != nil {
					expectedThread = v.(string)
				}
				if len(request.Params) != 4 || request.Params["expectedTurnId"] != "task-turn-one" || request.Params["threadId"] != expectedThread {
					t.Error("lost exact native turn precondition")
					return
				}
				if f.rejectSteer.Load() {
					writeJSON(map[string]any{"id": request.ID, "error": map[string]any{"code": -32602, "message": "native precondition refused"}})
					continue
				}
				item := map[string]any{"turnId": "task-turn-one", "item": map[string]any{"id": "native-steering-message", "type": "userMessage", "clientId": request.Params["clientUserMessageId"], "content": request.Params["input"]}}
				f.queuedMu.Lock()
				f.steered = append(f.steered, item)
				f.queuedMu.Unlock()
				if f.loseSteerReply.CompareAndSwap(true, false) {
					c.WriteMessage(websocket.TextMessage, []byte("{"))
					continue
				}
				result = map[string]any{"turnId": "task-turn-one"}
			case "thread/turns/list":
				if request.Params["limit"] != float64(1) || request.Params["itemsView"] != "summary" {
					t.Error("unbounded native task read")
				}
				status := "inProgress"
				if value := f.taskTurnStatus.Load(); value != nil {
					status = value.(string)
				}
				result = map[string]any{"data": []any{map[string]any{"id": "task-turn-one", "status": status, "items": []any{}}}}
			case "thread/start":
				cwd, _ := request.Params["cwd"].(string)
				if len(request.Params) != 1 || cwd == "" {
					t.Error("create changed native defaults")
					return
				}
				f.createdCwd.Store(cwd)
				if hook := f.createHook.Load(); hook != nil {
					hook.(func())()
				}
				if f.loseCreateReply.CompareAndSwap(true, false) {
					c.WriteMessage(websocket.TextMessage, []byte("{"))
					continue
				}
				result = map[string]any{"thread": f.thread("created-independent")}
			case "thread/resume":
				if len(request.Params) != 2 || request.Params["excludeTurns"] != true || request.Params["threadId"] != "public-one" {
					t.Error("resume changed the exact target or native settings")
					return
				}
				f.statusType.Store("idle")
				if f.emitReview.CompareAndSwap(true, false) {
					writeJSON(map[string]any{"id": 77, "method": "item/commandExecution/requestApproval", "params": map[string]any{"threadId": "public-one", "turnId": "review-turn", "itemId": "review-item", "availableDecisions": []string{"accept", "decline"}}})
				}
				result = map[string]any{"thread": f.thread("public-one")}
			case "thread/items/list":
				if request.Params["limit"] != float64(20) || request.Params["sortDirection"] != "desc" {
					t.Error("unbounded native items read")
					return
				}
				if hook := f.itemsHook.Load(); hook != nil {
					hook.(func())()
				}
				f.queuedMu.Lock()
				steered := append([]map[string]any{}, f.steered...)
				f.queuedMu.Unlock()
				if len(steered) > 0 {
					result = map[string]any{"data": steered, "nextCursor": nil}
				} else if value := f.itemsOverride.Load(); value != nil {
					result = value
				} else {
					clientID := "queued:fixture"
					f.queuedMu.Lock()
					if len(f.queued) > 0 {
						clientID = f.queued[0]["clientUserMessageId"].(string)
					}
					f.queuedMu.Unlock()
					result = map[string]any{"data": []any{map[string]any{"turnId": "fixture-native-start", "item": map[string]any{"id": "reply", "type": "agentMessage", "text": "fixture reply", "secret": "NATIVE_SECRET"}}, map[string]any{"turnId": "fixture-native-start", "item": map[string]any{"id": "user", "type": "userMessage", "clientId": clientID, "content": []any{map[string]any{"type": "text", "text": "fixture task"}}}}}, "nextCursor": nil}
				}
			case "thread/queue/add":
				if len(request.Params) != 3 {
					t.Error("native queue actor or policy override")
				}
				clientID, _ := request.Params["clientUserMessageId"].(string)
				item := map[string]any{"id": "native-queued-item", "clientUserMessageId": clientID, "input": request.Params["input"]}
				f.queuedMu.Lock()
				f.queued = append(f.queued, item)
				f.queuedMu.Unlock()
				if f.holdQueue.CompareAndSwap(true, false) {
					f.queueStarted <- struct{}{}
					select {
					case <-f.queueRelease:
					case <-time.After(5 * time.Second):
						return
					}
				}
				if f.loseQueueReply.CompareAndSwap(true, false) {
					c.WriteMessage(websocket.TextMessage, []byte("{"))
					continue
				}
				result = map[string]any{"queuedSubmission": item}
			case "thread/queue/start":
				if len(request.Params) != 2 || request.Params["threadId"] != "public-one" || request.Params["queuedSubmissionId"] != "native-queued-item" {
					t.Error("native start changed exact original queue identity")
					return
				}
				result = map[string]any{"turn": map[string]any{"id": "fixture-native-start"}}
			case "thread/queue/list":
				f.queuedMu.Lock()
				items := append([]map[string]any{}, f.queued...)
				f.queuedMu.Unlock()
				result = map[string]any{"data": items, "nextCursor": nil}
			default:
				t.Errorf("unexpected native operation: %s", request.Method)
				return
			}
			if writeJSON(map[string]any{"id": request.ID, "result": result}) != nil {
				return
			}
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() {
		server.Close()
		connMu.Lock()
		defer connMu.Unlock()
		for _, c := range connections {
			c.Close()
		}
	})
	uid := uint32(os.Geteuid())
	f.profile = codexRuntimeProfile{Version: 1, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: socket,
		Reservations: []codexReservationProfile{{Path: f.producer, ApplicationID: "omni-codex"}}}
	if e = s.store.WriteConfig("codex-runtime.yaml", f.profile); e != nil {
		t.Fatal(e)
	}
	d, _ := s.serverDirectory()
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	federationConfig(t, s, d)
	return f
}
func (f *nativeCodexHTTPFixture) writeProducer(t *testing.T, ids []string) {
	t.Helper()
	roots := []string{}
	if f.partialCatalog.Load() {
		roots = append(roots, filepath.Join(filepath.Dir(f.producer), "private"))
	}
	raw, _ := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: "omni-codex", Catalog: "codex", Complete: true, ExcludedSessionIDs: ids, PrivateRoots: roots})
	if e := os.WriteFile(f.producer, raw, 0600); e != nil {
		t.Fatal(e)
	}
}
func codexHTTPPage(t *testing.T, response *httptest.ResponseRecorder) ([]commonSession, string) {
	t.Helper()
	requireStatus(t, response, 200)
	var body struct {
		Sessions []commonSession `json:"sessions"`
		Next     string          `json:"next_cursor"`
		Observed int64           `json:"observed_at_ms"`
	}
	if json.Unmarshal(response.Body.Bytes(), &body) != nil || body.Sessions == nil || body.Observed <= 0 {
		t.Fatal("invalid typed native page", response.Body.String())
	}
	return body.Sessions, body.Next
}
func TestCommonCodexInventoryKeepsUnknownAndFreshStatusRetainsNativeIdentity(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	root := request(f.handler, "GET", "/session-access/v1", "", f.key)
	requireStatus(t, root, 200)
	var description struct {
		Runtimes []commonRuntime `json:"runtimes"`
	}
	json.Unmarshal(root.Body.Bytes(), &description)
	var runtime commonRuntime
	for _, r := range description.Runtimes {
		if r.RuntimeID == "codex" {
			runtime = r
		}
	}
	if runtime.RuntimeID != "codex" || runtime.HostID == "" || runtime.RuntimeIncarnation == "" || runtime.Kind != "codex.thread" || len(runtime.Capabilities) != 5 || !containsCapability(runtime.Capabilities, "session.activity") || !containsCapability(runtime.Capabilities, "session.items") || !containsCapability(runtime.Capabilities, "session.task") {
		t.Fatal("native runtime not explicitly described")
	}
	rows, cursor := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	if len(rows) != 1 || rows[0].ID != "public-one" || cursor == "" {
		t.Fatal("native private catalog projection wrong")
	}
	row := rows[0]
	if row.Selection.Validate() != nil || row.Selection.RuntimeIncarnation != runtime.RuntimeIncarnation || row.Selection.HostID != runtime.HostID ||
		row.Selection.Owner != runtime.Owner || row.NativeStatus != "unknown" || row.Reachability != "unknown" {
		t.Fatal("native identity or status invented")
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || strings.Contains(string(raw), "native-private") {
		t.Fatal("cursor exposed native excluded identity")
	}
	status := request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/public-one", "", f.key)
	requireStatus(t, status, 200)
	var current struct {
		Session commonSession `json:"session"`
	}
	json.Unmarshal(status.Body.Bytes(), &current)
	if current.Session.NativeStatus != "active" || current.Session.Reachability != "unknown" {
		t.Fatal("fresh daemon observation missing or network reachability invented")
	}
	if protocol.MatchSelection(row.Selection, current.Session.Selection, time.Now().UnixMilli()) != nil {
		t.Fatal("stable native target changed")
	}
	rows, next := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions?cursor="+cursor, "", f.key))
	if len(rows) != 1 || rows[0].ID != "public-two" || next != "" {
		t.Fatal("native continuation lost records")
	}
	for _, private := range []string{"native-private", "native-legacy", "native-ephemeral"} {
		response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/"+private, "", f.key)
		requireStatus(t, response, 404)
		if strings.Contains(response.Body.String(), private) {
			t.Fatal("private target disclosed")
		}
	}
	for _, method := range f.methods() {
		if method != "initialize" && method != "initialized" && method != "thread/list" && method != "thread/read" {
			t.Fatal("native mutation sent")
		}
	}
}

func TestCommonCodexStatusChangesDoNotChangeSelectionOrBecomeCatalogEvidence(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	rows, _ := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	for _, state := range []string{"active", "idle", "notLoaded", "systemError", "futureState", ""} {
		f.statusType.Store(state)
		response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/public-one", "", f.key)
		requireStatus(t, response, 200)
		var current struct {
			Session commonSession `json:"session"`
		}
		if json.Unmarshal(response.Body.Bytes(), &current) != nil {
			t.Fatal("invalid response")
		}
		want := state
		if want == "" || want == "futureState" {
			want = "unknown"
		}
		if current.Session.NativeStatus != want || current.Session.Reachability != "unknown" ||
			protocol.MatchSelection(rows[0].Selection, current.Session.Selection, time.Now().UnixMilli()) != nil {
			t.Fatalf("status %q changed identity or invented evidence", state)
		}
		page, _ := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
		if page[0].NativeStatus != "unknown" {
			t.Fatal("catalog became live status evidence")
		}
	}
	for _, method := range f.methods() {
		if method != "initialize" && method != "initialized" && method != "thread/list" && method != "thread/read" {
			t.Fatalf("status observation dispatched %s", method)
		}
	}
}
func TestCommonCodexRequiresBothOperatorEnrollmentAndRuntimeAudience(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	d, _ := f.s.serverDirectory()
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux")
	federationConfig(t, f.s, d)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key), 403)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1", "", f.key), 200)
	if len(f.methods()) != 0 {
		t.Fatal("unenrolled audience accessed native socket")
	}
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	federationConfig(t, f.s, d)
	f.profile.WebMuxOwner = "another-owner"
	f.s.store.WriteConfig("codex-runtime.yaml", f.profile)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key), 503)
	if len(f.methods()) != 0 {
		t.Fatal("foreign operator owner accessed native socket")
	}
	f.profile.WebMuxOwner = "owner"
	uid := *f.profile.NativeUID + 1
	f.profile.NativeUID = &uid
	f.s.store.WriteConfig("codex-runtime.yaml", f.profile)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key), 503)
	if len(f.methods()) != 0 {
		t.Fatal("foreign OS owner accessed native socket")
	}
}
func TestCommonCodexCursorAndSelectionFencedByGrantAndProducer(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	rows, cursor := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	// Ciphertext changes, cross-caller credential renewal, and private producer changes
	// each fail before another native page dispatch.
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions?cursor="+cursor+"x", "", f.key), 409)
	calls := len(f.methods())
	d, _ := f.s.serverDirectory()
	d.Grants[0].Credential = strings.Repeat("renewed-native-owner-", 3)
	federationConfig(t, f.s, d)
	f.key = d.Grants[0].Credential
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions?cursor="+cursor, "", f.key), 409)
	if len(f.methods()) != calls {
		t.Fatal("invalid cursor reached daemon")
	}
	_, newCursor := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	f.writeProducer(t, []string{"native-legacy", "now-private"})
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions?cursor="+newCursor, "", f.key), 409)
	f.createdAt.Store(43)
	response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/public-one", "", f.key)
	requireStatus(t, response, 200)
	var current struct {
		Session commonSession `json:"session"`
	}
	json.Unmarshal(response.Body.Bytes(), &current)
	if protocol.MatchSelection(rows[0].Selection, current.Session.Selection, time.Now().UnixMilli()) == nil {
		t.Fatal("replaced native thread preserved selection")
	}
}
func TestCommonCodexLateOwnerOrProducerChangesWithholdReplies(t *testing.T) {
	for _, kind := range []string{"grant", "producer", "profile"} {
		t.Run(kind, func(t *testing.T) {
			f := newNativeCodexHTTPFixture(t)
			// Establish the fixed runtime connection before holding only the list reply.
			requireStatus(t, request(f.handler, "GET", "/session-access/v1", "", f.key), 200)
			f.nextHold.Store(true)
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key) }()
			select {
			case <-f.listStarted:
			case <-time.After(2 * time.Second):
				t.Fatal("native read did not start")
			}
			switch kind {
			case "grant":
				d, _ := f.s.serverDirectory()
				d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read")
				federationConfig(t, f.s, d)
			case "producer":
				f.writeProducer(t, []string{"native-legacy", "public-one"})
			case "profile":
				f.profile.WebMuxOwner = "another-owner"
				f.s.store.WriteConfig("codex-runtime.yaml", f.profile)
			}
			close(f.listRelease)
			select {
			case response := <-done:
				if response.Code < 400 || strings.Contains(response.Body.String(), "public-one") {
					t.Fatal("late native reply crossed changed authority")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("native request did not settle")
			}
		})
	}
}
func TestCommonCodexUnavailableIsPartialAndShutdownClosesNativeAccess(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1", "", f.key), 200)
	if e := os.Remove(f.producer); e != nil {
		t.Fatal(e)
	}
	root := request(f.handler, "GET", "/session-access/v1", "", f.key)
	requireStatus(t, root, 200)
	var body struct {
		Runtimes []commonRuntime     `json:"runtimes"`
		Errors   []map[string]string `json:"runtime_errors"`
	}
	json.Unmarshal(root.Body.Bytes(), &body)
	if len(body.Runtimes) != 1 || body.Runtimes[0].RuntimeID != "webmux" || len(body.Errors) != 1 || body.Errors[0]["runtime_id"] != "codex" {
		t.Fatal("one failed runtime erased other success")
	}
	f.s.closeCommonCodex()
	f.writeProducer(t, []string{"native-legacy"})
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key), 503)
}
func TestCommonCodexThroughExplicitOneHopPeer(t *testing.T) {
	target := newNativeCodexHTTPFixture(t)
	remote := httptest.NewServer(target.handler)
	t.Cleanup(remote.Close)
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	td, _ := target.s.serverDirectory()
	runtime, err := target.s.commonTerminalRuntime("owner", td.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	d, _ := source.serverDirectory()
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	d.Servers = []serverPeer{{ID: "remote", Name: "Peer fixture", URL: remote.URL, AllowHTTP: true, Credential: target.key, SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "webmux", "codex")}}
	federationConfig(t, source, d)
	selection := peerSelection(t, h, key, "remote")
	response := commonPeerReadRequest(h, key, "/session-access/v1/peers/remote", selection)
	requireStatus(t, response, 200)
	path := "/session-access/v1/peers/remote/runtimes/codex/sessions"
	rows, cursor := codexHTTPPage(t, commonPeerReadRequest(h, key, path, selection))
	if len(rows) != 1 || rows[0].Selection.HostID != runtime.HostID || rows[0].Selection.Owner != runtime.Owner || rows[0].Selection.RuntimeID != "codex" {
		t.Fatal("peer lost native authority")
	}
	rows, next := codexHTTPPage(t, commonPeerReadRequest(h, key, path+"?cursor="+cursor, selection))
	if len(rows) != 1 || rows[0].ID != "public-two" || next != "" {
		t.Fatal("peer continuation failed")
	}
}

func TestCommonCodexReconnectChangesIncarnationAndNeverReplaysOriginalRead(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	rows, _ := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	priorLists := 0
	for _, m := range f.methods() {
		if m == "thread/list" {
			priorLists++
		}
	}
	f.s.commonCodex.mu.Lock()
	f.s.commonCodex.catalog.Close()
	f.s.commonCodex.mu.Unlock()
	response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/public-one", "", f.key)
	requireStatus(t, response, 200)
	var current struct {
		Session commonSession `json:"session"`
	}
	json.Unmarshal(response.Body.Bytes(), &current)
	if current.Session.Selection.RuntimeIncarnation == rows[0].Selection.RuntimeIncarnation ||
		protocol.MatchSelection(rows[0].Selection, current.Session.Selection, time.Now().UnixMilli()) == nil {
		t.Fatal("reconnect revived previous selection")
	}
	lists, reads, initializations := 0, 0, 0
	for _, method := range f.methods() {
		switch method {
		case "thread/list":
			lists++
		case "thread/read":
			reads++
		case "initialize":
			initializations++
		}
	}
	if lists != priorLists || reads != 1 || initializations != 2 {
		t.Fatal("replayed old native operation")
	}
}

func TestCommonCodexActualBridgeClientInterop(t *testing.T) {
	node := os.Getenv("OMNI_CODEX_INTEROP_NODE")
	module := os.Getenv("OMNI_CODEX_INTEROP_MODULE")
	expected := os.Getenv("OMNI_CODEX_INTEROP_MODULE_SHA256")
	if node == "" || module == "" || len(expected) != 64 {
		t.Skip("explicit qualified native Node and bridge module not configured")
	}
	raw, err := os.ReadFile(module)
	if err != nil {
		t.Fatal("bridge module unavailable")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != expected {
		t.Fatal("bridge module identity changed")
	}
	target := newNativeCodexHTTPFixture(t)
	remote := httptest.NewServer(target.handler)
	t.Cleanup(remote.Close)
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	td, _ := target.s.serverDirectory()
	runtime, e := target.s.commonTerminalRuntime("owner", td.Grants[0])
	if e != nil {
		t.Fatal(e)
	}
	d, _ := source.serverDirectory()
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	d.Servers = []serverPeer{{ID: "remote", Name: "Peer fixture", URL: remote.URL, AllowHTTP: true, Credential: target.key, SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "webmux", "codex")}}
	federationConfig(t, source, d)
	controller := httptest.NewServer(h)
	t.Cleanup(controller.Close)
	payload, _ := json.Marshal(map[string]string{"origin": controller.URL, "key": key, "module": module})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	script := `
 import assert from 'node:assert/strict';
 import {pathToFileURL} from 'node:url';
 let input='';for await(const chunk of process.stdin)input+=chunk;
 const config=JSON.parse(input);
 const {WebMuxControllerClient}=await import(pathToFileURL(config.module).href);
 const context={ownerId:'phone',installationBinding:'owned-fixture',authorize(){}};
 const client=new WebMuxControllerClient({origin:config.origin,account:'owner',credential:()=>({ownerId:'phone',account:'owner',generation:'native-codex-fixture',token:config.key}),allowLoopbackHTTP:true});
 const directory=await client.listPeers(context);
 const peer=directory.peers.find(p=>p.id==='remote');assert.ok(peer);
 const first=await client.listRuntimeSessions(peer.id,'codex',context,peer.peerSelection);
 assert.equal(first.runtime.kind,'codex.thread');
 assert.deepEqual(first.sessions.map(t=>t.id),['public-one']);
 assert.ok(first.nextCursor);assert.equal(first.reachability,'unknown');
 assert.equal(first.sessions[0].nativeStatus,'unknown');
 assert.equal(first.sessions[0].executionState,undefined);
 assert.deepEqual(first.sessions[0].capabilities,['session.list','session.status','session.task','session.items']);
 const second=await client.listRuntimeSessions(peer.id,'codex',context,peer.peerSelection,first.nextCursor);
 assert.deepEqual(second.sessions.map(t=>t.id),['public-two']);assert.equal(second.nextCursor,null);
 const current=await client.readRuntimeSession(peer.id,'codex','public-one',context,peer.peerSelection);
 assert.equal(current.session.selection.session_id,'public-one');
 assert.equal(current.session.selection.host_id,first.sessions[0].selection.host_id);
 assert.equal(current.session.selection.runtime_incarnation,first.sessions[0].selection.runtime_incarnation);
 assert.equal(JSON.stringify([directory,first,second,current]).includes(config.key),false);
 process.stdout.write('{"ok":true}');
 `
	command := exec.CommandContext(ctx, node, "--input-type=module", "-e", script)
	command.Stdin = bytes.NewReader(payload)
	output, err := command.Output()
	if err != nil {
		t.Fatalf("actual bridge read-only interoperability failed: %v", err)
	}
	if string(output) != `{"ok":true}` {
		t.Fatal("unexpected bridge probe response")
	}
	t.Log("actual bridge common client read two native private-filtered pages and exact status through an enrolled WebMux peer")
}

func TestCommonCodexContinuationBindsCompleteNativeUnionMembership(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	_, cursor := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	f.indexedExtra.Store(true)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions?cursor="+cursor, "", f.key), 409)
	ids := []string{}
	cursor = ""
	for {
		path := "/session-access/v1/runtimes/codex/sessions"
		if cursor != "" {
			path += "?cursor=" + cursor
		}
		rows, next := codexHTTPPage(t, request(f.handler, "GET", path, "", f.key))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if strings.Join(ids, ",") != "public-one,public-two,indexed-only" {
		t.Fatal("fresh snapshot omitted indexed-only member", ids)
	}
}

func TestCommonCodexPartialCatalogRequiresNegotiationAndSurvivesPeerProjection(t *testing.T) {
	target := newNativeCodexHTTPFixture(t)
	privateRoot := filepath.Join(filepath.Dir(target.producer), "private")
	if err := os.Mkdir(privateRoot, 0700); err != nil {
		t.Fatal(err)
	}
	target.partialCatalog.Store(true)
	target.writeProducer(t, []string{"native-legacy"})
	modern := func(h http.Handler, path, key, selected string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Set(catalogCoverageHeader, "v1")
		if selected != "" {
			r.Header.Set("X-Peer-Selection", selected)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	path := "/session-access/v1/runtimes/codex/sessions"
	requireStatus(t, request(target.handler, "GET", path, "", target.key), 503)
	first := modern(target.handler, path, target.key, "")
	rows, cursor := codexHTTPPage(t, first)
	if len(rows) != 1 || rows[0].ID != "public-one" || cursor == "" {
		t.Fatal("safe catalog lost alongside unverifiable record")
	}
	var body struct {
		Coverage catalogCoverage `json:"coverage"`
	}
	if json.Unmarshal(first.Body.Bytes(), &body) != nil || body.Coverage.State != "partial" {
		t.Fatal("partial coverage not explicit")
	}
	for _, secret := range []string{"unverifiable-native", "missing-private-catalog", "native-private", "private_roots"} {
		if strings.Contains(first.Body.String(), secret) {
			t.Fatal("unverifiable/private metadata disclosed")
		}
	}
	requireStatus(t, request(target.handler, "GET", path+"/unverifiable-native", "", target.key), 404)
	remote := httptest.NewServer(target.handler)
	t.Cleanup(remote.Close)
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	td, _ := target.s.serverDirectory()
	runtime, err := target.s.commonTerminalRuntime("owner", td.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	d, _ := source.serverDirectory()
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	d.Servers = []serverPeer{{ID: "remote", Name: "Peer fixture", URL: remote.URL, AllowHTTP: true, Credential: target.key, SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "webmux", "codex")}}
	federationConfig(t, source, d)
	selection := peerSelection(t, h, key, "remote")
	peerPath := "/session-access/v1/peers/remote/runtimes/codex/sessions"
	requireStatus(t, commonPeerReadRequest(h, key, peerPath, selection), 502)
	page := modern(h, peerPath, key, selection)
	peerRows, _ := codexHTTPPage(t, page)
	if len(peerRows) != 1 || json.Unmarshal(page.Body.Bytes(), &body) != nil || body.Coverage.State != "partial" {
		t.Fatal("peer dropped negotiated coverage")
	}
	target.allUnverifiable.Store(true)
	empty := modern(target.handler, path, target.key, "")
	emptyRows, next := codexHTTPPage(t, empty)
	if len(emptyRows) != 0 || next != "" || json.Unmarshal(empty.Body.Bytes(), &body) != nil || body.Coverage.State != "partial" {
		t.Fatal("unverifiable catalog became empty success")
	}
	requireStatus(t, modern(target.handler, path+"?cursor="+cursor, target.key, ""), 409)
	if err := os.RemoveAll(privateRoot); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, modern(target.handler, path, target.key, ""), 503)
}

func TestCommonCodexCatalogAllowsMultipleBoundedCallsBeyondStatusBudget(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	f.slowListDelay.Store(int64(3 * time.Second))
	started := time.Now()
	rows, cursor := codexHTTPPage(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions", "", f.key))
	if time.Since(started) < 6*time.Second || len(rows) != 1 || rows[0].ID != "public-one" || cursor == "" || rows[0].NativeStatus != "unknown" {
		t.Fatal("complete catalog did not preserve native bounds, identity and unknown execution state")
	}
}
