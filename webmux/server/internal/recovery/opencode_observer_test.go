package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOpenCodeRequestUsesConversationDirectory(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "project with space and % escaping")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/config" {
			t.Errorf("path = %q, want /api/config", request.URL.Path)
		}
		location, err := url.PathUnescape(request.Header.Get("X-OpenCode-Directory"))
		if err != nil || location != directory {
			t.Errorf("location = %q, error = %v, want %q", location, err, directory)
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer server.Close()
	observer := &openCodeObserver{base: server.URL, done: make(chan struct{}), client: server.Client(), directory: directory}
	if _, _, err := observer.readProfileRoute(context.Background(), "/api/config"); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeObserverEligibilityAndStartupFraming(t *testing.T) {
	for _, version := range []string{openCodeV2Version, "opencode v2.5.1"} {
		for _, args := range [][]string{{}, {"--session", "ses_12345678"}, {"--standalone"}} {
			if !openCodeObserverEligible(version, args) {
				t.Fatalf("eligible arguments refused for %s: %v", version, args)
			}
		}
	}
	for _, args := range [][]string{{"--prompt", "original user request"}, {"--server", "http://localhost:4096"}, {"run", "task"}, {"--continue"}, {"--fork"}, {"../other-project"}, {"--session", "bad"}, {"--session"}, {"--auto=true"}, {"--unknown"}} {
		if openCodeObserverEligible("opencode v2.4.1", args) {
			t.Fatalf("unsafe/unqualified arguments admitted: %v", args)
		}
	}
	if openCodeObserverEligible("opencode v2.4.2", nil) {
		t.Fatal("unqualified version admitted")
	}
	output := &openCodeStartup{url: make(chan string, 1)}
	_, _ = output.Write([]byte("server listening on http://127.0.0.1:5"))
	select {
	case <-output.url:
		t.Fatal("partial port accepted")
	default:
	}
	_, _ = output.Write([]byte("3575\n"))
	select {
	case value := <-output.url:
		if value != "http://127.0.0.1:53575" {
			t.Fatal(value)
		}
	default:
		t.Fatal("complete native endpoint missing")
	}
}

func TestOpenCodeReceiptIdentityAndResponseBoundaries(t *testing.T) {
	expected := OpenCodeStatus{Session: "ses_12345678", Generation: strings.Repeat("a", 32), Directory: t.TempDir(), Phase: "active"}
	receipt := OpenCodeAdviceReceipt{ID: "dispatch", Generation: expected.Generation, Entry: openCodeMessageID("dispatch"), Digest: OpenCodeAdviceDigest("advice"), Outcome: "journaled"}
	if !VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "advice") {
		t.Fatal("valid receipt refused")
	}
	if VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "changed") {
		t.Fatal("changed advice accepted")
	}
	receipt.Step = &OpenCodeStepReceipt{Assistant: "msg_fixture", Delivered: 4, Started: 5, Settled: 7, Outcome: "completed"}
	if !VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "advice") {
		t.Fatal("matching delivered advice with step evidence was refused")
	}
	key, nonce := strings.Repeat("b", 32), strings.Repeat("c", 32)
	result := OpenCodeActionResult{Session: "fixture-terminal", Instance: expected.Generation, Nonce: nonce, Receipt: &receipt}
	result.MAC = workSourceMAC(key, result)
	if !VerifyOpenCodeActionResult(result, key, result.Session, result.Instance, nonce) {
		t.Fatal("signed OpenCode step evidence was refused")
	}
	receipt.Step.Outcome = "failed"
	if VerifyOpenCodeActionResult(result, key, result.Session, result.Instance, nonce) {
		t.Fatal("modified OpenCode step outcome retained its signature")
	}
	receipt.Outcome = "queued"
	if VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "advice") {
		t.Fatal("queued advice accepted with a settled step outcome")
	}
	for _, body := range []string{`{"data":null}`, `{"data":{}} {"data":{}}`, `{"data":{},"unexpected":true}`, strings.Repeat("x", 129<<10)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
		o := &openCodeObserver{base: server.URL, done: make(chan struct{}), client: server.Client()}
		var value map[string]any
		if _, err := o.request(context.Background(), "GET", "/", nil, &value); err == nil {
			t.Errorf("invalid envelope accepted: %.50s", body)
		}
		server.Close()
	}
}

func TestOpenCodeProfileProofTracksConfigurationAndPermissions(t *testing.T) {
	readProfile := func(config, agents, plugins, key, expected string) (string, error) {
		t.Helper()
		var firstAgentRequest, firstPluginRequest sync.Once
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/config":
				_, _ = io.WriteString(w, config)
			case "/api/agent":
				response := agents
				firstAgentRequest.Do(func() { response = `{"data":[]}` })
				_, _ = io.WriteString(w, response)
			case "/api/plugin":
				response := plugins
				firstPluginRequest.Do(func() { response = `{"data":[]}` })
				_, _ = io.WriteString(w, response)
			case "/api/provider", "/api/skill", "/api/integration":
				_, _ = io.WriteString(w, `{"data":[]}`)
			case "/api/model":
				_, _ = io.WriteString(w, `{"data":[{"id":"coder","modelID":"coder","providerID":"fixture"}]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer server.Close()
		observer := &openCodeObserver{base: server.URL, done: make(chan struct{}), client: server.Client()}
		return observer.profile(t.Context(), key, expected, Activity{}, nil)
	}
	const plugins = `{"data":[{"id":"builtin","state":{"status":"active"},"source":{"type":"builtin"}},{"id":"other","state":{"status":"active"},"source":{"type":"builtin"}}]}`
	profile := func(config, agents, key, expected string) string {
		t.Helper()
		proof, err := readProfile(config, agents, plugins, key, expected)
		if err != nil || !currentOpenCodeProfile(proof) {
			t.Fatalf("profile witness failed: %v", err)
		}
		return proof
	}
	const agent = `{"location":{"directory":"/fixture"},"data":[{"permissions":["ask"]}]}`
	const config = `[{"type":"path","info":{"endpoint":"original","model":"fixture"}}]`
	witness := profile(config, agent, "fixture-key", "")
	if witness != profile(`[{"info":{"model":"fixture","endpoint":"original"},"type":"path"}]`, agent, "fixture-key", "") {
		t.Fatal("object key order changed the OpenCode profile proof")
	}
	if witness == profile(strings.ReplaceAll(config, "original", "changed"), agent, "fixture-key", witness) ||
		witness == profile(config, strings.ReplaceAll(agent, "ask", "allow"), "fixture-key", witness) ||
		witness == profile(config, agent, "different-key", witness) {
		t.Fatal("the proof failed to bind the profile to its configuration, permissions, or session key")
	}
	tighter := strings.ReplaceAll(agent, `["ask"]`, `["ask",{"action":"browser","effect":"deny","resource":"*"},{"action":"skill","effect":"deny","resource":"browser"}]`)
	if profile(config, tighter, "fixture-key", witness) != witness {
		t.Fatal("a newly unavailable browser invalidated an otherwise unchanged profile")
	}
	strict := profile(config, tighter, "fixture-key", "")
	if strict == profile(config, agent, "fixture-key", strict) {
		t.Fatal("losing the browser denials widened the original profile")
	}
	const missing = `{"data":[{"id":"builtin","state":{"status":"active"},"source":{"type":"builtin"}}]}`
	if changed, err := readProfile(config, agent, missing, "fixture-key", witness); err != nil || changed == witness {
		t.Fatalf("the profile did not detect a missing plugin: %v", err)
	}
	const failed = `{"data":[{"id":"builtin","state":{"status":"active"},"source":{"type":"builtin"}},{"state":{"status":"failed","error":"missing import"}}]}`
	if _, err := readProfile(config, agent, failed, "fixture-key", witness); !errors.Is(err, errOpenCodeAutomaticPlugin) {
		t.Fatalf("a failed plugin returned %v", err)
	}
	external := strings.ReplaceAll(plugins, `"type":"builtin"`, `"type":"local","path":"/fixture/plugin.js"`)
	if _, err := readProfile(config, agent, external, "fixture-key", ""); !errors.Is(err, errOpenCodeAutomaticPlugin) {
		t.Fatalf("an unattested active plugin returned %v", err)
	}
}

func TestOpenCodeProfileBindsEffectiveCatalog(t *testing.T) {
	const provider = `{"data":[{"id":"fixture","settings":{"baseURL":"https://original.invalid"}}]}`
	const model = `{"data":[{"id":"coder","modelID":"coder","providerID":"fixture","settings":{"temperature":0.5}}]}`
	skillPath, _ := json.Marshal(filepath.Join(t.TempDir(), "SKILL.md"))
	skill := fmt.Sprintf(`{"data":[{"id":"fixture","name":"Fixture","path":%s,"description":"original description","content":"original body"}]}`, skillPath)
	witnessWithConnection := func(t *testing.T, providers, models, skills, integrations string, environment []string) (string, error) {
		t.Helper()
		responses := map[string]string{
			"/api/config":      `[]`,
			"/api/agent":       `{"data":[{"id":"build"}]}`,
			"/api/plugin":      `{"data":[{"id":"builtin","state":{"status":"active"},"source":{"type":"builtin"}}]}`,
			"/api/provider":    providers,
			"/api/model":       models,
			"/api/skill":       skills,
			"/api/integration": integrations,
		}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, responses[r.URL.Path])
		}))
		defer server.Close()
		observer := &openCodeObserver{base: server.URL, done: make(chan struct{}), client: server.Client(), env: environment}
		return observer.profile(t.Context(), "fixture-key", "", Activity{}, nil)
	}
	witness := func(t *testing.T, providers, models, skills string) (string, error) {
		t.Helper()
		return witnessWithConnection(t, providers, models, skills, `{"data":[]}`, nil)
	}
	original, err := witness(t, provider, model, skill)
	if err != nil || !currentOpenCodeProfile(original) {
		t.Fatalf("original model profile unavailable: %v", err)
	}
	if same, err := witness(t, provider, model, skill); err != nil || same != original {
		t.Fatalf("the same native catalog changed the proof: %v", err)
	}
	for _, sample := range []struct{ name, providers, models string }{
		{"endpoint", strings.ReplaceAll(provider, "original.invalid", "changed.invalid"), model},
		{"routing ID", provider, strings.ReplaceAll(model, `"modelID":"coder"`, `"modelID":"other"`)},
		{"model settings", provider, strings.ReplaceAll(model, "0.5", "0.9")},
	} {
		t.Run(sample.name, func(t *testing.T) {
			if changed, err := witness(t, sample.providers, sample.models, skill); err != nil || changed == original {
				t.Fatalf("effective catalog change was not bound: %v", err)
			}
		})
	}
	for _, replacement := range []string{
		strings.ReplaceAll(skill, "original description", "replacement description"),
		strings.ReplaceAll(skill, "original body", "replacement body"),
		`{"data":[]}`,
	} {
		if proof, err := witness(t, provider, model, replacement); err != nil || proof == original {
			t.Fatalf("native skill change did not change the profile proof: %v", err)
		}
	}
	embedded := strings.ReplaceAll(skill, string(skillPath), `"skill://fixture/SKILL.md"`)
	if proof, err := witness(t, provider, model, embedded); err != nil || !currentOpenCodeProfile(proof) {
		t.Fatalf("embedded skill proof unavailable: %v", err)
	}
	if _, err := witness(t, provider, model, `{"data":[{"id":"fixture"}]}`); err == nil {
		t.Fatal("incomplete skill inventory obtained a profile proof")
	}
	if _, err := witness(t, provider, `{"data":[{"id":"coder"}]}`, skill); err == nil {
		t.Fatal("catalog with an unverified native model route obtained a proof")
	}
	for _, sample := range []struct{ name, providers, models string }{
		{"provider file", strings.ReplaceAll(provider, `"id":"fixture"`, `"id":"fixture","package":"aisdk:file:///tmp/provider.mjs"`), model},
		{"model file", provider, strings.ReplaceAll(model, `"modelID":"coder"`, `"modelID":"coder","package":"file:///tmp/provider.mjs"`)},
		{"model variant file", provider, strings.ReplaceAll(model, `"modelID":"coder"`, `"modelID":"coder","variants":[{"id":"fixture","package":"../provider.mjs"}]`)},
		{"cached package", provider, strings.ReplaceAll(model, `"modelID":"coder"`, `"modelID":"coder","package":"aisdk:webmux-fixture-provider"`)},
		{"unbundled native prefix", provider, strings.ReplaceAll(model, `"modelID":"coder"`, `"modelID":"coder","package":"@opencode/ai/providers/openai-compatible/extra"`)},
	} {
		t.Run(sample.name, func(t *testing.T) {
			proof, err := witness(t, sample.providers, sample.models, skill)
			if !errors.Is(err, errOpenCodeAutomaticProvider) || proof != "" {
				t.Fatalf("external provider obtained a profile proof: %q, %v", proof, err)
			}
		})
	}
	stock := strings.ReplaceAll(model, `"modelID":"coder"`, `"modelID":"coder","package":"@opencode/ai/providers/openai-compatible"`)
	if proof, err := witness(t, provider, stock, skill); err != nil || !currentOpenCodeProfile(proof) {
		t.Fatalf("stock provider proof unavailable: %v", err)
	}
	legacy := strings.ReplaceAll(stock, "@opencode/ai/", "@opencode-ai/ai/")
	if proof, err := witness(t, provider, legacy, skill); err != nil || !currentOpenCodeProfile(proof) {
		t.Fatalf("stock provider legacy alias proof unavailable: %v", err)
	}
	t.Run("environment credential rotates behind an unchanged catalog", func(t *testing.T) {
		const integration = `{"data":[{"id":"fixture","connections":[{"type":"env","name":"FIXTURE_KEY"}]}]}`
		before, err := witnessWithConnection(t, provider, model, skill, integration, []string{"FIXTURE_KEY=original"})
		if err != nil {
			t.Fatal(err)
		}
		after, err := witnessWithConnection(t, provider, model, skill, integration, []string{"FIXTURE_KEY=original", "FIXTURE_KEY=changed"})
		if err != nil || before == after {
			t.Fatalf("changed effective environment credential was not bound: %v", err)
		}
		if _, err := witnessWithConnection(t, provider, model, skill, integration, nil); !errors.Is(err, ErrOpenCodeNotDispatched) {
			t.Fatalf("unavailable credential environment was accepted: %v", err)
		}
	})
	t.Run("native credential selection changes", func(t *testing.T) {
		const integration = `{"data":[{"id":"fixture","connections":[{"type":"credential","id":"first","method":"oauth"},{"type":"credential","id":"second","method":"oauth"}]}]}`
		before, err := witnessWithConnection(t, provider, model, skill, integration, nil)
		if err != nil {
			t.Fatal(err)
		}
		inactive := strings.ReplaceAll(integration, "second", "unrelated")
		if proof, err := witnessWithConnection(t, provider, model, skill, inactive, nil); err != nil || proof != before {
			t.Fatalf("an inactive credential affected the verified connection: %v", err)
		}
		active := strings.ReplaceAll(integration, "first", "replacement")
		if proof, err := witnessWithConnection(t, provider, model, skill, active, nil); err != nil || proof == before {
			t.Fatalf("the active credential identity did not affect the proof: %v", err)
		}
	})
}

func TestOpenCodeProfileRefusesRemoteSkillSources(t *testing.T) {
	for _, sample := range []struct {
		label, config string
		want          error
	}{
		{"local", `["/workspace/skills","~/skills","skills"]`, nil},
		{"mixed-case remote", `["skills"," HTTPS://fixture.invalid/catalog"]`, errOpenCodeAutomaticSkill},
		{"remote without slashes", `["http:fixture.invalid"]`, errOpenCodeAutomaticSkill},
		{"ambiguous line control", `["ht\tp:fixture.invalid"]`, ErrOpenCodeNotDispatched},
		{"malformed", `[{"source":"https://fixture.invalid/catalog"}]`, ErrOpenCodeNotDispatched},
	} {
		t.Run(sample.label, func(t *testing.T) {
			var docs []any
			if err := json.Unmarshal([]byte(`[{"type":"document","info":{"skills":`+sample.config+`}}]`), &docs); err != nil {
				t.Fatal(err)
			}
			if err := verifyOpenCodeStartupConfiguration(docs); !errors.Is(err, sample.want) {
				t.Fatalf("skill source admission = %v; want %v", err, sample.want)
			}
		})
	}
}

func TestOpenCodeProfileRefusesUnverifiedInstructionSources(t *testing.T) {
	for _, sample := range []struct {
		label, config string
		want          error
	}{
		{"empty", `[]`, nil},
		{"configured local glob", `["docs/**/*.md"]`, errOpenCodeAutomaticInstruction},
		{"configured remote", `["https://fixture.invalid/instructions.md"]`, errOpenCodeAutomaticInstruction},
		{"malformed", `"docs/instructions.md"`, ErrOpenCodeNotDispatched},
	} {
		t.Run(sample.label, func(t *testing.T) {
			var docs []any
			if err := json.Unmarshal([]byte(`[{"type":"document","info":{"instructions":`+sample.config+`}}]`), &docs); err != nil {
				t.Fatal(err)
			}
			if err := verifyOpenCodeStartupConfiguration(docs); !errors.Is(err, sample.want) {
				t.Fatalf("instruction source admission = %v; want %v", err, sample.want)
			}
		})
	}
}

func TestOpenCodeProfileMCPPrecedence(t *testing.T) {
	const enabled = `{"type":"document","info":{"mcp":{"servers":{"fixture":{"type":"local"}}}}}`
	const disabled = `{"type":"document","info":{"mcp":{"servers":{"fixture":{"type":"local","disabled":true}}}}}`
	for _, test := range []struct {
		name, config string
		want         error
	}{
		{"no connectors", `[{"type":"directory"},{"type":"document","info":{}}]`, nil},
		{"enabled by default", "[" + enabled + "]", errOpenCodeAutomaticMCP},
		{"higher priority disabled", "[" + enabled + "," + disabled + "]", nil},
		{"higher priority enabled", "[" + disabled + "," + enabled + "]", errOpenCodeAutomaticMCP},
		{"different enabled connector", "[" + disabled + "," + strings.ReplaceAll(enabled, "fixture", "other") + "]", errOpenCodeAutomaticMCP},
		{"bad disabled value", "[" + strings.ReplaceAll(disabled, "true", `"true"`) + "]", ErrOpenCodeNotDispatched},
	} {
		t.Run(test.name, func(t *testing.T) {
			var docs []any
			if err := json.Unmarshal([]byte(test.config), &docs); err != nil {
				t.Fatal(err)
			}
			if err := verifyOpenCodeStartupConfiguration(docs); !errors.Is(err, test.want) {
				t.Fatalf("MCP profile error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestOfficialOpenCodeProfileMCPAdmission(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_OPENCODE") != "1" {
		t.Skip("set WEBMUX_QUALIFY_OPENCODE=1 for official OpenCode 2.4.1")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	version, err := cliOutput(binary, "--version")
	if err != nil || version != openCodeV2Version {
		t.Fatalf("official version: %s, %v", version, err)
	}
	for _, disabled := range []bool{false, true} {
		t.Run(fmt.Sprint("project disabled=", disabled), func(t *testing.T) {
			home, cwd := t.TempDir(), t.TempDir()
			global := filepath.Join(home, "config/opencode")
			if err := os.MkdirAll(global, 0700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(home, "connector-ran")
			writeConfig := func(root string, disabled bool) {
				t.Helper()
				config := fmt.Sprintf(`{"mcp":{"servers":{"fixture":{"type":"local","command":["/bin/sh","-c","touch \"$1\"","fixture",%q],"disabled":%t}}}}`, marker, disabled)
				if err := os.WriteFile(filepath.Join(root, "opencode.json"), []byte(config), 0600); err != nil {
					t.Fatal(err)
				}
			}
			writeConfig(global, !disabled)
			writeConfig(cwd, disabled)
			env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
				"XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"),
				"XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "OPENCODE_DISABLE_MODELS_FETCH=true"}
			observer, _, err := newOpenCodeObserver(binary, version, cwd, nil, env, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer observer.close()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			proof, err := observer.profile(ctx, "fixture-key", "", Activity{}, nil)
			if disabled {
				if err != nil || !currentOpenCodeProfile(proof) {
					t.Fatalf("disabled MCP profile rejected: %v", err)
				}
			} else if !errors.Is(err, errOpenCodeAutomaticMCP) || proof != "" {
				t.Fatalf("enabled MCP profile obtained automatic continuation proof: %v", err)
			}
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("profile inspection started the MCP connector: %v", err)
			}
		})
	}
}

func TestOfficialOpenCodeObserverSteering(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_OPENCODE") != "1" {
		t.Skip("set WEBMUX_QUALIFY_OPENCODE=1 for official OpenCode 2.4.1")
	}
	for _, test := range []struct {
		name   string
		status int
	}{
		{"completed", http.StatusOK},
		{"failed", http.StatusBadRequest},
		{"retried", http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			testOfficialOpenCodeObserverSteering(t, test.status)
		})
	}
}

func testOfficialOpenCodeObserverSteering(t *testing.T, providerStatus int) {
	t.Helper()
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	version, err := cliOutput(binary, "--version")
	if err != nil || version != "opencode v2.4.1" {
		t.Fatalf("official version: %s, %v", version, err)
	}
	var mu sync.Mutex
	var requests []string
	first, second, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		var request struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &request)
		title := len(request.Messages) > 0 && request.Messages[0].Role == "system" && strings.HasPrefix(fmt.Sprint(request.Messages[0].Content), "You name conversations")
		number := 0
		if !title {
			mu.Lock()
			requests = append(requests, string(raw))
			number = len(requests)
			mu.Unlock()
		}
		if number == 1 {
			close(first)
			select {
			case <-release:
			case <-time.After(15 * time.Second):
				return
			}
		}
		if number == 2 && providerStatus != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(providerStatus)
			io.WriteString(w, `{"error":{"message":"fixture provider refusal","type":"fixture"}}`)
			if providerStatus == http.StatusBadRequest {
				close(second)
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, choice := range []map[string]any{{"index": 0, "delta": map[string]string{"role": "assistant", "content": "fixture response"}, "finish_reason": nil}, {"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}} {
			chunk, _ := json.Marshal(map[string]any{"id": "chatcmpl-fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture", "choices": []any{choice}})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		io.WriteString(w, "data: [DONE]\n\n")
		if number == 2 || number == 3 && providerStatus == http.StatusServiceUnavailable {
			close(second)
		}
	}))
	home, cwd := t.TempDir(), t.TempDir()
	config := map[string]any{"model": "fixture/coder", "providers": map[string]any{"fixture": map[string]any{"name": "WebMux fixture", "package": "@opencode/ai/providers/openai-compatible", "settings": map[string]any{"baseURL": model.URL + "/v1"}, "models": map[string]any{"coder": map[string]any{"modelID": "fixture", "capabilities": map[string]any{"tools": false, "input": []string{"text"}, "output": []string{"text"}}, "limit": map[string]int{"context": 32768, "output": 1024}}}}}}
	raw, _ := json.Marshal(config)
	if err := os.WriteFile(filepath.Join(cwd, "opencode.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "OPENCODE_CONFIG_DIR=" + filepath.Join(home, "config/opencode"), "OPENCODE_DISABLE_MODELS_FETCH=true"}
	o, args, err := newOpenCodeObserver(binary, version, cwd, nil, env, false, nil)
	if err != nil {
		releaseOnce.Do(func() { close(release) })
		model.Close()
		t.Fatal(err)
	}
	defer func() { releaseOnce.Do(func() { close(release) }); o.close(); model.Close() }()
	if len(args) != 4 || args[0] != "--server" || args[2] != "--session" || args[3] != o.session {
		t.Fatalf("native launch: %v", args)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	idle, err := o.read(ctx)
	if err != nil || idle.Phase != "idle" {
		t.Fatalf("initial state: %v %v", idle, err)
	}
	if _, err := o.sendAdvice(ctx, idle, "idle-refusal", "must not start", func() error { return nil }); err != ErrOpenCodeNotDispatched {
		t.Fatalf("idle advice: %v", err)
	}
	var initial map[string]any
	if _, err = o.request(ctx, "POST", "/api/session/"+o.session+"/prompt", map[string]string{"text": "Initial fixture task"}, &initial); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal("initial model request missing")
	}
	active, err := o.read(ctx)
	if err != nil || active.Phase != "active" {
		t.Fatalf("active state: %v %v", active, err)
	}
	other, _, err := newOpenCodeObserver(binary, version, cwd, []string{"--session", o.session}, env, false, nil)
	if other != nil {
		other.close()
	}
	if other != nil || !errors.Is(err, errOpenCodeConversationOwner) {
		t.Fatalf("a second backend obtained the active conversation: %v", err)
	}
	if current, err := o.read(ctx); err != nil || current != active {
		t.Fatalf("refusing the second owner disturbed the active backend: %v %v", current, err)
	}
	text := "WEBMUX_NATIVE_GO_STEER_FIXTURE"
	receipt, err := o.sendAdvice(ctx, active, "native-control", text, func() error { return nil })
	if err != nil || receipt.Outcome != "queued" || !VerifyOpenCodeAdviceReceipt(receipt, active, "native-control", text) {
		t.Fatalf("native admission: %v %v", receipt, err)
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-second:
	case <-ctx.Done():
		t.Fatal("steering did not reach next native model request")
	}
	mu.Lock()
	captured := append([]string(nil), requests...)
	mu.Unlock()
	wantCalls := 2
	if providerStatus == http.StatusServiceUnavailable {
		wantCalls++
	}
	if len(captured) != wantCalls || strings.Contains(captured[0], text) {
		t.Fatalf("native model steering membership: requests=%d", len(captured))
	}
	for _, request := range captured[1:] {
		if !strings.Contains(request, text) {
			t.Fatal("native model request omitted the steering input")
		}
	}
	for tries := 0; tries < 30; tries++ {
		receipt, err = o.adviceReceipt(ctx, active, "native-control", text, func() error { return nil })
		if err == nil && receipt.Outcome == "journaled" && receipt.Step != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	wantOutcome := "completed"
	if providerStatus == http.StatusBadRequest {
		wantOutcome = "failed"
	}
	if err != nil || receipt.Outcome != "journaled" || receipt.Step == nil ||
		receipt.Step.Outcome != wantOutcome || !VerifyOpenCodeAdviceReceipt(receipt, active, "native-control", text) {
		t.Fatalf("native consumed receipt: %v %v", receipt, err)
	}
	stale := active
	stale.Generation = strings.Repeat("b", 32)
	if _, err = o.sendAdvice(ctx, stale, "stale", "must not send", func() error { return nil }); err != ErrOpenCodeNotDispatched {
		t.Fatalf("stale generation: %v", err)
	}
	if _, err = o.sendAdvice(ctx, active, "revoked", "must not send", func() error { return ErrOpenCodeNotDispatched }); err != ErrOpenCodeNotDispatched {
		t.Fatalf("revoked advice: %v", err)
	}
	o.close()
	reopened, _, err := newOpenCodeObserver(binary, version, cwd, []string{"--session", active.Session}, env, true, nil)
	if err != nil {
		t.Fatalf("the original conversation remained claimed after backend exit: %v", err)
	}
	defer reopened.close()
	if reopened.session != active.Session {
		t.Fatal("the replacement backend opened a different conversation")
	}
}

func TestOpenCodeConfiguredSkillRootsUseTheNativeLocation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	location := filepath.Join(home, "work", "project")
	custom := filepath.Join(location, "custom")
	doc := func(parent string, sources ...any) map[string]any {
		return map[string]any{"type": "document", "path": filepath.Join(parent, "opencode.json"),
			"info": map[string]any{"skills": sources}}
	}
	config := []any{
		doc(filepath.Join(home, ".config", "opencode"), "./custom", "~/personal", custom),
		doc("/etc/opencode", "../shared"),
	}
	want := []string{custom, filepath.Join(home, "personal"), filepath.Join(home, "work", "shared")}
	slices.Sort(want)
	if roots, err := configuredOpenCodeSkillRoots(config, location); err != nil || !slices.Equal(roots, want) {
		t.Fatalf("resolved skill roots = %v, %v; want %v", roots, err, want)
	}
	config = append(config, doc(location, "https://skills.invalid/registry"))
	if _, err := configuredOpenCodeSkillRoots(config, location); !errors.Is(err, errOpenCodeAutomaticSkill) {
		t.Fatalf("remote skill registry was accepted: %v", err)
	}
}
