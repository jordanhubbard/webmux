package coordinationclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
)

// Explicit isolated qualification: the real installed CLI, the real WebMux
// stdio adapter, and a deterministic provider. No production home, daemon,
// credentials, hook trust or sandbox policy is changed. This qualifies MCP
// launch/calls only; it does not establish selected-thread identity.
func TestNativeCodexExecutableMCP(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_NATIVE_MCP") != "owner-fixture" {
		t.Skip("explicit isolated native executable qualification only")
	}
	binary, helper := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MCP_HELPER")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(helper) {
		t.Fatal("pin native executable and WebMux helper")
	}
	version, err := exec.Command(binary, "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "codex-cli 0.174.0" {
		t.Fatal("requires pinned Codex 0.174.0")
	}
	for _, invocation := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32)} {
		t.Run(invocation[:1], func(t *testing.T) {
			home, workspace := t.TempDir(), t.TempDir()
			file := nativeAccess(t)
			t.Setenv(WorkerInstanceEnv, invocation)
			var calls, responses atomic.Int32
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/work" || r.Method != "GET" || r.URL.Query().Get("after") != "17" || r.Header.Get("Authorization") != "Bearer wmc1.native.fixture" || r.Header.Get(WorkerInstanceHeader) != invocation {
					t.Error("native adapter lost scoped route, cursor, capability or invocation")
					w.WriteHeader(403)
					return
				}
				calls.Add(1)
				json.NewEncoder(w).Encode(coordination.WorkerView{Contract: coordination.WorkerContract, NextCursor: 18})
			}))
			defer endpoint.Close()
			if err := WriteAccess(file, Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.native.fixture", Subject: coordination.Ref{Session: "one"}}); err != nil {
				t.Fatal(err)
			}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/responses" || r.Method != "POST" || r.Header.Get("Authorization") != "" {
					t.Error("unexpected provider route or inherited credentials")
					w.WriteHeader(400)
					return
				}
				var body struct {
					Tools []struct {
						Name  string          `json:"name"`
						Type  string          `json:"type"`
						Tools json.RawMessage `json:"tools"`
					} `json:"tools"`
					Input json.RawMessage `json:"input"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("provider request decode")
					w.WriteHeader(400)
					return
				}
				n := responses.Add(1)
				var item map[string]any
				if n == 1 {
					name, namespace := "", ""
					for _, tool := range body.Tools {
						if strings.HasSuffix(tool.Name, "webmux_work_status") {
							name = tool.Name
						}
						if strings.HasPrefix(tool.Name, "mcp__webmux_") {
							var members []struct {
								Name string `json:"name"`
							}
							if json.Unmarshal(tool.Tools, &members) == nil {
								for _, member := range members {
									if member.Name == "webmux_work_status" {
										name, namespace = member.Name, tool.Name
									}
								}
							}
						}
					}
					if name == "" {
						names := []string{}
						for _, tool := range body.Tools {
							names = append(names, tool.Name)
						}
						t.Errorf("native model did not receive local tool: %v", names)
						w.WriteHeader(400)
						return
					}
					item = map[string]any{"type": "function_call", "id": "fc_fixture", "call_id": "call_fixture", "name": name, "arguments": `{"after":17}`}
					if namespace != "" {
						item["namespace"] = namespace
					}
				} else {
					if n != 2 || !strings.Contains(string(body.Input), coordination.WorkerContract) || !strings.Contains(string(body.Input), "18") {
						t.Error("native model did not receive local work result")
					}
					item = map[string]any{"type": "message", "id": "fixture_result", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "WEBMUX_NATIVE_MCP_DONE"}}}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, event := range []any{map[string]any{"type": "response.output_item.done", "item": item}, map[string]any{"type": "response.completed", "response": map[string]any{"id": fmt.Sprintf("fixture_%d", n), "usage": map[string]int{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0}}}} {
					raw, _ := json.Marshal(event)
					fmt.Fprintf(w, "data: %s\n\n", raw)
				}
			}))
			defer provider.Close()
			config := fmt.Sprintf("model = \"mock-model\"\nmodel_provider = \"fixture\"\napproval_policy = \"never\"\nsandbox_mode = \"read-only\"\n[model_providers.fixture]\nname = \"Isolated MCP fixture\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\n[analytics]\nenabled = false\n", provider.URL+"/v1")
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
				t.Fatal(err)
			}
			launch := []string{"exec", "--skip-git-repo-check", "--json", "Disposable fixture: call webmux_work_status with after 17, then return the marker."}
			args, status := NativeLaunch("codex", strings.TrimSpace(string(version)), helper, launch)
			if status != "mcp-configured" {
				t.Fatal(status)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = workspace
			for _, key := range []string{"PATH", "USER", "LOGNAME", "LANG", "TMPDIR"} {
				if value, ok := os.LookupEnv(key); ok {
					cmd.Env = append(cmd.Env, key+"="+value)
				}
			}
			cmd.Env = append(cmd.Env, "HOME="+home, "CODEX_HOME="+home)
			// If this CLI route starts a daemon, stop only the private fixture's
			// daemon. Do not assume exec and the interactive TUI share lifecycle.
			defer func() {
				stopCtx, stop := context.WithTimeout(context.Background(), 20*time.Second)
				defer stop()
				end := exec.CommandContext(stopCtx, binary, "app-server", "daemon", "stop")
				end.Env = cmd.Env
				end.Dir = workspace
				if out, e := end.CombinedOutput(); e != nil {
					t.Errorf("private fixture daemon cleanup: %v %s", e, out)
				}
			}()
			output, err := cmd.CombinedOutput()
			if err != nil || calls.Load() != 1 || responses.Load() != 2 || !strings.Contains(string(output), "WEBMUX_NATIVE_MCP_DONE") {
				t.Fatalf("native MCP qualification failed: %v calls=%d responses=%d\n%s", err, calls.Load(), responses.Load(), output)
			}
			t.Log("real Codex executed scoped WebMux work tool and consumed its result")
		})
	}
}
