//go:build darwin || linux

package coordinationclient

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// codexBridge keeps one native connection per real TUI connection. It forwards
// native messages, approvals, prompts, responses and reconnects without issuing
// requests itself. Only the TUI's own thread start/resume config gains a scoped
// registration. Its lifetime belongs to the wrapper, not the WebMux service.
type codexBridge struct {
	socket, upstream, directory string
	registration                sharedCodexRegistration
	permit                      func() error
	native                      chan string
	server                      *http.Server
	once                        sync.Once
	mu                          sync.Mutex
	closed, busy, observed      bool
	connections                 map[*websocket.Conn]bool
}

func newCodexBridge(upstream, directory string, p sharedCodexRegistration, permit func() error) (*codexBridge, error) {
	dir, err := os.MkdirTemp("/tmp", "wmb-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "native.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err = os.Chmod(socket, 0600); err != nil {
		listener.Close()
		_ = os.RemoveAll(dir)
		return nil, err
	}
	b := &codexBridge{socket: socket, upstream: upstream, directory: directory, registration: p, permit: permit, native: make(chan string, 1), connections: map[*websocket.Conn]bool{}}
	b.server = &http.Server{Handler: http.HandlerFunc(b.serve), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = b.server.Serve(listener) }()
	return b, nil
}
func (b *codexBridge) close() {
	b.once.Do(func() {
		b.mu.Lock()
		b.closed = true
		for conn := range b.connections {
			_ = conn.Close()
		}
		b.mu.Unlock()
		_ = b.server.Close()
		_ = os.RemoveAll(filepath.Dir(b.socket))
	})
}
func (b *codexBridge) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/rpc" || r.Header.Get("Origin") != "" {
		http.Error(w, "unavailable", http.StatusForbidden)
		return
	}
	b.mu.Lock()
	if b.closed || b.busy {
		b.mu.Unlock()
		http.Error(w, "unavailable", http.StatusConflict)
		return
	}
	b.busy = true
	b.mu.Unlock()
	defer func() { b.mu.Lock(); b.busy = false; b.mu.Unlock() }()
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second, NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		// A fresh frontend reconnect can reach a restarted same-account daemon.
		// Pin this particular socket across its dial; never replay native input.
		check, err := native.CheckLocalEndpoint(b.upstream)
		if err != nil {
			return nil, err
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", b.upstream)
		if err != nil {
			return nil, err
		}
		if err = check(); err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, nil
	}}
	up, response, err := dialer.DialContext(r.Context(), "ws://localhost/rpc", nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		http.Error(w, "native endpoint unavailable", http.StatusBadGateway)
		return
	}
	defer up.Close()
	down, err := (&websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer down.Close()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.connections[up], b.connections[down] = true, true
	b.mu.Unlock()
	defer func() { b.mu.Lock(); delete(b.connections, up); delete(b.connections, down); b.mu.Unlock() }()
	var pendingMu sync.Mutex
	pending := map[string]string{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer up.Close()
		defer down.Close()
		for {
			kind, raw, e := down.ReadMessage()
			if e != nil {
				return
			}
			if kind == websocket.TextMessage {
				modified, id, target := b.inject(raw)
				raw = modified
				if id != "" {
					pendingMu.Lock()
					if len(pending) < 64 {
						pending[id] = target
					}
					pendingMu.Unlock()
				}
			}
			if up.WriteMessage(kind, raw) != nil {
				return
			}
		}
	}()
	for {
		kind, raw, e := up.ReadMessage()
		if e != nil {
			break
		}
		if kind == websocket.TextMessage {
			var envelope struct {
				ID     json.RawMessage `json:"id"`
				Result struct {
					Thread struct{ ID, Cwd string } `json:"thread"`
				} `json:"result"`
			}
			if json.Unmarshal(raw, &envelope) == nil && len(envelope.ID) > 0 {
				id := string(envelope.ID)
				pendingMu.Lock()
				target, ok := pending[id]
				delete(pending, id)
				pendingMu.Unlock()
				thread := envelope.Result.Thread
				if ok && workerbinding.ValidThread(thread.ID) && thread.Cwd == b.directory && (target == "" || target == thread.ID) {
					b.mu.Lock()
					if !b.observed {
						b.observed = true
						b.native <- thread.ID
					}
					b.mu.Unlock()
				}
			}
		}
		if down.WriteMessage(kind, raw) != nil {
			break
		}
	}
	_ = up.Close()
	_ = down.Close()
	<-done
}

// inject leaves unrelated methods byte-for-byte intact and never overwrites an
// explicit MCP policy. RawMessage preserves arbitrary native fields and IDs.
func (b *codexBridge) inject(raw []byte) ([]byte, string, string) {
	var request map[string]json.RawMessage
	if json.Unmarshal(raw, &request) != nil {
		return raw, "", ""
	}
	var method string
	if json.Unmarshal(request["method"], &method) != nil || method != "thread/start" && method != "thread/resume" || len(request["id"]) == 0 || len(request["id"]) > 256 {
		return raw, "", ""
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(request["params"], &params) != nil || params == nil {
		return raw, "", ""
	}
	target := ""
	if method == "thread/resume" {
		if json.Unmarshal(params["threadId"], &target) != nil || !workerbinding.ValidThread(target) {
			return raw, "", ""
		}
		for _, k := range []string{"history", "path"} {
			if v := params[k]; len(v) > 0 && string(v) != "null" && string(v) != `""` {
				return raw, "", ""
			}
		}
	}
	// A lost coordination grant must not disable the owner's terminal transport.
	// It only prevents installing a new WebMux registration on a future thread.
	if b.permit() != nil {
		return raw, "", ""
	}
	var config map[string]json.RawMessage
	if v := params["config"]; len(v) > 0 && string(v) != "null" {
		if json.Unmarshal(v, &config) != nil || config == nil {
			return raw, "", ""
		}
	}
	if config == nil {
		config = map[string]json.RawMessage{}
	}
	ownerFeatures := false
	for k := range config {
		if k == "mcp_servers" || strings.HasPrefix(k, "mcp_servers.") {
			return raw, "", ""
		}
		ownerFeatures = ownerFeatures || k == "features" || strings.HasPrefix(k, "features.")
	}
	// Official Codex 0.174 leaves ordinary MCP list-change handling off by
	// default. Opt in only this managed conversation, alongside its private
	// registration. Never edit the daemon/user configuration or override a
	// feature policy supplied in the owner's native request. Loaded resumes
	// may retain their original config; this is not a hot-upgrade guarantee.
	if !ownerFeatures {
		config["features.mcp_tool_list_changed"] = json.RawMessage("true")
	}
	p := b.registration
	spec := map[string]any{"command": p.Helper, "args": []string{"coordinate", "mcp"}, "env": map[string]string{"WEBMUX_COORDINATION_FILE": p.AccessFile, "WEBMUX_COORDINATION_EXPECTED_SESSION": p.Session, WorkerInstanceEnv: p.Invocation, workerbinding.FileEnv: p.CredentialFile}}
	// Coordinator mode authorizes this capability-scoped local protocol. Native
	// MCP write approvals otherwise reject its announcements/receipts under
	// approval_policy=never. Approve only these bounded protocol methods, never
	// the legacy action tool, shell execution or another MCP server.
	tools := map[string]any{}
	for _, name := range []string{"webmux_work_report", "webmux_work_request", "webmux_worker_availability", "webmux_assignment_report", "webmux_work_decision"} {
		tools[name] = map[string]string{"approval_mode": "approve"}
	}
	spec["tools"] = tools
	if p.Template {
		// Inherit command/args from the disabled managed template, so future
		// helper upgrades can refresh loaded threads. Private grants and bounded
		// approval policy belong solely to this invocation's conversation.
		for key, value := range map[string]any{"enabled": true, "env": spec["env"], "tools": tools} {
			config["mcp_servers."+p.Server+"."+key], _ = json.Marshal(value)
		}
	} else {
		encoded, _ := json.Marshal(spec)
		config["mcp_servers."+p.Server] = encoded
	}
	params["config"], _ = json.Marshal(config)
	if method == "thread/start" && (len(params["cwd"]) == 0 || string(params["cwd"]) == "null") {
		params["cwd"], _ = json.Marshal(b.directory)
	}
	request["params"], _ = json.Marshal(params)
	modified, err := json.Marshal(request)
	if err != nil {
		return raw, "", ""
	}
	return modified, string(request["id"]), target
}
