//go:build linux || darwin

package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// openCodeFixtureEndpoint is a private loopback OpenAI-compatible model
// endpoint. It records every task request (title generation is answered but
// not recorded) and can hold the first one open so the task stays unfinished.
type openCodeFixtureEndpoint struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []string
	hold     bool
	arrived  chan struct{}
}

func newOpenCodeFixtureEndpoint(t *testing.T, hold bool) *openCodeFixtureEndpoint {
	t.Helper()
	e := &openCodeFixtureEndpoint{hold: hold, arrived: make(chan struct{}, 16)}
	e.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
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
		title := len(request.Messages) > 0 && request.Messages[0].Role == "system" &&
			strings.HasPrefix(fmt.Sprint(request.Messages[0].Content), "You name conversations")
		number := 0
		if !title {
			e.mu.Lock()
			e.requests = append(e.requests, string(raw))
			number = len(e.requests)
			e.mu.Unlock()
			e.arrived <- struct{}{}
		}
		if e.hold && number == 1 {
			// Keep the original task unfinished until its backend is stopped.
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, choice := range []map[string]any{
			{"index": 0, "delta": map[string]string{"role": "assistant", "content": "fixture response"}, "finish_reason": nil},
			{"index": 0, "delta": map[string]string{}, "finish_reason": "stop"},
		} {
			chunk, _ := json.Marshal(map[string]any{"id": "chatcmpl-fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture", "choices": []any{choice}})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(e.server.Close)
	return e
}

func (e *openCodeFixtureEndpoint) captured() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.requests...)
}

// TestOfficialOpenCodeContinuationBindsEffectiveProfile qualifies #1231 with
// stock OpenCode 2.4.1 and two private loopback model endpoints. A supervised
// task is left unfinished against the original endpoint. A replacement backend
// then opens the same conversation, task, executable, paths and store. Only
// the effective native profile differs: the endpoint behind the unchanged
// provider and model label (through the configuration file or through an
// environment substitution), or the agent permission policy. Each change must
// be refused before any continuation is staged, and the replacement endpoint
// must receive no request. The unchanged profile, including its dynamic
// substitution, must continue the original task at the original endpoint.
func TestOfficialOpenCodeContinuationBindsEffectiveProfile(t *testing.T) {
	owner, _ := officialOpenCodeOwner(t)
	binary := owner.Args[2]
	for _, entry := range owner.Env {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	for _, key := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT", "OPENCODE_DB",
		"OPENCODE_PERMISSION", "OPENCODE_DISABLE_PROJECT_CONFIG", "OPENCODE_CONFIG_PROJECT_DISABLE"} {
		if _, ok := os.LookupEnv(key); ok {
			t.Skipf("the profile fixture requires an unset %s", key)
		}
	}
	const key = "fixture-recovery-key"
	const endpointVariable = "WEBMUX_FIXTURE_MODEL_ENDPOINT"
	const task = "WEBMUX_ORIGINAL_TASK_1231: write the fixture report"
	t.Setenv("WEBMUX_RECOVERY_KEY", key)
	t.Setenv("WEBMUX_RECOVERY_INSTANCE", "")
	t.Setenv("WEBMUX_RECOVERY_NATIVE_PARENT", "")
	original := newOpenCodeFixtureEndpoint(t, true)
	replacement := newOpenCodeFixtureEndpoint(t, false)
	cwd := owner.Dir

	writeConfig := func(t *testing.T, baseURL string, permission map[string]any) {
		t.Helper()
		config := map[string]any{"model": "fixture/coder", "providers": map[string]any{"fixture": map[string]any{
			"name": "WebMux fixture", "package": "@opencode/ai/providers/openai-compatible",
			"settings": map[string]any{"baseURL": baseURL},
			"models": map[string]any{"coder": map[string]any{"modelID": "fixture", "name": "WebMux fixture coder",
				"capabilities": map[string]any{"tools": false, "input": []string{"text"}, "output": []string{"text"}},
				"limit":        map[string]int{"context": 32768, "output": 1024}}}}}}
		if permission != nil {
			config["permission"] = permission
		}
		raw, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cwd, "opencode.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	environment := func(endpoint string) []string {
		return append(os.Environ(), endpointVariable+"="+endpoint+"/v1", "OPENCODE_DISABLE_MODELS_FETCH=true")
	}
	// The recorded profile resolves the endpoint through a native
	// environment substitution, a supported dynamic value.
	dynamic := "{env:" + endpointVariable + "}"
	writeConfig(t, dynamic, nil)

	configuration := captureNativeInvocationConfiguration("opencode", []string{"opencode"})
	bindNativeExecutable(configuration, binary)

	// Supervised run: record the profile and startup proofs, then let the
	// first model request reach the original endpoint and stop the backend
	// while that request is still open.
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	source, _, err := newOpenCodeObserver(binary, openCodeV2Version, cwd, nil, environment(original.server.URL), false, nil)
	if err != nil || source == nil {
		t.Fatalf("start official OpenCode: %v", err)
	}
	session := source.session
	store := openCodeV2Store(configuration)
	if store == "" {
		source.close()
		t.Fatal("the fixture did not select the default native store")
	}
	activity := Activity{CLI: "opencode", CLIVersion: openCodeV2Version, NativeEvidence: "native-api",
		NativeSessionID: session, NativeStateFile: store, Cwd: cwd, Configuration: configuration, Argv: []string{"opencode"}}
	startupProof, err := openCodePluginProof(cwd, key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := readOpenCodeStartupCatalog(ctx, activity)
	if err != nil {
		t.Fatal(err)
	}
	var startup openCodeStartupPaths
	configuration.OpenCodeProfile, err = source.profile(ctx, key, "", activity, &startup)
	if err != nil || !currentOpenCodeProfile(configuration.OpenCodeProfile) {
		t.Fatalf("the supervised native profile was not recorded: %v", err)
	}
	if len(startup.plugins) != 0 || len(startup.skills) != 0 {
		t.Fatalf("unexpected startup inputs: %+v", startup)
	}
	recordedStore := currentOpenCodeStoreIdentity(store)
	configuration.OpenCodePluginProof = bindOpenCodeStoreProof(key, startupProof, catalog, recordedStore)
	if configuration.OpenCodePluginProof == "" {
		t.Fatal("the startup proof was not bound to the native store")
	}
	var prompted map[string]any
	if _, err := source.request(ctx, http.MethodPost, "/api/session/"+session+"/prompt", map[string]string{"text": task}, &prompted); err != nil {
		t.Fatal(err)
	}
	select {
	case <-original.arrived:
	case <-ctx.Done():
		t.Fatal("the supervised task did not reach the original endpoint")
	}
	if got := original.captured(); len(got) != 1 || !strings.Contains(got[0], "WEBMUX_ORIGINAL_TASK_1231") {
		t.Fatalf("original endpoint requests: %d", len(got))
	}
	source.close()

	checkpoint := observeOpenCodeTask(ctx, activity, nil)
	if checkpoint.Status != "in-progress" || checkpoint.NativeOpenCode == nil {
		t.Fatalf("the stopped task is not an unfinished checkpoint: %+v", checkpoint)
	}
	raw, err := json.Marshal(configuration)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"WEBMUX_ORIGINAL_TASK_1231", original.server.URL, replacement.server.URL} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("the retained comparison evidence contains raw configuration or task content")
		}
	}

	// replacementBackend opens the same conversation as a recovery backend.
	replacementBackend := func(t *testing.T, env []string) *openCodeObserver {
		t.Helper()
		observer, _, err := newOpenCodeObserver(binary, openCodeV2Version, cwd, []string{"--session", session}, env, true, nil)
		if err != nil || observer == nil {
			t.Fatalf("start replacement OpenCode: %v", err)
		}
		return observer
	}
	// continueWith runs the production admission and continuation path in a
	// replacement backend for the same conversation.
	continueWith := func(t *testing.T, env []string) (*openCodeContinuation, error) {
		t.Helper()
		snapshots := make(map[string]openCodeSnapshotFiles)
		if err := openCodeAutomaticStartup(ctx, activity, snapshots); err != nil {
			t.Fatalf("startup admission: %v", err)
		}
		verified, err := verifyOpenCodeStartupProof(cwd, key, configuration, nil, catalog)
		if err != nil {
			return nil, err
		}
		observer := replacementBackend(t, env)
		defer observer.close()
		continuation := &openCodeContinuation{activity: activity, checkpoint: checkpoint, outcome: "refused",
			snapshots: snapshots, catalog: catalog, store: verified}
		attempt, stop := context.WithTimeout(ctx, 8*time.Second)
		defer stop()
		err = observer.continueInterruptedTask(attempt, continuation)
		if err == nil {
			// Let the native wake dispatch before the backend stops.
			select {
			case <-original.arrived:
			case <-replacement.arrived:
			case <-time.After(15 * time.Second):
			}
		}
		return continuation, err
	}
	// refused requires the change to be refused before any continuation is
	// staged. A project file change is already refused by the startup proof,
	// before a replacement backend starts. The native effective profile must
	// still differ, so it does not depend on that earlier check.
	refused := func(t *testing.T, env []string, startupRefusal bool) {
		t.Helper()
		before := len(original.captured())
		continuation, err := continueWith(t, env)
		switch {
		case startupRefusal:
			if !errors.Is(err, errOpenCodeStartupChanged) || continuation != nil {
				t.Fatalf("a changed project configuration passed the startup proof: %v", err)
			}
			observer := replacementBackend(t, env)
			current, err := observer.profile(ctx, key, configuration.OpenCodeProfile, activity, nil)
			observer.close()
			if err == nil && current == configuration.OpenCodeProfile {
				t.Fatal("the changed effective native profile matched the recorded profile")
			}
		case err == nil || continuation == nil || continuation.outcome == "confirmed":
			t.Fatalf("a changed profile inherited automatic continuation: %v", err)
		case !strings.Contains(err.Error(), "configuration or agent permissions could not be verified"):
			t.Fatalf("unexpected refusal: %v", err)
		}
		// Allow a stray dispatch to arrive before asserting none happened.
		time.Sleep(time.Second)
		if got := replacement.captured(); len(got) != 0 {
			t.Fatalf("the replacement endpoint received %d requests", len(got))
		}
		if got := original.captured(); len(got) != before {
			t.Fatal("a refused continuation reached the original endpoint")
		}
		if fresh := observeOpenCodeTask(ctx, activity, checkpoint); fresh.Status != "in-progress" || fresh.TaskID != checkpoint.TaskID {
			t.Fatalf("the refusal changed the original task: %+v", fresh)
		}
	}

	t.Run("changed endpoint in the configuration file", func(t *testing.T) {
		writeConfig(t, replacement.server.URL+"/v1", nil)
		t.Cleanup(func() { writeConfig(t, dynamic, nil) })
		refused(t, environment(original.server.URL), true)
	})
	t.Run("changed endpoint through the environment substitution", func(t *testing.T) {
		refused(t, environment(replacement.server.URL), false)
	})
	t.Run("changed permission policy in the configuration file", func(t *testing.T) {
		writeConfig(t, dynamic, map[string]any{"bash": "deny"})
		t.Cleanup(func() { writeConfig(t, dynamic, nil) })
		refused(t, environment(original.server.URL), true)
	})
	t.Run("changed permission policy through inline configuration", func(t *testing.T) {
		// 2.4.1 merges OPENCODE_CONFIG_CONTENT into the effective
		// configuration. It does not read OPENCODE_PERMISSION.
		refused(t, append(environment(original.server.URL), `OPENCODE_CONFIG_CONTENT={"permission":{"bash":"deny"}}`), false)
	})
	t.Run("missing legacy proof stays manual", func(t *testing.T) {
		legacy := activity
		legacy.Configuration = configuration.Clone()
		legacy.Configuration.OpenCodeProfile = ""
		if !legacy.NativeRecoverable() {
			t.Fatal("a missing profile proof removed manual review")
		}
		waiting := &Event{Mode: "waiting", ExecutionBoot: currentExecutionBoot()}
		legacy.ExecutionBoot = waiting.ExecutionBoot
		if checkpoint.AllowsAutomaticNativeOnHost(&legacy, waiting) {
			t.Fatal("a missing profile proof was admitted for automatic continuation")
		}
	})
	t.Run("unchanged profile continues the original task", func(t *testing.T) {
		before := len(original.captured())
		continuation, err := continueWith(t, environment(original.server.URL))
		if err != nil || continuation.outcome != "confirmed" {
			t.Fatalf("the unchanged profile was refused: %v", err)
		}
		got := original.captured()
		if len(got) <= before {
			t.Fatal("the original endpoint received no continuation request")
		}
		request := got[before]
		if !strings.Contains(request, "WEBMUX_ORIGINAL_TASK_1231") || !strings.Contains(request, "Continue the interrupted task") {
			t.Fatal("the continuation request omitted the original task or recovery instruction")
		}
		if len(replacement.captured()) != 0 {
			t.Fatal("the replacement endpoint received a request")
		}
	})
}
