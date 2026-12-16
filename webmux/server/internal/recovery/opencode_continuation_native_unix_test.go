//go:build linux || darwin

package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOfficialOpenCodeTaskContinuationAfterRestart qualifies #1225 with stock
// OpenCode 2.4.1 and a private loopback model endpoint. A supervised task is
// left unfinished by stopping its backend while the first model request is
// pending. A first replacement backend stages the stable recovery item, then
// stops before WebMux reads the admission (a lost reply plus a controller and
// provider restart). A second replacement must reconcile that exact item
// without staging another one, continue the original task once, and leave the
// original user task ID and sequence under a new succeeded idle boundary. A
// duplicate restart, a resent native ID, and a completed-idle checkpoint must
// all stay out of automatic continuation without another model request.
func TestOfficialOpenCodeTaskContinuationAfterRestart(t *testing.T) {
	owner, _ := officialOpenCodeOwner(t)
	binary := owner.Args[2]
	for _, entry := range owner.Env {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	for _, key := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT", "OPENCODE_DB",
		"OPENCODE_DISABLE_PROJECT_CONFIG", "OPENCODE_CONFIG_PROJECT_DISABLE"} {
		if _, ok := os.LookupEnv(key); ok {
			t.Skipf("the continuation fixture requires an unset %s", key)
		}
	}
	const key = "fixture-recovery-key"
	const task = "WEBMUX_ORIGINAL_TASK_1225: write the fixture report"
	t.Setenv("WEBMUX_RECOVERY_KEY", key)
	t.Setenv("WEBMUX_RECOVERY_INSTANCE", "")
	t.Setenv("WEBMUX_RECOVERY_NATIVE_PARENT", "")
	endpoint := newOpenCodeFixtureEndpoint(t, true)
	cwd := owner.Dir
	config, err := json.Marshal(map[string]any{"model": "fixture/coder", "providers": map[string]any{"fixture": map[string]any{
		"name": "WebMux fixture", "package": "@opencode/ai/providers/openai-compatible",
		"settings": map[string]any{"baseURL": endpoint.server.URL + "/v1"},
		"models": map[string]any{"coder": map[string]any{"modelID": "fixture", "name": "WebMux fixture coder",
			"capabilities": map[string]any{"tools": false, "input": []string{"text"}, "output": []string{"text"}},
			"limit":        map[string]int{"context": 32768, "output": 1024}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "opencode.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "OPENCODE_DISABLE_MODELS_FETCH=true")
	configuration := captureNativeInvocationConfiguration("opencode", []string{"opencode"})
	bindNativeExecutable(configuration, binary)

	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	source, _, err := newOpenCodeObserver(binary, openCodeV2Version, cwd, nil, env, false, nil)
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
	configuration.OpenCodeProfile, err = source.profile(ctx, key, "", activity, &openCodeStartupPaths{})
	if err != nil || !currentOpenCodeProfile(configuration.OpenCodeProfile) {
		t.Fatalf("the supervised native profile was not recorded: %v", err)
	}
	configuration.OpenCodePluginProof = bindOpenCodeStoreProof(key, startupProof, catalog, currentOpenCodeStoreIdentity(store))
	if configuration.OpenCodePluginProof == "" {
		t.Fatal("the startup proof was not bound to the native store")
	}
	var prompted map[string]any
	if _, err := source.request(ctx, http.MethodPost, "/api/session/"+session+"/prompt", map[string]string{"text": task}, &prompted); err != nil {
		t.Fatal(err)
	}
	select {
	case <-endpoint.arrived:
	case <-ctx.Done():
		t.Fatal("the supervised task did not reach the endpoint")
	}
	source.close()

	checkpoint := observeOpenCodeTask(ctx, activity, nil)
	if checkpoint.Status != "in-progress" || checkpoint.NativeOpenCode == nil || checkpoint.NativeOpenCode.UnresolvedTool {
		t.Fatalf("the stopped task is not an unfinished checkpoint: %+v", checkpoint)
	}
	entry := openCodeMessageID("webmux-recovery/v1:" + session + ":" + checkpoint.TaskID)
	path := "/api/session/" + url.PathEscape(session)
	stage := map[string]any{"id": entry, "text": openCodeRecoveryInstruction, "description": "WebMux task recovery",
		"delivery": "queue", "resume": false}

	replacement := func(t *testing.T) *openCodeObserver {
		t.Helper()
		observer, _, err := newOpenCodeObserver(binary, openCodeV2Version, cwd, []string{"--session", session}, env, true, nil)
		if err != nil || observer == nil {
			t.Fatalf("start replacement OpenCode: %v", err)
		}
		return observer
	}
	// quiet requires the endpoint to receive no further task request.
	quiet := func(t *testing.T, want int, what string) {
		t.Helper()
		time.Sleep(2 * time.Second)
		if got := len(endpoint.captured()); got != want {
			t.Fatalf("%s made %d model requests, want %d", what, got, want)
		}
	}
	// continueWith runs the production admission and continuation path in a
	// replacement backend and, when confirmed, waits for the native terminal
	// boundary before the backend stops.
	continueWith := func(t *testing.T, checkpoint *TaskCheckpoint) (*openCodeContinuation, error) {
		t.Helper()
		snapshots := make(map[string]openCodeSnapshotFiles)
		if err := openCodeAutomaticStartup(ctx, activity, snapshots); err != nil {
			t.Fatalf("startup admission: %v", err)
		}
		verified, err := verifyOpenCodeStartupProof(cwd, key, configuration, nil, catalog)
		if err != nil {
			t.Fatalf("startup proof: %v", err)
		}
		observer := replacement(t)
		defer observer.close()
		continuation := &openCodeContinuation{activity: activity, checkpoint: checkpoint, outcome: "refused",
			snapshots: snapshots, catalog: catalog, store: verified}
		attempt, stop := context.WithTimeout(ctx, 15*time.Second)
		defer stop()
		if err = observer.continueInterruptedTask(attempt, continuation); err != nil {
			return continuation, err
		}
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
			if observeOpenCodeTask(ctx, activity, nil).Status == "complete" {
				return continuation, nil
			}
		}
		t.Fatal("the continued task did not reach a succeeded idle boundary")
		return nil, nil
	}

	// The prior controller staged the stable item, then lost the reply and
	// stopped together with its provider.
	lost := replacement(t)
	var queued openCodeInboxItem
	if _, err := lost.request(ctx, http.MethodPost, path+"/synthetic", stage, &queued); err != nil || !lost.matchesRecoveryItem(queued, entry) {
		lost.close()
		t.Fatalf("stage the stable recovery item: %v %+v", err, queued)
	}
	lost.close()
	quiet(t, 1, "staging without resume")
	if fresh := observeOpenCodeTask(ctx, activity, checkpoint); fresh.Status != "in-progress" || fresh.TaskID != checkpoint.TaskID {
		t.Fatalf("staging changed the unfinished task: %+v", fresh)
	}

	continuation, err := continueWith(t, checkpoint)
	if err != nil || continuation.outcome != "confirmed" {
		t.Fatalf("the reconciled continuation was not confirmed: %v", err)
	}
	got := endpoint.captured()
	if len(got) != 2 || !strings.Contains(got[1], "WEBMUX_ORIGINAL_TASK_1225") || !strings.Contains(got[1], "Continue the interrupted task") {
		t.Fatalf("the continuation made %d requests or omitted the original task or recovery input", len(got))
	}
	if strings.Count(got[1], "Continue the interrupted task") != 1 {
		t.Fatal("the recovery item was staged twice")
	}

	completed := observeOpenCodeTask(ctx, activity, checkpoint)
	if completed.Status != "complete" || completed.TaskID != checkpoint.TaskID || completed.Sequence != checkpoint.Sequence {
		t.Fatalf("the continued task lost its original identity: %+v", completed)
	}
	db, err := sql.Open("sqlite", "file:"+store+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var userTasks, recoveryItems int
	var outcome string
	if err := db.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM session_message WHERE session_id = ?1 AND type = 'user'),
			(SELECT COUNT(*) FROM session_message WHERE session_id = ?1 AND id = ?2),
			(SELECT COALESCE(idle_outcome, '') FROM session_v2 WHERE id = ?1)`, session, entry).
		Scan(&userTasks, &recoveryItems, &outcome); err != nil {
		t.Fatal(err)
	}
	if userTasks != 1 || recoveryItems != 1 || outcome != "succeeded" {
		t.Fatalf("durable store: user tasks=%d recovery items=%d outcome=%q", userTasks, recoveryItems, outcome)
	}

	t.Run("duplicate restart stays manual", func(t *testing.T) {
		continuation, err := continueWith(t, checkpoint)
		if err == nil || continuation.outcome == "confirmed" {
			t.Fatalf("a duplicate restart continued the task again: %v", err)
		}
		quiet(t, 2, "a duplicate restart")
	})
	t.Run("completed idle checkpoint is refused", func(t *testing.T) {
		continuation, err := continueWith(t, completed)
		if err == nil || continuation.outcome == "confirmed" {
			t.Fatalf("a completed task was continued: %v", err)
		}
		quiet(t, 2, "a completed-idle refusal")
	})
	t.Run("resent native ID makes no model request", func(t *testing.T) {
		observer := replacement(t)
		defer observer.close()
		resent := map[string]any{"id": entry, "text": openCodeRecoveryInstruction, "description": "WebMux task recovery",
			"delivery": "steer", "resume": true}
		_, _ = observer.request(ctx, http.MethodPost, path+"/synthetic", resent, nil)
		quiet(t, 2, "resending the native ID")
		if fresh := observeOpenCodeTask(ctx, activity, completed); fresh.TaskID != checkpoint.TaskID || fresh.Sequence != checkpoint.Sequence {
			t.Fatalf("resending the native ID changed the task: %+v", fresh)
		}
	})
}
