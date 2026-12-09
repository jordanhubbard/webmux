package coordinationclient

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	qualifyNativeCodexExecutableMCP(t, false)
}

func TestNativeCodexShellAliasMCP(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("one-shot shell registration uses the Unix native work source")
	}
	qualifyNativeCodexExecutableMCP(t, true)
}

func qualifyNativeCodexExecutableMCP(t *testing.T, useShellAlias bool) {
	t.Helper()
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
	scenarios := []string{"allowed-a", "allowed-b"}
	if useShellAlias {
		scenarios = append(scenarios, "denied", "owner-mcp")
	}
	for index, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			home, workspace := t.TempDir(), t.TempDir()
			file := nativeAccess(t)
			invocation := fmt.Sprintf("%032x", index+1)
			t.Setenv(WorkerInstanceEnv, invocation)
			allowed := strings.HasPrefix(scenario, "allowed-")
			sessionID := "one"
			if useShellAlias {
				sessionID = "eac52968-0e97-45a8-9039-c134726791f9"
			}
			var calls, probes, responses atomic.Int32
			var aliasInvocation atomic.Value
			endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer wmc1.native.fixture" {
					t.Error("native adapter lost scoped capability or method")
					w.WriteHeader(403)
					return
				}
				scope := r.Header.Get(WorkerInstanceHeader)
				if useShellAlias && r.URL.Path == "/view" {
					probes.Add(1)
					if scenario == "denied" {
						w.WriteHeader(403)
						return
					}
					aliasInvocation.Store(scope)
					_, _ = w.Write([]byte("{}"))
					return
				}
				expected := invocation
				if useShellAlias {
					expected, _ = aliasInvocation.Load().(string)
				}
				if r.URL.Path != "/work" || r.URL.Query().Get("after") != "17" || len(expected) != 32 || scope != expected {
					t.Error("native adapter lost scoped route, cursor, capability or invocation")
					w.WriteHeader(403)
					return
				}
				calls.Add(1)
				json.NewEncoder(w).Encode(coordination.WorkerView{Contract: coordination.WorkerContract, NextCursor: 18})
			}))
			defer endpoint.Close()
			if err := WriteAccess(file, Access{Contract: coordination.Contract, Endpoint: endpoint.URL, Capability: "wmc1.native.fixture", Subject: coordination.Ref{Session: sessionID}}); err != nil {
				t.Fatal(err)
			}
			const completed = "WEBMUX_NATIVE_MCP_DONE"
			const withheld = "WEBMUX_NATIVE_MCP_WITHHELD"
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
					if !allowed {
						if name != "" {
							t.Error("native model received a WebMux tool despite the refused access or owner's MCP settings")
						}
						item = nativeFixtureMessage(withheld)
					} else if name == "" {
						names := []string{}
						for _, tool := range body.Tools {
							names = append(names, tool.Name)
						}
						t.Errorf("native model did not receive local tool: %v", names)
						w.WriteHeader(400)
						return
					} else {
						item = map[string]any{"type": "function_call", "id": "fc_fixture", "call_id": "call_fixture", "name": name, "arguments": `{"after":17}`}
						if namespace != "" {
							item["namespace"] = namespace
						}
					}
				} else {
					if n != 2 || !strings.Contains(string(body.Input), coordination.WorkerContract) || !strings.Contains(string(body.Input), "18") {
						t.Error("native model did not receive local work result")
					}
					item = nativeFixtureMessage(completed)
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
			launch := []string{"exec", "--skip-git-repo-check", "--json"}
			if scenario == "owner-mcp" {
				launch = append(launch, "-c", `mcp_servers.owner={command="/usr/bin/true",enabled=false}`)
			}
			launch = append(launch, "Disposable fixture: call webmux_work_status with after 17, then return the marker.")
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, launch...)
			cmd.Dir = workspace
			for _, key := range []string{"PATH", "USER", "LOGNAME", "LANG", "TMPDIR"} {
				if value, ok := os.LookupEnv(key); ok {
					cmd.Env = append(cmd.Env, key+"="+value)
				}
			}
			cmd.Env = append(cmd.Env, "HOME="+home, "CODEX_HOME="+home)
			if useShellAlias {
				runThroughNativeAlias(t, cmd, binary, helper, file, sessionID, invocation)
			} else {
				args, status := NativeLaunch("codex", strings.TrimSpace(string(version)), helper, launch)
				if status != "mcp-configured" {
					t.Fatal(status)
				}
				cmd.Args = append([]string{binary}, args...)
			}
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
			var wantProbes int32
			if useShellAlias {
				wantProbes = 1
			}
			wantCalls, wantResponses, marker := int32(1), int32(2), completed
			if !allowed {
				wantCalls, wantResponses, marker = 0, 1, withheld
			}
			if err != nil || probes.Load() != wantProbes || calls.Load() != wantCalls || responses.Load() != wantResponses || !strings.Contains(string(output), marker) {
				t.Fatalf("native MCP qualification failed: %v probes=%d calls=%d responses=%d\n%s", err, probes.Load(), calls.Load(), responses.Load(), output)
			}
		})
	}
}

func nativeFixtureMessage(text string) map[string]any {
	return map[string]any{"type": "message", "id": "fixture_result", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}}
}

func runThroughNativeAlias(t *testing.T, cmd *exec.Cmd, binary, helper, access, sessionID, shellInstance string) {
	t.Helper()
	cache, recoveryKey := t.TempDir(), strings.Repeat("d", 32)
	stateDirectory := filepath.Join(cache, "webmux", "recovery", sessionID)
	if err := os.MkdirAll(stateDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	state := fmt.Sprintf(`{"key_digest":"%x","recording":false,"revision":1}`, sha256.Sum256([]byte(recoveryKey)))
	if err := os.WriteFile(filepath.Join(stateDirectory, "state.json"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "codex")
	if err := os.Symlink(helper, alias); err != nil {
		t.Fatal(err)
	}
	native := filepath.Join(t.TempDir(), "codex")
	if err := os.Symlink(binary, native); err != nil {
		t.Fatal(err)
	}
	cmd.Path, cmd.Args[0] = alias, alias
	cmd.Env = append(cmd.Env, "WEBMUX_RECOVERY_INSTANCE="+shellInstance, "WEBMUX_RECOVERY_SESSION="+sessionID,
		"WEBMUX_RECOVERY_KEY="+recoveryKey, "WEBMUX_RECOVERY_CACHE_HOME="+cache,
		"WEBMUX_COORDINATION_FILE="+access, "WEBMUX_BROWSER_ORIGINAL_PATH="+filepath.Dir(native))
}
