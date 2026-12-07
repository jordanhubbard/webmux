//go:build darwin || linux

package coordinationmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// Minimal disposable native fixture controller, separate from production's native RPC
// allowlist. Multiplexing is essential: the outer work call awaits HTTP while
// its server makes a fresh binding challenge on the very same MCP connection.
type bindingProbeWriter struct{ conn *websocket.Conn }

func (w bindingProbeWriter) Write(raw []byte) (int, error) {
	if err := w.conn.WriteMessage(websocket.TextMessage, raw); err != nil {
		return 0, err
	}
	return len(raw), nil
}

type bindingProbeReply struct {
	result json.RawMessage
	err    error
}
type bindingProbeRPC struct {
	write   sync.Mutex
	mu      sync.Mutex
	next    uint64
	pending map[uint64]chan bindingProbeReply
	failure error
	out     io.Writer
}

func (p *bindingProbeRPC) read(in io.Reader) {
	decoder := json.NewDecoder(io.LimitReader(in, 16<<20))
	for {
		var row struct {
			ID     uint64          `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		err := decoder.Decode(&row)
		p.mu.Lock()
		if err != nil {
			p.failure = err
			for _, reply := range p.pending {
				reply <- bindingProbeReply{err: err}
			}
			p.pending = map[uint64]chan bindingProbeReply{}
			p.mu.Unlock()
			return
		}
		if row.Method != "" {
			p.mu.Unlock()
			continue
		}
		reply := p.pending[row.ID]
		delete(p.pending, row.ID)
		p.mu.Unlock()
		if reply == nil {
			continue
		}
		if len(row.Error) > 0 {
			reply <- bindingProbeReply{err: fmt.Errorf("native binding probe RPC refused: %.1024s", row.Error)}
		} else {
			reply <- bindingProbeReply{result: row.Result}
		}
	}
}
func (p *bindingProbeRPC) call(parent context.Context, method string, params any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	p.mu.Lock()
	if p.failure != nil {
		err := p.failure
		p.mu.Unlock()
		return nil, err
	}
	p.next++
	id := p.next
	reply := make(chan bindingProbeReply, 1)
	p.pending[id] = reply
	p.mu.Unlock()
	p.write.Lock()
	err := json.NewEncoder(p.out).Encode(map[string]any{"id": id, "method": method, "params": params})
	p.write.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case result := <-reply:
		return result.result, result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (p *bindingProbeRPC) bind(ctx context.Context, thread, server, nonce string) (workerbinding.Proof, error) {
	raw, err := p.call(ctx, "mcpServer/tool/call", map[string]any{"threadId": thread, "server": server, "tool": workerbinding.Tool, "arguments": map[string]any{"nonce": nonce}})
	var result struct {
		Proof   workerbinding.Proof `json:"structuredContent"`
		IsError bool                `json:"isError"`
	}
	if err != nil {
		return workerbinding.Proof{}, err
	}
	if json.Unmarshal(raw, &result) != nil || result.IsError {
		return workerbinding.Proof{}, errors.New("binding signer refused challenge")
	}
	return result.Proof, nil
}

func TestNativeWorkerBindingIsolatedExecutable(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_NATIVE_MCP") != "owner-fixture" {
		t.Skip("explicit isolated native registration qualification only")
	}
	binary, helper := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MCP_HELPER")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(helper) {
		t.Fatal("pin native executable and same-source WebMux helper")
	}
	version, err := exec.Command(binary, "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "codex-cli "+workerbinding.CodexVersion {
		t.Fatal("requires qualified Codex executable")
	}
	root, err := os.MkdirTemp("", "wm-bind-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	home, workspace := filepath.Join(root, "home"), filepath.Join(root, "workspace")
	for _, dir := range []string{home, workspace} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := `model = "mock-model"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "read-only"
[model_providers.fixture]
name = "No model calls in native binding qualification"
base_url = "http://127.0.0.1:9/v1"
wire_api = "responses"
requires_openai_auth = false
[analytics]
enabled = false
`
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "native.sock")
	cmd := exec.Command(binary, "app-server", "--listen", "unix://"+socket)
	cmd.Dir = workspace
	for _, key := range []string{"PATH", "USER", "LOGNAME", "LANG", "TMPDIR"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+home, "CODEX_HOME="+home)
	log, err := os.OpenFile(filepath.Join(root, "native.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stderr = log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for deadline := time.Now().Add(12 * time.Second); ; {
		if info, e := os.Stat(socket); e == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("private native socket startup deadline")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err = os.Chmod(socket, 0600); err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	conn, response, err := dialer.DialContext(ctx, "ws://localhost/rpc", nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	stdout, writer := io.Pipe()
	defer stdout.Close()
	go func() {
		defer writer.Close()
		for {
			kind, raw, e := conn.ReadMessage()
			if e != nil {
				return
			}
			if kind != websocket.TextMessage {
				return
			}
			if _, e = writer.Write(append(raw, '\n')); e != nil {
				return
			}
		}
	}()
	stdin := bindingProbeWriter{conn: conn}
	rpc := &bindingProbeRPC{out: stdin, pending: map[uint64]chan bindingProbeReply{}}
	go rpc.read(stdout)
	if _, err = rpc.call(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "webmux-private-binding-probe", "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}}); err != nil {
		t.Fatal(err)
	}
	if err = json.NewEncoder(stdin).Encode(map[string]any{"method": "initialized"}); err != nil {
		t.Fatal(err)
	}
	typed, err := native.DialForOwnerReviews(ctx, socket)
	if err != nil {
		t.Fatal("production native client", err)
	}
	defer typed.Close()
	producer := filepath.Join(root, "reservations.json")
	reservations, _ := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: "binding-fixture", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}})
	if err = os.WriteFile(producer, reservations, 0600); err != nil {
		t.Fatal(err)
	}
	catalog, err := native.NewAuthorizedCatalog(typed, native.Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []native.ReservationSource{{Path: producer, ApplicationID: "binding-fixture"}}})
	if err != nil {
		t.Fatal(err)
	}
	type target struct {
		thread, server, invocation, public, nonce string
		task                                      native.TaskSnapshot
		worker                                    coordination.Ref
	}
	var current atomic.Pointer[target]
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		selected := current.Load()
		if selected == nil || (r.URL.Path != "/work" && r.URL.Path != "/availability") || r.Header.Get("Authorization") != "Bearer wmc1.binding.fixture" || r.Header.Get(coordinationclient.WorkerInstanceHeader) != selected.invocation {
			t.Error("wrong source for reentrant challenge")
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/availability" && (r.Method != "POST" || r.Header.Get(coordinationclient.NativeCandidateHeader) != selected.thread) {
			t.Error("native MCP metadata lost before scoped HTTP intake")
			w.WriteHeader(400)
			return
		}
		proof, e := catalog.WorkerBinding(ctx, "fixture-owner", selected.task, selected.server, selected.public, selected.invocation, selected.nonce, func() error { return nil })
		if e != nil || !workerbinding.Verify(selected.public, selected.invocation, selected.nonce, selected.thread, proof) {
			t.Errorf("reentrant binding challenge failed: %v", e)
			w.WriteHeader(409)
			return
		}
		if r.URL.Path == "/availability" {
			json.NewEncoder(w).Encode(coordination.WorkOffer{Worker: selected.worker, Invocation: selected.invocation, Revision: 1, Available: true, NativeUnavailable: "Transport fixture only; no work execution admitted."})
			return
		}
		json.NewEncoder(w).Encode(coordination.WorkerView{Contract: coordination.WorkerContract, NextCursor: 18})
	}))
	defer endpoint.Close()
	var targets []target
	var cleanups []func()
	for _, letter := range []string{"a", "b"} {
		invocation := strings.Repeat(letter, 32)
		key, pub, cleanup, e := workerbinding.New(invocation)
		if e != nil {
			t.Fatal(e)
		}
		defer cleanup()
		cleanups = append(cleanups, cleanup)
		access := filepath.Join(root, "access-"+letter+".json")
		if e = coordinationclient.WriteAccess(access, coordinationclient.Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.binding.fixture", Subject: coordination.Ref{Session: "fixture-pane-" + letter}}); e != nil {
			t.Fatal(e)
		}
		server := coordinationclient.NativeMCPServerName(coordination.Ref{Session: "fixture-pane-" + letter}, invocation)
		raw, e := rpc.call(ctx, "thread/start", map[string]any{"cwd": workspace, "config": map[string]any{"mcp_servers": map[string]any{server: map[string]any{"command": helper, "args": []string{"coordinate", "mcp"}, "env": map[string]string{"WEBMUX_COORDINATION_FILE": access, "WEBMUX_COORDINATION_EXPECTED_SESSION": "fixture-pane-" + letter, coordinationclient.WorkerInstanceEnv: invocation, workerbinding.FileEnv: key}}}}})
		var created struct {
			Thread struct {
				ID string `json:"id"`
			} `json:"thread"`
		}
		if e != nil || json.Unmarshal(raw, &created) != nil || created.Thread.ID == "" {
			t.Fatal("private thread creation", e)
		}
		// Only the disposable fixture owner sets a paused test goal. Production
		// native clients continue refusing thread/goal/set and never set status.
		if _, e = rpc.call(ctx, "thread/goal/set", map[string]any{"threadId": created.Thread.ID, "objective": "Disposable binding qualification; preserve original scope.", "status": "paused", "origin": "user"}); e != nil {
			t.Fatal("private fixture goal", e)
		}
		thread, _, e := catalog.ReadThread(ctx, "fixture-owner", created.Thread.ID, func() error { return nil })
		if e != nil {
			t.Fatal(e)
		}
		task, e := catalog.Task(ctx, "fixture-owner", thread, func() error { return nil })
		if e != nil || task.Kind != "goal" {
			t.Fatal("private native goal binding", e)
		}
		selected := target{thread: created.Thread.ID, server: server, invocation: invocation, public: pub, nonce: strings.Repeat("c", 32), task: task, worker: coordination.Ref{Session: "fixture-pane-" + letter}}
		targets = append(targets, selected)
		current.Store(&selected)
		proof, e := rpc.bind(ctx, selected.thread, server, selected.nonce)
		if e != nil || !workerbinding.Verify(pub, invocation, selected.nonce, selected.thread, proof) {
			t.Fatal("native adapter signature", e)
		}
		raw, e = rpc.call(ctx, "mcpServer/tool/call", map[string]any{"threadId": selected.thread, "server": server, "tool": "webmux_work_status", "arguments": map[string]any{"after": 17}})
		var work struct {
			IsError bool                    `json:"isError"`
			View    coordination.WorkerView `json:"structuredContent"`
		}
		if e != nil || json.Unmarshal(raw, &work) != nil || work.IsError || work.View.NextCursor != 18 {
			t.Fatalf("native tool reentrancy refused: %v %s", e, raw)
		}
		raw, e = rpc.call(ctx, "mcpServer/tool/call", map[string]any{"threadId": selected.thread, "server": server, "tool": "webmux_worker_availability", "arguments": map[string]any{"available": true}})
		var offered struct {
			IsError bool                   `json:"isError"`
			Offer   coordination.WorkOffer `json:"structuredContent"`
		}
		if e != nil || json.Unmarshal(raw, &offered) != nil || offered.IsError || offered.Offer.Revision != 1 || offered.Offer.NativeQualified {
			t.Fatalf("native availability metadata/reentrant binding refused: %v %s", e, raw)
		}
	}
	if _, err = rpc.bind(ctx, targets[1].thread, targets[0].server, strings.Repeat("d", 32)); err == nil {
		t.Fatal("native daemon routed an unrelated registration")
	}
	other, err := rpc.bind(ctx, targets[1].thread, targets[1].server, targets[0].nonce)
	if err != nil || workerbinding.Verify(targets[0].public, targets[0].invocation, targets[0].nonce, targets[0].thread, other) {
		t.Fatal("another invocation impersonated the first", err)
	}
	cleanups[0]()
	if _, err = rpc.bind(ctx, targets[0].thread, targets[0].server, strings.Repeat("e", 32)); err == nil {
		t.Fatal("surviving native MCP pipe signed after invocation teardown")
	}
	t.Log(fmt.Sprintf("real Codex %s: two registrations, reentrant signed challenges, cross-invocation refusal and teardown qualified; no model calls or production state", workerbinding.CodexVersion))
}
