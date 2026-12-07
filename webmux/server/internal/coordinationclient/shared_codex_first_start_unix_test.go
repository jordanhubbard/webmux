//go:build darwin || linux

package coordinationclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// First launch must use the production preparer, rather than prestarting a clean
// daemon. All grants/provider values are fixture values under a private home.
func TestNativeSharedCodexFirstStartKeepsBootstrapConversationScoped(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_NATIVE_MCP") != "owner-fixture" {
		t.Skip("explicit isolated native qualification only")
	}
	binary, helper := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MCP_HELPER")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(helper) {
		t.Fatal("pin native executable and helper")
	}
	root, err := os.MkdirTemp("/tmp", "wm-first-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "codex")
	if err := os.MkdirAll(filepath.Join(home, "app-server-daemon"), 0700); err != nil {
		t.Fatal(err)
	}
	config := `model = "gpt-6.1-sol"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "read-only"
cli_auth_credentials_store = "file"
check_for_update_on_startup = false
[model_providers.fixture]
name = "No model execution in first-start qualification"
base_url = "http://127.0.0.1:9/v1"
wire_api = "responses"
requires_openai_auth = false
[features]
plugins = false
remote_plugin = false
enable_mcp_apps = false
recommended_plugins = false
[analytics]
enabled = false
[shell_environment_policy]
inherit = "all"
ignore_default_excludes = true
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "app-server-daemon", "settings.json"), []byte(`{"remoteControlEnabled":false,"featureOverrides":{},"shutdownGraceSeconds":1,"updater":{"autoUpdateEnabled":false,"updateIntervalMinutes":60}}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	t.Setenv("CODEX_HOME", home)
	t.Setenv("OPENAI_API_KEY", "fixture-owner-provider-key")
	t.Setenv("CODEX_THREAD_ID", "fixture-launcher-thread")
	t.Setenv("CODEX_SESSION_ID", "fixture-launcher-session")
	t.Setenv("WEBMUX_RECOVERY_KEY", "fixture-launcher-recovery-key")
	t.Setenv("WEBMUX_FUTURE_SESSION_CONTEXT", "fixture-future-context")
	accessPath := nativeAccess(t)
	access, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	view := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/view" || r.Header.Get("Authorization") != "Bearer "+access.Capability {
			http.Error(w, "fixture grant refused", http.StatusForbidden)
			return
		}
		_, _ = fmt.Fprint(w, `{}`)
	}))
	t.Cleanup(view.Close)
	access.Endpoint = view.URL
	if err := WriteAccess(accessPath, access); err != nil {
		t.Fatal(err)
	}
	invocation := strings.Repeat("a", 32)
	file, public, cleanup, err := workerbinding.New(invocation)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	t.Setenv(WorkerInstanceEnv, invocation)
	t.Setenv(workerbinding.FileEnv, file)
	// Register cleanup before the very first production startup, including a
	// failed preparation that already published an owned detached child.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, "app-server", "daemon", "stop")
		cmd.Dir = root
		cmd.Env = sharedCodexDaemonEnvironment(os.Environ())
		if _, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("private daemon cleanup: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	prepared, err := PrepareSharedCodexLaunch(ctx, binary, root, helper, public, nil, func() error { return nil })
	if err != nil || prepared.Status != "mcp-shared-configured" || len(prepared.Args) < 2 {
		t.Fatal("production first startup failed", prepared.Status, err)
	}
	t.Cleanup(prepared.Close)

	dial := func(socket string) *websocket.Conn {
		dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second, NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}}
		conn, response, err := dialer.DialContext(ctx, "ws://localhost/rpc", nil)
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		if err != nil {
			t.Fatal("private native connection failed", err)
		}
		conn.SetReadLimit(1 << 20)
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	sequence := 0
	rpc := func(conn *websocket.Conn, method string, params any) (json.RawMessage, error) {
		sequence++
		id := sequence
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		if err := conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return nil, err
		}
		for n := 0; n < 64; n++ {
			var message struct {
				ID     int             `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if err := conn.ReadJSON(&message); err != nil {
				return nil, err
			}
			if message.Method != "" {
				if message.ID != 0 {
					_ = conn.WriteJSON(map[string]any{"id": message.ID, "error": map[string]any{"code": -32601, "message": "no interactive fixture approval"}})
				}
				continue
			}
			if message.ID != id {
				return nil, fmt.Errorf("unexpected private response identity")
			}
			if len(message.Error) != 0 {
				return nil, fmt.Errorf("private native operation refused")
			}
			return message.Result, nil
		}
		return nil, fmt.Errorf("private native notification limit")
	}
	initialize := func(conn *websocket.Conn) {
		if _, err := rpc(conn, "initialize", map[string]any{"clientInfo": map[string]string{"name": "webmux-first-start-fixture", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}); err != nil {
			t.Fatal(err)
		}
		if err := conn.WriteJSON(map[string]string{"method": "initialized"}); err != nil {
			t.Fatal(err)
		}
	}
	granted := dial(strings.TrimPrefix(prepared.Args[1], "unix://"))
	initialize(granted)
	raw, err := rpc(granted, "thread/start", map[string]any{"cwd": root})
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err != nil || json.Unmarshal(raw, &started) != nil || !workerbinding.ValidThread(started.Thread.ID) {
		t.Fatal("private granted thread unavailable", err)
	}
	// The launcher may use an invocation-specific registration or the managed
	// shared template. Discovery is only a routing hint; its signing proof below
	// must still match this exact invocation's private key and native thread.
	raw, err = rpc(granted, "mcpServerStatus/list", map[string]any{"threadId": started.Thread.ID})
	var inventory struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err != nil || json.Unmarshal(raw, &inventory) != nil {
		t.Fatal("private registration inventory unavailable", err)
	}
	server, matches := "", 0
	for _, entry := range inventory.Data {
		if workerbinding.ValidServerName(entry.Name) {
			server = entry.Name
			matches++
		}
	}
	if matches != 1 {
		t.Fatal("ambiguous private registration", matches)
	}
	nonce := strings.Repeat("c", 32)
	raw, err = rpc(granted, "mcpServer/tool/call", map[string]any{"threadId": started.Thread.ID, "server": server, "tool": workerbinding.Tool, "arguments": map[string]string{"nonce": nonce}})
	var signed struct {
		Proof   workerbinding.Proof `json:"structuredContent"`
		IsError bool                `json:"isError"`
	}
	if err != nil || json.Unmarshal(raw, &signed) != nil || signed.IsError || !workerbinding.Verify(public, invocation, nonce, started.Thread.ID, signed.Proof) {
		t.Fatal("conversation lost its scoped signing grant", err)
	}

	bare := dial(filepath.Join(home, "app-server-control", "app-server-control.sock"))
	initialize(bare)
	raw, err = rpc(bare, "thread/start", map[string]any{"cwd": root})
	var other struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err != nil || json.Unmarshal(raw, &other) != nil || !workerbinding.ValidThread(other.Thread.ID) {
		t.Fatal("private ungranted thread unavailable", err)
	}
	if _, err := rpc(bare, "mcpServer/tool/call", map[string]any{"threadId": other.Thread.ID, "server": server, "tool": workerbinding.Tool, "arguments": map[string]string{"nonce": nonce}}); err == nil {
		t.Fatal("ungranted conversation inherited the launcher's MCP registration")
	}
	raw, err = rpc(bare, "command/exec", map[string]any{"command": []string{os.Args[0], "-test.run=^TestSharedCodexDaemonEnvironmentChild$"}, "cwd": root, "timeoutMs": 8000, "outputBytesCap": 4096, "env": map[string]string{"GO_WANT_SHARED_DAEMON_ENV_CHILD": "1", "GO_SHARED_DAEMON_NATIVE_PROBE": "1"}})
	var output struct {
		ExitCode int    `json:"exitCode"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}
	if err != nil || json.Unmarshal(raw, &output) != nil || output.ExitCode != 0 || output.Stdout != "clean" {
		t.Fatal("native child inherited pane bootstrap context", err, output.ExitCode)
	}
	t.Log("production first launch: native child has no ambient pane context; granted conversation signs; ungranted conversation refused; zero model requests")
}
