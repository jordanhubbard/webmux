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
	observedFlags  []string
}

func (t Thread) ObservedFlags() []string { return append([]string{}, t.observedFlags...) }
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
		var flags []string
		if json.Unmarshal(status["activeFlags"], &flags) == nil {
			for _, flag := range flags {
				if flag == "waitingOnApproval" || flag == "waitingOnUserInput" {
					t.observedFlags = append(t.observedFlags, flag)
				}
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
	conn           *websocket.Conn
	endpoint       string
	realEndpoint   string
	endpointInfo   os.FileInfo
	gate           chan struct{}
	closeOnce      sync.Once
	closed         atomic.Bool
	readMu         sync.Mutex
	writeMu        sync.Mutex
	reviews        nativeReviews
	ownerReviews   bool
	ownerTransport bool         // Immutable socket role; separate from fresh queue auto-start.
	managedCheck   func() error // Set only after kernel peer/domain verification, before publication.
	pending        *metadataRead
	readErr        error
	readerDone     chan struct{}
	activityHints  chan struct{}
	templateHome   string // Set only on the dedicated coordinator template connection.
	templateHelper string
	templateDir    string
	nativeHome     string
	nativeAgent    string
	nativeFamily   string
	nativeOS       string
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

// CheckLocalEndpoint returns the resolved path of a same-account private Unix
// endpoint and a check that pins the original path to that socket identity.
func CheckLocalEndpoint(path string) (string, func() error, error) {
	real, info, err := endpoint(path)
	if err != nil {
		return "", nil, err
	}
	return real, func() error {
		current, fresh, e := endpoint(path)
		if e != nil || current != real || !os.SameFile(info, fresh) {
			return ErrUnavailable
		}
		return nil
	}, nil
}

// Dial accepts only a trusted operator-supplied absolute Unix socket path.
// There is no TCP, proxy, URL, process-launch or daemon-start fallback.
func Dial(ctx context.Context, path string) (*Client, error) {
	return dialNative(ctx, path, false)
}

// DialForOwnerReviews is reserved for the explicitly enabled owner execution
// adapter. Ordinary metadata connections retain their original wire contract.
func DialForOwnerReviews(ctx context.Context, path string) (*Client, error) {
	return dialNative(ctx, path, true)
}

func dialNative(ctx context.Context, path string, ownerReviews bool) (*Client, error) {
	real, info, err := endpoint(path)
	if err != nil {
		return nil, err
	}
	c := &Client{endpoint: path, realEndpoint: real, endpointInfo: info, gate: make(chan struct{}, 1), ownerReviews: ownerReviews, ownerTransport: ownerReviews}
	c.activityHints = make(chan struct{}, 1)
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
	if ownerReviews {
		c.readerDone = make(chan struct{})
		go c.readLoop()
	}
	var initialized struct {
		UserAgent string `json:"userAgent"`
		Home      string `json:"codexHome"`
		Family    string `json:"platformFamily"`
		OS        string `json:"platformOs"`
	}
	capabilities := map[string]any{"experimentalApi": true, "optOutNotificationMethods": metadataNotificationOptOut}
	if ownerReviews {
		capabilities = map[string]any{"experimentalApi": true, "requiredHumanApproval": true}
	}
	err = c.call(ctx, 1, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "webmux_common_sessions", "version": "1"},
		"capabilities": capabilities,
	}, &initialized)
	if err != nil {
		c.Close()
		return nil, err
	}
	c.nativeHome, c.nativeAgent, c.nativeFamily, c.nativeOS = initialized.Home, initialized.UserAgent, initialized.Family, initialized.OS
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

func (c *Client) call(ctx context.Context, id uint64, method string, params any, result any, assertions ...func() error) error {
	if c.ownerTransport {
		return c.callOwner(ctx, id, method, params, result, assertions...)
	}
	return c.callMetadata(ctx, id, method, params, result, assertions...)
}

// Keep the established metadata allowlist, refusal, cancellation, notification
// and read-deadline path intact. Owner execution is an explicit separate role.
func (c *Client) callMetadata(ctx context.Context, id uint64, method string, params any, result any, assertions ...func() error) (err error) {
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return ErrUnavailable
	}
	// This private allowlist cannot be widened by an HTTP caller. No resume,
	// attachment, approvals, turn mutations or arbitrary RPC is supported.
	// Queue operations require a synchronous fresh grant assertion at dispatch.
	templateCall := c.validTemplateRPC(method, params)
	if method != "initialize" && method != "thread/list" && method != "thread/read" && method != "thread/items/list" && method != "thread/loaded/list" && method != "thread/goal/get" && method != "thread/backgroundTerminals/list" && method != "thread/turns/list" && method != "thread/queue/add" && method != "thread/queue/list" && !templateCall {
		return ErrProtocol
	}
	if templateCall && (len(assertions) != 1 || assertions[0] == nil) {
		return ErrProtocol
	}
	if len(assertions) > 1 || len(assertions) == 1 && assertions[0] == nil || (method == "thread/loaded/list" || method == "thread/goal/get" || method == "thread/backgroundTerminals/list" || method == "thread/turns/list" || method == "thread/items/list" || method == "thread/queue/add" || method == "thread/queue/list") && (len(assertions) != 1 || assertions[0] == nil) {
		return ErrProtocol
	}
	if ctx.Err() != nil || c.current() != nil {
		c.Close()
		return ErrUnavailable
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	defer func() {
		var rejection *NativeRPCError
		if err != nil && !(method == "thread/backgroundTerminals/list" && errors.As(err, &rejection)) {
			c.Close()
		}
	}()
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.conn.SetWriteDeadline(deadline)
	c.conn.SetReadDeadline(deadline)
	if len(assertions) == 1 && assertions[0]() != nil {
		return ErrUnavailable
	}
	if c.conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}) != nil {
		return ErrUnavailable
	}
	for n := 0; n <= maxNotifications; n++ {
		kind, raw, e := c.conn.ReadMessage()
		if e != nil {
			return ErrUnavailable
		}
		if kind != websocket.TextMessage || !uniqueJSON(raw) {
			return ErrProtocol
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(raw, &envelope) != nil || envelope == nil {
			return ErrProtocol
		}
		if _, hasMethod := envelope["method"]; hasMethod {
			if envelope["id"] != nil || envelope["result"] != nil || envelope["error"] != nil {
				return ErrProtocol
			}
			var name string
			if json.Unmarshal(envelope["method"], &name) != nil || !safeText(name, 128) {
				return ErrProtocol
			}
			// Bounded native notifications are ignored, never execution-state evidence.
			continue
		}
		var got uint64
		if json.Unmarshal(envelope["id"], &got) != nil || got != id {
			return ErrProtocol
		}
		hasResult := envelope["result"] != nil
		hasError := envelope["error"] != nil
		if hasResult == hasError {
			return ErrProtocol
		}
		if hasError {
			// This optional read may be unavailable on an older backend. A complete,
			// correlated native rejection does not invalidate the task transport.
			if method == "thread/backgroundTerminals/list" {
				var failure struct {
					Code *int `json:"code"`
				}
				if json.Unmarshal(envelope["error"], &failure) == nil && failure.Code != nil {
					return &NativeRPCError{Code: *failure.Code}
				}
			}
			return ErrUnavailable
		} // Do not expose private native error text.
		if bytes.Equal(bytes.TrimSpace(envelope["result"]), []byte("null")) || json.Unmarshal(envelope["result"], result) != nil {
			return ErrProtocol
		}
		if ctx.Err() != nil || c.current() != nil {
			return ErrUnavailable
		}
		return nil
	}
	return ErrProtocol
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
