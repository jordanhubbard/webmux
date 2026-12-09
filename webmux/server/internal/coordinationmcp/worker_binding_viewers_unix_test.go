//go:build darwin || linux

package coordinationmcp

import (
	"bytes"
	"context"
	"encoding/json"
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
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/codexruntime"
	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

func openBindingProbe(t *testing.T, ctx context.Context, socket string) *bindingProbeRPC {
	t.Helper()
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	conn, response, err := dialer.DialContext(ctx, "ws://localhost/rpc", nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		t.Fatal("private native controller", err)
	}
	reader, writer := io.Pipe()
	t.Cleanup(func() { conn.Close(); reader.Close() })
	go func() {
		defer writer.Close()
		for {
			kind, raw, e := conn.ReadMessage()
			if e != nil || kind != websocket.TextMessage {
				return
			}
			if _, e = writer.Write(append(raw, '\n')); e != nil {
				return
			}
		}
	}()
	rpc := &bindingProbeRPC{out: bindingProbeWriter{conn: conn}, pending: map[uint64]chan bindingProbeReply{}}
	go rpc.read(reader)
	initialized, err := rpc.call(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "webmux-private-viewer-probe", "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}})
	if err != nil {
		t.Fatal(err)
	}
	var handshake struct {
		Agent string `json:"userAgent"`
	}
	if json.Unmarshal(initialized, &handshake) != nil {
		t.Fatal("invalid private handshake")
	}
	t.Logf("private native runtime: %s", handshake.Agent)
	if err = json.NewEncoder(rpc.out).Encode(map[string]any{"method": "initialized"}); err != nil {
		t.Fatal(err)
	}
	return rpc
}

type bindingViewerOutput struct {
	mu   sync.Mutex
	data []byte
}

func (b *bindingViewerOutput) append(raw []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, raw...)
	if len(b.data) > 16384 {
		b.data = append([]byte(nil), b.data[len(b.data)-16384:]...)
	}
}
func (b *bindingViewerOutput) text() string                  { b.mu.Lock(); defer b.mu.Unlock(); return string(b.data) }
func (b *bindingViewerOutput) Write(raw []byte) (int, error) { b.append(raw); return len(raw), nil }

// Use real TUI viewers, the production launch preparer and the native managed
// daemon. The bridge adds registration to the TUI's own start/resume request.
// This qualifies launch transport, not model-driven worker execution.
func TestNativeWorkerBindingSharedViewers(t *testing.T) {
	testNativeWorkerBindingSharedViewers(t, false)
}

func TestNativeManagedTemplateServiceRestart(t *testing.T) {
	testNativeWorkerBindingSharedViewers(t, true)
}

func testNativeWorkerBindingSharedViewers(t *testing.T, serviceRestart bool) {
	if os.Getenv("WEBMUX_QUALIFY_NATIVE_MCP") != "owner-fixture" {
		t.Skip("explicit isolated shared-viewer qualification only")
	}
	binary, helper := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MCP_HELPER")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(helper) {
		t.Fatal("pin native executable and helper")
	}
	version, err := exec.Command(binary, "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "codex-cli "+workerbinding.CodexVersion {
		t.Fatal("requires qualified Codex executable")
	}
	// Darwin's Unix socket path limit is smaller than its default TMPDIR.
	root, err := os.MkdirTemp("/tmp", "wm-views-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	one, two := filepath.Join(root, "one"), filepath.Join(root, "two")
	for _, dir := range []string{home, one, two, filepath.Join(home, "app-server-daemon")} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	ownerAccess := filepath.Join(root, "owner-access.json")
	if err = coordinationclient.WriteAccess(ownerAccess, coordinationclient.Access{Contract: coordination.Contract, Endpoint: "http://127.0.0.1:9", Capability: "wmc1.owner.fixture", Subject: coordination.Ref{Session: "owner-fixture"}}); err != nil {
		t.Fatal(err)
	}
	providerURL := "http://127.0.0.1:9/v1"
	var model *managedRestartModel
	if serviceRestart {
		model = newManagedRestartModel(t)
		providerURL = model.url + "/v1"
	}
	config := fmt.Sprintf(`model = "gpt-6.1-sol"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "read-only"
check_for_update_on_startup = false
[features]
plugins = false
remote_plugin = false
[model_providers.fixture]
name = "No model execution in viewer qualification"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
[analytics]
enabled = false
[projects.%q]
trust_level = "trusted"
[projects.%q]
trust_level = "trusted"
[mcp_servers.owner_fixture]
command = %q
args = ["coordinate", "mcp"]
[mcp_servers.owner_fixture.env]
WEBMUX_COORDINATION_FILE = %q
WEBMUX_COORDINATION_EXPECTED_SESSION = "owner-fixture"
`, providerURL, one, two, helper, ownerAccess)
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	settings := []byte(`{"remoteControlEnabled":false,"featureOverrides":{},"shutdownGraceSeconds":2,"updater":{"autoUpdateEnabled":false,"updateIntervalMinutes":60}}`)
	if err = os.WriteFile(filepath.Join(home, "app-server-daemon", "settings.json"), settings, 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "CODEX_HOME=" + home, "TERM=xterm-256color", "COLORTERM=truecolor", "SHELL=/bin/bash"}
	for _, key := range []string{"PATH", "USER", "LOGNAME", "LANG", "TMPDIR"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	lifecycle := func(ctx context.Context, action string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, binary, "app-server", "daemon", action)
		cmd.Env = env
		cmd.Dir = root
		return cmd.CombinedOutput()
	}
	// Stop only the daemon under this private HOME, even after a partial start.
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), 25*time.Second)
		defer stop()
		if out, e := lifecycle(ctx, "stop"); e != nil {
			t.Errorf("private daemon cleanup: %v %s", e, out)
		}
	})
	startCtx, stop := context.WithTimeout(context.Background(), 90*time.Second)
	raw, err := lifecycle(startCtx, "start")
	stop()
	if err != nil {
		t.Fatalf("private managed daemon startup: %v %s", err, raw)
	}
	var daemon struct {
		PID    int    `json:"pid"`
		Socket string `json:"socketPath"`
		Status string `json:"status"`
	}
	// The CLI emits installation diagnostics and structured lifecycle events
	// before the final identity record; stdout is not a single JSON document.
	identities := 0
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var record struct {
			PID    int    `json:"pid"`
			Socket string `json:"socketPath"`
			Status string `json:"status"`
		}
		if json.Unmarshal(line, &record) == nil && record.Status == "started" && record.PID > 0 && record.Socket != "" {
			daemon = record
			identities++
		}
	}
	if identities != 1 {
		t.Fatalf("private daemon identity missing: %s", raw)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	rpc := openBindingProbe(t, ctx, daemon.Socket)
	t.Setenv("CODEX_HOME", home)
	t.Setenv("WEBMUX_RECOVERY_SESSION", "")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "")
	// Model execution remains disabled. This fixture grants only the read-only
	// live provisioning check used by the production launch preparer.
	provisioning := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/view" || r.Header.Get("Authorization") != "Bearer wmc1.private.viewer.fixture" {
			http.Error(w, "fixture grant unavailable", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	t.Cleanup(provisioning.Close)
	type viewer struct {
		thread, server, public, invocation string
		pid                                int
		done                               <-chan struct{}
	}
	var viewers []viewer
	for i, workspace := range []string{one, two} {
		letter := string(rune('a' + i))
		invocation := strings.Repeat(letter, 32)
		// Resume disposable saved history, as recovered user panes do. A new
		// empty TUI can remain a draft without publishing a loaded conversation.
		threadID := fmt.Sprintf("11111111-1111-4111-8111-%012d", i+1)
		if i == 0 {
			stamp := time.Now().UTC()
			folder := filepath.Join(home, "sessions", stamp.Format("2006/01/02"))
			if e := os.MkdirAll(folder, 0700); e != nil {
				t.Fatal(e)
			}
			records := []map[string]any{
				{"type": "session_meta", "payload": map[string]any{"id": threadID, "session_id": threadID, "timestamp": stamp.Format(time.RFC3339Nano), "cwd": workspace, "originator": "codex", "cli_version": workerbinding.CodexVersion, "source": "cli", "account_scoped": false, "attached_thread": false, "model_provider": "fixture", "history_mode": "legacy", "selected_capability_roots": []string{}}},
				{"type": "response_item", "payload": map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": "Owned identity fixture; no pending work."}}}},
				{"type": "event_msg", "payload": map[string]any{"type": "user_message", "message": "Owned identity fixture; no pending work.", "kind": "plain"}},
			}
			var history bytes.Buffer
			for _, record := range records {
				record["timestamp"] = stamp.Format(time.RFC3339Nano)
				if e := json.NewEncoder(&history).Encode(record); e != nil {
					t.Fatal(e)
				}
			}
			if e := os.WriteFile(filepath.Join(folder, "rollout-"+stamp.Format("2006-01-02T15-04-05")+"-"+threadID+".jsonl"), history.Bytes(), 0600); e != nil {
				t.Fatal(e)
			}
		}

		key, public, cleanup, e := workerbinding.New(invocation)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(cleanup)
		subject := coordination.Ref{Session: "viewer-" + letter}
		access := filepath.Join(root, "access-"+letter+".json")
		if e = coordinationclient.WriteAccess(access, coordinationclient.Access{Contract: coordination.Contract, Endpoint: provisioning.URL, Capability: "wmc1.private.viewer.fixture", Subject: subject}); e != nil {
			t.Fatal(e)
		}
		server := workerbinding.SharedServer
		t.Setenv("WEBMUX_COORDINATION_FILE", access)
		t.Setenv(coordinationclient.WorkerInstanceEnv, invocation)
		t.Setenv(workerbinding.FileEnv, key)
		args := []string{"--no-alt-screen"}
		if i == 0 {
			args = append(args, "resume", threadID)
		}
		prepared, e := coordinationclient.PrepareSharedCodexLaunch(ctx, binary, workspace, helper, public, args, func() error { return nil })
		if e != nil || prepared.Status != "mcp-shared-configured" {
			t.Fatal("production shared launch preparation", prepared.Status, e)
		}
		t.Cleanup(prepared.Close)
		args = prepared.Args

		cmd := exec.Command(binary, args...)
		cmd.Dir = workspace
		cmd.Env = env
		terminal, e := pty.StartWithSize(cmd, &pty.Winsize{Rows: 45, Cols: 140})
		if e != nil {
			t.Fatal(e)
		}
		done := make(chan struct{})
		var waitErr error
		go func() { waitErr = cmd.Wait(); close(done) }()
		t.Cleanup(func() {
			select {
			case <-done:
			default:
				if group, e := syscall.Getpgid(cmd.Process.Pid); e == nil && group == cmd.Process.Pid && group != syscall.Getpgrp() {
					_ = syscall.Kill(-group, syscall.SIGTERM)
				}
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					_ = cmd.Process.Kill()
					<-done
				}
			}
			terminal.Close()
		})
		output := &bindingViewerOutput{}
		go func() {
			buffer := make([]byte, 4096)
			for {
				n, e := terminal.Read(buffer)
				if n > 0 {
					chunk := buffer[:n]
					output.append(chunk)
					if bytes.Contains(chunk, []byte("\x1b[6n")) {
						terminal.Write([]byte("\x1b[1;1R"))
					}
				}
				if e != nil {
					return
				}
			}
		}()
		for deadline := time.Now().Add(15 * time.Second); ; {
			text := output.text()
			if strings.Contains(text, "state=idle:app=codex") && strings.Contains(text, "GPT-6.1-Sol") && (i != 0 || strings.Contains(text, "Owned identity fixture; no pending work.")) {
				if strings.Contains(text, "Running without the shared background server") {
					t.Fatal("viewer fell back to embedded mode")
				}
				break
			}
			select {
			case <-done:
				t.Fatalf("native viewer exited before attachment: %v UI: %s", waitErr, text)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("native viewer did not finish resume: %s", text)
			}
			time.Sleep(100 * time.Millisecond)
		}
	waitSelection:
		for {
			select {
			case observed := <-prepared.Native:
				if observed.Disconnected {
					t.Fatal("native viewer disconnected before reporting its conversation")
				}
				// The bridge clears the selection while a native reply is pending.
				if observed.ThreadID == "" {
					continue
				}
				if !workerbinding.ValidThread(observed.ThreadID) {
					t.Fatal("native viewer reported an invalid conversation")
				}
				if i == 0 && observed.ThreadID != threadID {
					t.Fatal("original native identity changed")
				}
				threadID = observed.ThreadID
				break waitSelection
			case <-done:
				t.Fatalf("native viewer exited before reporting its conversation: %v", waitErr)
			case <-ctx.Done():
				t.Fatal("native launch identity was not observed")
			}
		}
		current := viewer{thread: threadID, server: server, public: public, invocation: invocation, pid: cmd.Process.Pid, done: done}
		row, readErr := rpc.call(ctx, "thread/read", map[string]any{"threadId": threadID, "includeTurns": false})
		var item struct {
			Thread struct{ ID, Cwd string } `json:"thread"`
		}
		if readErr != nil || json.Unmarshal(row, &item) != nil || item.Thread.ID != threadID || item.Thread.Cwd != workspace {
			t.Fatal("native conversation changed during TUI attach", readErr)
		}
		inventory, inventoryErr := rpc.call(ctx, "mcpServerStatus/list", map[string]any{"threadId": threadID})
		var servers struct {
			Data []struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		if inventoryErr != nil || json.Unmarshal(inventory, &servers) != nil {
			t.Fatal("native MCP inventory", inventoryErr)
		}
		ownerPresent := false
		for _, entry := range servers.Data {
			ownerPresent = ownerPresent || entry.Name == "owner_fixture"
		}
		if !ownerPresent {
			t.Fatal("scoped registration replaced the owner's MCP configuration")
		}
		for deadline := time.Now().Add(15 * time.Second); ; {
			proof, e := rpc.bind(ctx, current.thread, current.server, strings.Repeat("c", 32))
			if e == nil && workerbinding.Verify(public, invocation, strings.Repeat("c", 32), current.thread, proof) {
				break
			}
			if e == nil || time.Now().After(deadline) {
				_, _ = terminal.Write([]byte("\x1bOQ"))
				time.Sleep(200 * time.Millisecond)
				t.Fatalf("TUI launch lost scoped registration: %v UI: %s", e, output.text())
			}
			time.Sleep(100 * time.Millisecond)
		}
		viewers = append(viewers, current)
	}
	if viewers[0].thread == viewers[1].thread || viewers[0].pid == viewers[1].pid {
		t.Fatal("viewers did not get distinct identities")
	}
	for i, current := range viewers {
		select {
		case <-current.done:
			t.Fatal("native viewer exited before isolation checks")
		default:
		}
		other := viewers[1-i]
		proof, e := rpc.bind(ctx, current.thread, other.server, strings.Repeat("d", 32))
		if e != nil || !workerbinding.Verify(current.public, current.invocation, strings.Repeat("d", 32), current.thread, proof) || workerbinding.Verify(other.public, other.invocation, strings.Repeat("d", 32), current.thread, proof) {
			t.Fatal("shared launch template confused private invocation grants", e)
		}
		proof, e = rpc.bind(ctx, current.thread, current.server, strings.Repeat("e", 32))
		if e != nil || !workerbinding.Verify(current.public, current.invocation, strings.Repeat("e", 32), current.thread, proof) {
			t.Fatal("second viewer changed first registration", e)
		}
	}
	// Exercise the production manager's explicit upgrade path while both native
	// viewers remain loaded. Their grants must survive the inherited helper change.
	upgraded := filepath.Join(root, "upgraded-webmux")
	in, err := os.Open(helper)
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.OpenFile(upgraded, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		in.Close()
		t.Fatal(err)
	}
	_, copyErr := io.Copy(out, in)
	in.Close()
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		t.Fatal("copy private upgraded helper", copyErr, closeErr)
	}
	if serviceRestart {
		threads := []string{viewers[0].thread, viewers[1].thread}
		assertJobs := model.holdOwnedJobs(t, ctx, rpc, threads)
		verify := func() {
			assertJobs()
			for _, current := range viewers {
				proof, err := rpc.bind(ctx, current.thread, current.server, strings.Repeat("f", 32))
				if err != nil || !workerbinding.Verify(current.public, current.invocation, strings.Repeat("f", 32), current.thread, proof) {
					t.Fatal("service restart changed private invocation grant", err)
				}
			}
		}
		qualifyManagedServiceRestart(t, ctx, root, home, daemon.Socket, helper, upgraded, verify)
	} else if err := codexruntime.EnsureCoordinationTemplate(ctx, daemon.Socket, home, one, upgraded, true, func() error { return nil }); err != nil {
		t.Fatal("production template upgrade", err)
	}
	for _, current := range viewers {
		proof, err := rpc.bind(ctx, current.thread, current.server, strings.Repeat("f", 32))
		if err != nil || !workerbinding.Verify(current.public, current.invocation, strings.Repeat("f", 32), current.thread, proof) {
			t.Fatal("helper upgrade changed private grant", err)
		}
	}
	configBytes, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil || !bytes.Contains(configBytes, []byte(upgraded)) {
		t.Fatal("upgraded helper was not retained", err)
	}
	for _, label := range []string{"a", "b"} {
		if bytes.Contains(configBytes, []byte(filepath.Join(root, "access-"+label+".json"))) {
			t.Fatal("conversation grant entered shared configuration")
		}
	}
	t.Logf("real TUI viewers %d/%d inherit one disabled template on private managed daemon %d; private invocation keys remain distinct", viewers[0].pid, viewers[1].pid, daemon.PID)
}
