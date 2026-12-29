//go:build unix

// Package codexruntime provides a bounded metadata transport to an explicitly
// enrolled local Codex daemon. It does not grant access to a native catalog.
// Native ownership, private exclusions and common selections belong to its caller.
package codexruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

var ErrUnavailable = errors.New("codex_runtime_unavailable")
var ErrProtocol = errors.New("codex_runtime_protocol_invalid")

// NativeRPCError retains a bounded protocol code, never private native text.
type NativeRPCError struct {
	Code   int
	Reason string
}

func (e *NativeRPCError) Error() string { return "codex_native_rpc_rejected" }
func (e *NativeRPCError) Unwrap() error { return ErrUnavailable }

const maxMessage = 1 << 20
const metadataPageSize = 100
const maxNotifications = 32

// Thread omits transcript/turn fields. Status is kept outside the serialized
// catalog identity and is usable only from a fresh authorized ReadThread.
// Native Thread.id is the RPC identity; sessionId is never substituted for it.
type Thread struct {
	Ephemeral      bool    `json:"ephemeral"`
	ID             string  `json:"id"`
	Name           *string `json:"name"`
	Cwd            string  `json:"cwd"`
	ThreadSource   string  `json:"threadSource"`
	CreatedAt      int64   `json:"createdAt"`
	observedStatus string
}

func (t Thread) ObservedStatus() string {
	if t.observedStatus == "" {
		return "unknown"
	}
	return t.observedStatus
}

// Required anchors must be present; a missing creation time is not epoch zero.
func (t *Thread) UnmarshalJSON(raw []byte) error {
	type wire Thread
	var fields map[string]json.RawMessage
	if !uniqueJSON(raw) || json.Unmarshal(raw, &fields) != nil {
		return ErrProtocol
	}
	for _, key := range []string{"id", "cwd", "createdAt", "threadSource", "ephemeral"} {
		if fields[key] == nil || (key != "threadSource" && bytes.Equal(bytes.TrimSpace(fields[key]), []byte("null"))) {
			return ErrProtocol
		}
	}
	var value wire
	if json.Unmarshal(raw, &value) != nil {
		return ErrProtocol
	}
	*t = Thread(value)
	var status map[string]json.RawMessage
	var statusType string
	if json.Unmarshal(fields["status"], &status) == nil && json.Unmarshal(status["type"], &statusType) == nil {
		for key := range status {
			if key != "type" && strings.EqualFold(key, "type") {
				return nil
			}
		}
		switch statusType {
		case "active", "idle", "notLoaded", "systemError":
			t.observedStatus = statusType
		}
	}
	return nil
}

type Page struct {
	Data       []Thread `json:"data"`
	NextCursor *string  `json:"nextCursor"`
}

// Client owns one daemon connection and never reconnects or replays a request.
// Losing this connection invalidates the caller's runtime incarnation.
type Client struct {
	conn         *websocket.Conn
	endpoint     string
	realEndpoint string
	endpointInfo os.FileInfo
	gate         chan struct{}
	closeOnce    sync.Once
	closed       atomic.Bool
	readMu       sync.Mutex
	writeMu      sync.Mutex
	reviews      nativeReviews
	ownerReviews bool
	pending      *metadataRead
	readErr      error
	readerDone   chan struct{}
}

type metadataReply struct {
	result json.RawMessage
	failed bool
	code   *int
	reason string
	err    error
}
type metadataRead struct {
	id            uint64
	method        string
	target        string
	notifications int
	reply         chan metadataReply
}

func safeText(value string, limit int) bool {
	return value != "" && len(value) <= limit && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

// protectedPath permits the daemon's normal symlink to a socket in a private
// /tmp/codex-daemon-UID directory, but checks both link and resolved ancestors.
// Root-owned sticky temp directories are allowed; writable non-sticky parents
// and directories owned by another account are not.
func protectedPath(path string) bool {
	for {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (stat.Uid != 0 && stat.Uid != uint32(os.Geteuid())) {
			return false
		}
		if info.Mode().Perm()&0022 != 0 && !(stat.Uid == 0 && info.Mode()&os.ModeSticky != 0) {
			return false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return true
		}
		path = parent
	}
}
func endpoint(path string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !protectedPath(filepath.Dir(path)) {
		return "", nil, ErrUnavailable
	}
	link, err := os.Lstat(path)
	if err != nil {
		return "", nil, ErrUnavailable
	}
	owner, ok := link.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) {
		return "", nil, ErrUnavailable
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !protectedPath(filepath.Dir(real)) {
		return "", nil, ErrUnavailable
	}
	info, err := os.Lstat(real)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return "", nil, ErrUnavailable
	}
	owner, ok = info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 {
		return "", nil, ErrUnavailable
	}
	return real, info, nil
}
func (c *Client) current() error {
	if c.closed.Load() {
		return ErrUnavailable
	}
	real, info, err := endpoint(c.endpoint)
	if err != nil || real != c.realEndpoint || !os.SameFile(info, c.endpointInfo) {
		return ErrUnavailable
	}
	return nil
}

// Dial accepts only a trusted operator-supplied absolute Unix socket path.
// There is no TCP, proxy, URL, process-launch or daemon-start fallback.
func Dial(ctx context.Context, path string) (*Client, error) {
	return dialNative(ctx, path, false)
}

// DialForOwnerReviews declares the native one-time human-decision capability.
// It is used only by the explicitly enabled owner message/review integration;
// reply authority is still checked separately at every owner response.
func DialForOwnerReviews(ctx context.Context, path string) (*Client, error) {
	return dialNative(ctx, path, true)
}

func dialNative(ctx context.Context, path string, ownerReviews bool) (*Client, error) {
	real, info, err := endpoint(path)
	if err != nil {
		return nil, err
	}
	c := &Client{endpoint: path, realEndpoint: real, endpointInfo: info, gate: make(chan struct{}, 1), readerDone: make(chan struct{}), ownerReviews: ownerReviews}
	dialer := websocket.Dialer{
		HandshakeTimeout: 5 * time.Second,
		NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if err := c.current(); err != nil {
				return nil, err
			}
			return (&net.Dialer{}).DialContext(ctx, "unix", real)
		},
	}
	conn, response, err := dialer.DialContext(ctx, "ws://localhost/rpc", nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	c.conn = conn
	conn.SetReadLimit(maxMessage)
	if err = c.current(); err != nil {
		c.Close()
		return nil, err
	}
	go c.readLoop()
	var initialized struct {
		UserAgent string `json:"userAgent"`
	}
	capabilities := map[string]bool{"experimentalApi": true}
	if ownerReviews {
		capabilities["requiredHumanApproval"] = true
	}
	err = c.call(ctx, 1, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "webmux_common_sessions", "version": "1"},
		"capabilities": capabilities,
	}, &initialized)
	if err != nil {
		c.Close()
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetWriteDeadline(deadline)
	if ctx.Err() != nil || c.current() != nil || conn.WriteJSON(map[string]any{"method": "initialized"}) != nil {
		c.Close()
		return nil, ErrUnavailable
	}
	return c, nil
}
func (c *Client) Close() error {
	c.closed.Store(true)
	var err error
	c.closeOnce.Do(func() {
		if c.conn != nil {
			err = c.conn.Close()
		}
	})
	return err
}

func (c *Client) failRead(err error) {
	c.readMu.Lock()
	if c.readErr == nil {
		c.readErr = err
	}
	if pending := c.pending; pending != nil {
		c.pending = nil
		pending.reply <- metadataReply{err: c.readErr}
	}
	c.readMu.Unlock()
	c.Close()
}

// Keep the sole socket reader alive between requests. Idle daemon notifications
// are validated and discarded, never retained as history or execution evidence.
// The existing message ceiling and active-request notification budget remain.
func (c *Client) readLoop() {
	defer close(c.readerDone)
	for {
		kind, raw, err := c.conn.ReadMessage()
		if err != nil {
			c.failRead(ErrUnavailable)
			return
		}
		if kind != websocket.TextMessage || !uniqueJSON(raw) {
			c.failRead(ErrProtocol)
			return
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(raw, &envelope) != nil || envelope == nil {
			c.failRead(ErrProtocol)
			return
		}
		if method, notification := envelope["method"]; notification {
			var name string
			if envelope["result"] != nil || envelope["error"] != nil || json.Unmarshal(method, &name) != nil || !safeText(name, 128) {
				c.failRead(ErrProtocol)
				return
			}
			if envelope["id"] != nil {
				if _, err := c.reviews.register(envelope["id"], name, envelope["params"]); err != nil && !errors.Is(err, ErrNotAuthorized) {
					c.failRead(err)
					return
				}
				// A request for a different native thread is not this connection's
				// authority to answer. Do not expose it or win a response race.
				continue
			}
			if name == "serverRequest/resolved" {
				var params map[string]json.RawMessage
				if json.Unmarshal(envelope["params"], &params) == nil {
					var thread string
					if params["threadId"] == nil || json.Unmarshal(params["threadId"], &thread) == nil && safeText(thread, 200) {
						c.reviews.resolve(params["requestId"], thread)
					}
				}
			}
			c.readMu.Lock()
			flood := false
			if c.pending != nil {
				c.pending.notifications++
				flood = c.pending.notifications > maxNotifications
			}
			c.readMu.Unlock()
			if flood {
				c.failRead(ErrProtocol)
				return
			}
			continue
		}
		var id uint64
		hasResult, hasError := envelope["result"] != nil, envelope["error"] != nil
		if json.Unmarshal(envelope["id"], &id) != nil || hasResult == hasError {
			c.failRead(ErrProtocol)
			return
		}
		c.readMu.Lock()
		pending := c.pending
		if pending == nil || pending.id != id {
			c.readMu.Unlock()
			c.failRead(ErrProtocol)
			return
		}
		c.pending = nil
		var code *int
		reason := ""
		if hasError {
			var rejection map[string]json.RawMessage
			var number *int64
			if json.Unmarshal(envelope["error"], &rejection) == nil && json.Unmarshal(rejection["code"], &number) == nil && number != nil && *number >= -2147483648 && *number <= 2147483647 {
				n := int(*number)
				code = &n
				// These exact installed-native queue lookup errors prove that
				// metadata import is needed before a first submission. Generic
				// method/params rejection is not such evidence. Never retain or
				// expose the private native message itself.
				var message string
				if n == -32600 && pending.method == "thread/queue/list" && pending.target != "" && json.Unmarshal(rejection["message"], &message) == nil &&
					(message == "thread not found" || message == "thread not found: "+pending.target) {
					reason = "queue_target_not_found"
				}
			}
		}
		pending.reply <- metadataReply{result: envelope["result"], failed: hasError, code: code, reason: reason}
		c.readMu.Unlock()
	}
}

// uniqueJSON rejects duplicate identities at every nesting level. The byte
// limit is enforced by the WebSocket reader before allocating a decoded tree.
func validUnicode(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	quoted := false
	for i := 0; i < len(raw); i++ {
		if raw[i] == '"' {
			quoted = !quoted
			continue
		}
		if !quoted || raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw) {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		unit, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil {
			return false
		}
		i += 4
		if unit >= 0xdc00 && unit <= 0xdfff {
			return false
		}
		if unit >= 0xd800 && unit <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return !quoted
}

func uniqueJSON(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) bool
	walk = func(depth int) bool {
		if depth > 32 {
			return false
		}
		t, err := d.Token()
		if err != nil {
			return false
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return true
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				t, e := d.Token()
				key, ok := t.(string)
				if e != nil || !ok || seen[key] {
					return false
				}
				seen[key] = true
				if !walk(depth + 1) {
					return false
				}
			}
			t, e := d.Token()
			return e == nil && t == json.Delim('}')
		case '[':
			for d.More() {
				if !walk(depth + 1) {
					return false
				}
			}
			t, e := d.Token()
			return e == nil && t == json.Delim(']')
		default:
			return false
		}
	}
	if !validUnicode(raw) || !walk(0) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

func (c *Client) call(ctx context.Context, id uint64, method string, params any, result any, assertions ...func() error) (err error) {
	retainedGate := false
	select {
	case c.gate <- struct{}{}:
	case <-ctx.Done():
		return ErrUnavailable
	}
	defer func() {
		if !retainedGate {
			<-c.gate
		}
	}()
	// This private allowlist cannot be widened by an HTTP caller. The typed
	// message path may resume its exact unloaded target without policy overrides.
	// Effectful operations require a fresh grant assertion at native dispatch.
	if method != "thread/start" && method != "initialize" && method != "thread/list" && method != "thread/read" && method != "thread/resume" && method != "thread/queue/add" && method != "thread/queue/list" && method != "thread/queue/start" {
		return ErrProtocol
	}
	if len(assertions) > 1 || len(assertions) == 1 && assertions[0] == nil || (method == "thread/start" || method == "thread/resume" || method == "thread/queue/add" || method == "thread/queue/list" || method == "thread/queue/start") && (len(assertions) != 1 || assertions[0] == nil) {
		return ErrProtocol
	}
	if ctx.Err() != nil || c.current() != nil {
		c.Close()
		return ErrUnavailable
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	pending := &metadataRead{id: id, method: method, reply: make(chan metadataReply, 1)}
	if fields, ok := params.(map[string]any); ok {
		pending.target, _ = fields["threadId"].(string)
	}
	c.readMu.Lock()
	if c.readErr != nil || c.closed.Load() {
		c.readMu.Unlock()
		return ErrUnavailable
	}
	c.pending = pending
	c.readMu.Unlock()
	writeCompleted := false
	defer func() {
		var rejection *NativeRPCError
		failed := err != nil && !errors.As(err, &rejection)
		// A human question can legitimately outlive this HTTP/RPC budget. Keep
		// only this already-sent resume and its exact connection alive. The gate
		// remains occupied until its original reply or connection loss, so no RPC
		// can reuse its ID or overwrite correlation. This never resumes/sends again.
		if failed && writeCompleted && (method == "thread/resume" || method == "thread/queue/start") && ctx.Err() != nil && c.current() == nil && c.reviews.pendingFor(pending.target) {
			retainedGate = true
			go func() {
				select {
				case reply := <-pending.reply:
					if reply.err == nil && !reply.failed {
						if method == "thread/queue/start" {
							var started struct {
								Turn struct {
									ID string `json:"id"`
								} `json:"turn"`
							}
							if json.Unmarshal(reply.result, &started) != nil || !safeText(started.Turn.ID, 192) {
								c.Close()
							}
							break
						}
						var resumed struct {
							Thread Thread `json:"thread"`
						}
						if json.Unmarshal(reply.result, &resumed) != nil || resumed.Thread.ID != pending.target || !c.reviews.matchesTracked(resumed.Thread) {
							c.Close()
						}
					}
				case <-c.readerDone:
				}
				<-c.gate
			}()
			return
		}
		c.readMu.Lock()
		if c.pending == pending {
			c.pending = nil
		}
		c.readMu.Unlock()
		if failed {
			c.Close()
		}
	}()

	// A native approval response must be able to write while this RPC awaits
	// that decision. Serialize frames, not the entire request/reply lifetime.
	c.writeMu.Lock()
	c.conn.SetWriteDeadline(deadline)
	writeErr := error(nil)
	if ctx.Err() != nil || len(assertions) == 1 && assertions[0]() != nil {
		writeErr = ErrUnavailable
	} else {
		writeErr = c.conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params})
	}
	c.writeMu.Unlock()
	if writeErr != nil {
		return ErrUnavailable
	}
	writeCompleted = true
	select {
	case reply := <-pending.reply:
		if reply.err != nil {
			return reply.err
		}
		if reply.failed {
			if reply.code != nil {
				return &NativeRPCError{Code: *reply.code, Reason: reply.reason}
			}
			return ErrUnavailable
		} // No private native error text.
		if bytes.Equal(bytes.TrimSpace(reply.result), []byte("null")) || json.Unmarshal(reply.result, result) != nil {
			return ErrProtocol
		}
		if ctx.Err() != nil || c.current() != nil {
			return ErrUnavailable
		}
		return nil
	case <-ctx.Done():
		return ErrUnavailable
	}
}
func validThread(t Thread) bool {
	return safeText(t.ID, 200) && safeText(t.Cwd, 4096) && filepath.IsAbs(t.Cwd) && t.CreatedAt >= 0 &&
		(t.ThreadSource == "" || safeText(t.ThreadSource, 200)) &&
		(t.Name == nil || (*t.Name == "" || safeText(*t.Name, 512)))
}
func (c *Client) List(ctx context.Context, cursor string, assertions ...func() error) (Page, error) {
	return c.listView(ctx, cursor, false, assertions...)
}
func (c *Client) ListIndexed(ctx context.Context, cursor string, assertions ...func() error) (Page, error) {
	return c.listView(ctx, cursor, true, assertions...)
}
func (c *Client) listView(ctx context.Context, cursor string, indexed bool, assertions ...func() error) (Page, error) {
	if cursor != "" && !safeText(cursor, 4096) {
		return Page{}, ErrProtocol
	}
	limit := metadataPageSize
	if indexed {
		limit = 100
	}
	params := map[string]any{"limit": limit, "archived": false, "modelProviders": []string{}, "sourceKinds": []string{"cli", "vscode", "exec", "appServer", "subAgent", "subAgentReview", "subAgentCompact", "subAgentThreadSpawn", "subAgentOther", "unknown"}, "sortKey": "created_at"}
	if indexed {
		params["useStateDbOnly"] = true
	}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var page Page
	if err := c.call(ctx, 2, "thread/list", params, &page, assertions...); err != nil {
		return Page{}, err
	}
	if page.Data == nil || len(page.Data) > limit || page.NextCursor != nil && !safeText(*page.NextCursor, 4096) {
		c.Close()
		return Page{}, ErrProtocol
	}
	ids := map[string]bool{}
	for _, t := range page.Data {
		if !validThread(t) || ids[t.ID] {
			c.Close()
			return Page{}, ErrProtocol
		}
		ids[t.ID] = true
	}
	return page, nil
}
func (c *Client) ReadThread(ctx context.Context, id string, assertions ...func() error) (Thread, error) {
	if !safeText(id, 200) {
		return Thread{}, ErrProtocol
	}
	var result struct {
		Thread Thread `json:"thread"`
	}
	if err := c.call(ctx, 3, "thread/read", map[string]any{"threadId": id, "includeTurns": false}, &result, assertions...); err != nil {
		return Thread{}, err
	}
	if !validThread(result.Thread) || result.Thread.ID != id {
		c.Close()
		return Thread{}, ErrProtocol
	}
	return result.Thread, nil
}
