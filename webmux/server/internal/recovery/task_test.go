package recovery

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const taskNativeID = "cadc08a9-0d73-4b44-af10-084a60b44f5b"

func taskJournalFixture(t *testing.T, records ...string) (Activity, string) {
	t.Helper()
	project, home := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	directory := filepath.Join(home, "sessions")
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	header, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"id": taskNativeID, "cwd": project}})
	file := filepath.Join(directory, "rollout-owned.jsonl")
	data := string(header) + "\n" + strings.Join(records, "")
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	// This is an identity-only fixture, never an executable native provider.
	entrypoint := filepath.Join(t.TempDir(), "native-entrypoint")
	if err := os.WriteFile(entrypoint, []byte("owned identity fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	configuration := captureNativeConfiguration("codex")
	bindNativeExecutable(configuration, entrypoint)
	if configuration.Version != 2 || configuration.ManualReason != "" {
		t.Fatal("could not bind the owned fixture identity")
	}
	return Activity{CLI: "codex", Configuration: configuration, NativeSessionID: taskNativeID, NativeStateFile: file, NativeEvidence: "process-state", Cwd: project, ShellInstance: "task-shell"}, data
}

func taskBoundary(kind, id string) string {
	data, _ := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]string{"type": kind, "turn_id": id}})
	return string(data) + "\n"
}

func TestNativeTaskRequiresRecordedToolResultForAutomaticRecovery(t *testing.T) {
	start := taskBoundary("task_started", "turn-a")
	item := func(kind, id string) string {
		payload := map[string]string{"type": kind, "call_id": id}
		if strings.HasSuffix(kind, "_output") {
			payload["output"] = "private tool result"
		}
		raw, _ := json.Marshal(map[string]any{"type": "response_item", "payload": payload})
		return string(raw) + "\n"
	}
	call := item("function_call", "call-a")
	result := item("function_call_output", "call-a")
	for _, tc := range []struct {
		name, records, status string
	}{
		{"pending effect", call, "blocked"},
		{"paired result", call + result, "in-progress"},
		{"unrelated result", call + item("function_call_output", "call-b"), "blocked"},
		{"missing output payload", call + `{"type":"response_item","payload":{"type":"function_call_output","call_id":"call-a"}}` + "\n", "blocked"},
		{"parallel tool still pending", call + item("function_call", "call-b") + result, "blocked"},
		{"start alias does not clear pending result", call + taskBoundary("turn_started", "turn-a"), "blocked"},
		{"later turn has its own evidence", call + taskBoundary("turn_aborted", "turn-a") + taskBoundary("task_started", "turn-b"), "in-progress"},
		{"completed turn stays idle", call + taskBoundary("task_complete", "turn-a"), "complete"},
		{"missing call identity", item("function_call", ""), "blocked"},
		{"custom call needs custom result", item("custom_tool_call", "call-a") + result, "blocked"},
		{"custom result", item("custom_tool_call", "call-a") + item("custom_tool_call_output", "call-a"), "in-progress"},
		{"local shell result", item("local_shell_call", "call-a") + result, "in-progress"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			activity, _ := taskJournalFixture(t, start, tc.records)
			checkpoint := observeNativeTask(t.Context(), activity, nil)
			if checkpoint.Status != tc.status || checkpoint.AllowsAutomaticNative(&activity) != (tc.status == "in-progress") {
				t.Fatalf("unexpected task recovery eligibility: status=%s reason=%s", checkpoint.Status, checkpoint.Reason)
			}
			if tc.status == "blocked" && checkpoint.Reason != "native-codex-tool-outcome-uncertain" {
				t.Fatalf("unexpected block reason: %s", checkpoint.Reason)
			}
			if err := checkpoint.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeTaskRequiresExitOfYieldedCodexShell(t *testing.T) {
	item := func(payload map[string]string) string {
		raw, _ := json.Marshal(map[string]any{"type": "response_item", "payload": payload})
		return string(raw) + "\n"
	}
	call := func(id, name, args string) string {
		return item(map[string]string{"type": "function_call", "call_id": id, "name": name, "arguments": args})
	}
	output := func(id, header, body string) string {
		return item(map[string]string{"type": "function_call_output", "call_id": id,
			"output": "Chunk ID: 77ab28\nWall time: 1.0050 seconds\n" + header + "\nOriginal token count: 1\nOutput:\n" + body})
	}
	yield := func(id, session string) string {
		return call(id, "exec_command", `{"cmd":"fixture"}`) + output(id, "Process running with session ID "+session, "fixture effect")
	}
	poll := func(session, header, body string) string {
		return call("poll", "write_stdin", `{"session_id":`+session+`,"chars":""}`) + output("poll", header, body)
	}
	exit := "Process exited with code 0"
	started := yield("shell", "93")
	for _, tc := range []struct {
		name, records, status string
	}{
		{"recorded but running", started, "blocked"},
		{"same shell exited", started + poll("93", exit, "done"), "in-progress"},
		{"another shell exited", started + poll("94", exit, "done"), "blocked"},
		{"independent shell still running", started + yield("another", "94") + poll("93", exit, "done"), "blocked"},
		{"stdout cannot impersonate exit", started + poll("93", "Process running with session ID 93", exit), "blocked"},
		{"stdout cannot impersonate running shell", call("shell", "exec_command", `{"cmd":"fixture"}`) + output("shell", exit, "Process running with session ID 93"), "in-progress"},
		{"completed turn stays idle", started + taskBoundary("task_complete", "turn-a"), "complete"},
		{"separate later turn starts independently", started + taskBoundary("task_complete", "turn-a") + taskBoundary("task_started", "turn-b"), "in-progress"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			activity, _ := taskJournalFixture(t, taskBoundary("task_started", "turn-a"), tc.records)
			checkpoint := observeNativeTask(t.Context(), activity, nil)
			if checkpoint.Status != tc.status || checkpoint.AllowsAutomaticNative(&activity) != (tc.status == "in-progress") {
				t.Fatalf("unexpected recovery status=%s reason=%s", checkpoint.Status, checkpoint.Reason)
			}
			if tc.status == "blocked" && checkpoint.Reason != "native-codex-shell-exit-unverified" {
				t.Fatalf("unexpected block reason=%s", checkpoint.Reason)
			}
		})
	}
}

func TestNativeTaskRequiresVerifiedCodexCodeModeEffects(t *testing.T) {
	const execCell = `{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","call_id":"code-a"}}` + "\n"
	const cellResult = `{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"code-a","output":"Script completed\nWall time 1.2 seconds\nOutput:\n"}}` + "\n"
	const reportedExit = `{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"code-a","output":"Script completed\nOutput:\nProcess exited with code 0"}}` + "\n"
	complete := taskBoundary("task_complete", "turn-a")
	next := taskBoundary("task_started", "turn-b")
	goal := `{"type":"event_msg","payload":{"type":"thread_goal_updated","threadId":"` + taskNativeID + `","goal":{"threadId":"` + taskNativeID + `","createdAt":1,"status":"active"}}}` + "\n"
	goalComplete := strings.Replace(goal, `"active"`, `"complete"`, 1)
	for _, tc := range []struct {
		name, records, status, reason string
	}{
		{"cell completion leaves nested execution unverified", execCell + cellResult, "blocked", "native-codex-code-mode-effects-unverified"},
		{"cell output cannot establish shell exit", execCell + reportedExit, "blocked", "native-codex-code-mode-effects-unverified"},
		{"unpaired cell preserves missing result reason", execCell, "blocked", "native-codex-tool-outcome-uncertain"},
		{"completed turn stays idle", execCell + cellResult + complete, "complete", ""},
		{"separate later turn starts independently", execCell + cellResult + complete + next, "in-progress", ""},
		{"persistent goal retains uncertainty across turns", goal + execCell + cellResult + complete + next, "blocked", "native-codex-code-mode-effects-unverified"},
		{"completed goal stays idle", goal + execCell + cellResult + complete + goalComplete, "complete", "provider-goal-complete"},
		{"namespaced exec keeps ordinary tool handling", strings.Replace(execCell, `"name":"exec"`, `"name":"exec","namespace":"foreign"`, 1) + cellResult, "in-progress", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			activity, _ := taskJournalFixture(t, taskBoundary("task_started", "turn-a"), tc.records)
			checkpoint := observeNativeTask(t.Context(), activity, nil)
			if checkpoint.Status != tc.status || checkpoint.Reason != tc.reason || checkpoint.AllowsAutomaticNative(&activity) != (tc.status == "in-progress") {
				t.Fatalf("unexpected recovery status=%s reason=%s", checkpoint.Status, checkpoint.Reason)
			}
		})
	}
}

func TestNativeTaskJournalBoundaries(t *testing.T) {
	start, complete := taskBoundary("task_started", "turn-a"), taskBoundary("task_complete", "turn-a")
	noise := "{\"type\":\"event_msg\",\"payload\":{\"type\":\"exec_command_end\",\"output\":\"task_started task_complete secret-tool-output\"}}\n"
	cases := []struct {
		name, records, status, task string
	}{
		{"unfinished", start, "in-progress", "turn-a"},
		{"complete", start + complete, "complete", "turn-a"},
		{"tool output cannot revive completion", start + complete + noise, "complete", "turn-a"},
		{"later task supersedes completion", start + complete + taskBoundary("task_started", "turn-b"), "in-progress", "turn-b"},
		{"new wire aliases", taskBoundary("turn_started", "turn-c") + taskBoundary("turn_complete", "turn-c"), "complete", "turn-c"},
		{"explicit stop", start + taskBoundary("turn_aborted", "turn-a"), "paused", "turn-a"},
		{"provider error is not completion", start + "{\"type\":\"event_msg\",\"payload\":{\"type\":\"task_complete\",\"turn_id\":\"turn-a\",\"error\":{\"message\":\"private-error\"}}}\n", "blocked", "turn-a"},
		{"malformed committed tail", start + complete + "{invalid}\n", "unknown", "turn-a"},
		{"missing task identity", start + taskBoundary("task_complete", ""), "unknown", "turn-a"},
		{"rollback invalidates checkpoint", start + complete + "{\"type\":\"event_msg\",\"payload\":{\"type\":\"thread_rolled_back\"}}\n", "unknown", "turn-a"},
		{"ordinary output is not a task", noise, "unknown", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, source := taskJournalFixture(t, tc.records)
			checkpoint := observeNativeTask(context.Background(), a, nil)
			if checkpoint.Status != tc.status || checkpoint.TaskID != tc.task {
				t.Fatalf("unexpected boundary: %+v", checkpoint)
			}
			if err := checkpoint.Validate(); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256([]byte(source))
			if checkpoint.SourceDigest != hex.EncodeToString(sum[:]) || checkpoint.SourceBytes != int64(len(source)) {
				t.Fatal("checkpoint did not bind the complete source bytes")
			}
			data, _ := json.Marshal(checkpoint)
			if bytes.Contains(data, []byte("secret-tool-output")) || bytes.Contains(data, []byte("private-error")) {
				t.Fatal("task metadata retained provider content")
			}
		})
	}
}

func TestNativeTaskLargeCodexToolOutput(t *testing.T) {
	a, source := taskJournalFixture(t, taskBoundary("task_started", "previous"), taskBoundary("task_complete", "previous"))
	previous := sealTaskCheckpoint(observeNativeTask(t.Context(), a, nil), testHostKey)
	if previous.Status != "complete" || !authenticTaskCheckpoint(previous, testHostKey) {
		t.Fatal("fixture did not record authenticated completion")
	}

	// Stock Codex can place several MiB in one custom tool result. Include
	// apparent JSONL markers in the output to keep them out of the observer.
	output := strings.Repeat("private output", 600_000) + "\n" + taskBoundary("turn_aborted", "current")
	payload, err := json.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	start := taskBoundary("task_started", "current") +
		"{\"type\":\"response_item\",\"payload\":{\"type\":\"custom_tool_call\",\"call_id\":\"call-one\"}}\n"
	result := "{\"type\":\"response_item\",\"payload\":{\"type\":\"custom_tool_call_output\",\"call_id\":\"call-one\",\"output\":" +
		string(payload) + "}}\n"
	end := taskBoundary("task_complete", "current")
	for _, tc := range []struct {
		name, journal, status, reason string
	}{
		{"complete", source + start + result + end, "complete", ""},
		{"unfinished", source + start + result, "in-progress", ""},
		{"truncated", source + start + strings.TrimSuffix(result, "}}\n"), "unknown", "incomplete-or-unreadable-task-record"},
		{"malformed before later start", source + start + strings.TrimSuffix(result, "}}\n") + "oops\n" +
			taskBoundary("task_started", "later"), "unknown", "incomplete-or-unreadable-task-record"},
		{"rewritten prefix", strings.Replace(source, "previous", "replaced", 1) + start + result, "unknown", "native-journal-history-conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(a.NativeStateFile, []byte(tc.journal), 0600); err != nil {
				t.Fatal(err)
			}
			got := observeNativeTask(t.Context(), a, previous)
			if got.Status != tc.status || got.Reason != tc.reason ||
				got.AllowsAutomaticNative(&a) != (tc.status == "in-progress") {
				t.Fatalf("status=%s reason=%s", got.Status, got.Reason)
			}
			if tc.status == "unknown" {
				return
			}
			digest := sha256.Sum256([]byte(tc.journal))
			if got.TaskID != "current" || got.SourceBytes != int64(len(tc.journal)) ||
				got.SourceDigest != hex.EncodeToString(digest[:]) {
				t.Fatal("checkpoint did not bind the current turn and the exact source bytes")
			}
			if err := got.Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeTaskPartialTailIsUnknownUntilCommitted(t *testing.T) {
	a, source := taskJournalFixture(t, taskBoundary("task_started", "old"), taskBoundary("task_complete", "old"))
	completed := observeNativeTask(context.Background(), a, nil)
	partial := strings.TrimSuffix(taskBoundary("task_started", "new"), "\n")
	if err := os.WriteFile(a.NativeStateFile, []byte(source+partial), 0600); err != nil {
		t.Fatal(err)
	}
	unknown := observeNativeTask(context.Background(), a, completed)
	if unknown.Status != "unknown" {
		t.Fatal("uncommitted trailing record established a task", unknown)
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+partial+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	latest := observeNativeTask(context.Background(), a, unknown)
	if latest.Status != "in-progress" || latest.TaskID != "new" || latest.BoundaryOffset <= completed.BoundaryOffset {
		t.Fatal("later committed task did not supersede the completed checkpoint", latest)
	}
}

func TestNativeTaskOlderTurnEndCannotStopNewerTask(t *testing.T) {
	for _, end := range []string{"task_complete", "turn_complete", "turn_aborted"} {
		t.Run(end, func(t *testing.T) {
			first := taskBoundary("task_started", "old-turn")
			second := taskBoundary("task_started", "new-turn")
			a, source := taskJournalFixture(t, first, second)
			before := observeNativeTask(context.Background(), a, nil)
			if before.Status != "in-progress" || before.TaskID != "new-turn" {
				t.Fatal("new task was not observed", before)
			}
			if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary(end, "old-turn")), 0600); err != nil {
				t.Fatal(err)
			}
			after := observeNativeTask(context.Background(), a, before)
			if after.Status != "in-progress" || after.TaskID != "new-turn" || after.Sequence != before.Sequence || after.BoundaryOffset != before.BoundaryOffset {
				t.Fatalf("older turn end replaced a newer task boundary: %+v", after)
			}
			if after.SourceBytes <= before.SourceBytes || after.SourceDigest == before.SourceDigest {
				t.Fatal("ignored old boundary was excluded from authenticated source")
			}
			// The matching completion still ends the newer task.
			if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary(end, "old-turn")+taskBoundary("task_complete", "new-turn")), 0600); err != nil {
				t.Fatal(err)
			}
			complete := observeNativeTask(context.Background(), a, after)
			if complete.Status != "complete" || complete.TaskID != "new-turn" || complete.Sequence <= after.Sequence {
				t.Fatal("matching new completion was ignored", complete)
			}
		})
	}
}

func TestTaskObservationPreservesCapturedProfileAndAbsentOverride(t *testing.T) {
	a, source := taskJournalFixture(t, taskBoundary("task_started", "original-task"))
	originalHome := t.TempDir()
	directory := filepath.Join(originalHome, ".codex", "sessions")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	a.NativeStateFile = filepath.Join(directory, "original.jsonl")
	if err := os.WriteFile(a.NativeStateFile, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	a.Configuration = &NativeConfiguration{Version: 1, Roots: map[string]string{"HOME": originalHome, "USERPROFILE": originalHome, "CODEX_HOME": ""}}
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	got := observeNativeTask(context.Background(), a, nil)
	if got.Status != "in-progress" || got.TaskID != "original-task" {
		t.Fatal("task observation inherited the controller's new profile or override", got)
	}
}

func TestNativeTaskJournalIdentityAndResourceRefusals(t *testing.T) {
	t.Run("foreign conversation", func(t *testing.T) {
		a, _ := taskJournalFixture(t, taskBoundary("task_started", "a"))
		a.NativeSessionID = "12345678-1234-4123-a123-123456789abc"
		if got := observeNativeTask(context.Background(), a, nil); got.Status != "unknown" || got.Reason != "native-journal-binding-mismatch" {
			t.Fatal(got)
		}
	})
	t.Run("foreign project", func(t *testing.T) {
		a, _ := taskJournalFixture(t, taskBoundary("task_started", "a"))
		a.Cwd = t.TempDir()
		if got := observeNativeTask(context.Background(), a, nil); got.Status != "unknown" || got.Reason != "native-journal-binding-mismatch" {
			t.Fatal(got)
		}
	})
	t.Run("outside account", func(t *testing.T) {
		a, source := taskJournalFixture(t, taskBoundary("task_started", "a"))
		a.NativeStateFile = filepath.Join(t.TempDir(), "unrelated.jsonl")
		if err := os.WriteFile(a.NativeStateFile, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
		if got := observeNativeTask(context.Background(), a, nil); got.Status != "unknown" || got.Reason != "native-journal-outside-account" {
			t.Fatal(got)
		}
	})
	t.Run("unsupported provider", func(t *testing.T) {
		a, _ := taskJournalFixture(t)
		a.CLI = "cursor"
		if got := observeNativeTask(context.Background(), a, nil); got.Status != "unknown" || got.Reason != "provider-task-evidence-unavailable" {
			t.Fatal(got)
		}
	})
	t.Run("selector is not current identity", func(t *testing.T) {
		a, _ := taskJournalFixture(t, taskBoundary("task_started", "a"))
		a.NativeEvidence = "launch-selector"
		if got := observeNativeTask(context.Background(), a, nil); got.Status != "unknown" || got.Reason != "native-identity-unavailable" {
			t.Fatal(got)
		}
	})
	t.Run("oversized record cannot hide completion", func(t *testing.T) {
		a, _ := taskJournalFixture(t, taskBoundary("task_started", "a"), strings.Repeat("x", (1<<20)+1)+"\n", taskBoundary("task_complete", "a"))
		if got := observeNativeTask(context.Background(), a, nil); got.Status != "unknown" || got.SourceDigest != "" {
			t.Fatal(got)
		}
	})
}

func installTaskActivity(t *testing.T, a Activity) {
	t.Helper()
	if err := RecordHostEvent(Event{Kind: "cli", CLI: a.CLI, Configuration: a.Configuration.Clone(), SessionID: a.NativeSessionID, StateFile: a.NativeStateFile, NativeEvidence: a.NativeEvidence, Cwd: a.Cwd, Instance: a.ShellInstance}); err != nil {
		t.Fatal(err)
	}
}

func taskFromRPC(t *testing.T, request RPCRequest) *TaskCheckpoint {
	t.Helper()
	request.TaskEvidence = true
	response := HostRPC(context.Background(), request)
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	for _, event := range response.Events {
		if event.Kind == "task" {
			if !Verify(event, request.Key) {
				t.Fatal("task evidence was not authenticated")
			}
			return event.Task
		}
	}
	t.Fatal("authenticated snapshot omitted task evidence")
	return nil
}

func TestTaskEvidenceRequiresWireNegotiation(t *testing.T) {
	hostFixture(t)
	a, _ := taskJournalFixture(t, taskBoundary("task_started", "a"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	if got := taskFromRPC(t, request); got.Status != "in-progress" {
		t.Fatal(got)
	}
	legacy := HostRPC(context.Background(), request)
	if legacy.Error != "" || legacy.Protocol != 1 {
		t.Fatal(legacy)
	}
	for _, event := range legacy.Events {
		if event.Kind == "task" || !Verify(event, testHostKey) {
			t.Fatal("legacy peer received an unknown event or invalid signature")
		}
	}
}

func TestTaskCaptureUsesAuthenticatedRPCAndPausePolicy(t *testing.T) {
	hostFixture(t)
	a, _ := taskJournalFixture(t, taskBoundary("task_started", "a"), taskBoundary("task_complete", "a"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	if got := taskFromRPC(t, request); got.Status != "complete" {
		t.Fatal(got)
	}
	foreign := request
	foreign.Key = "wrong-key"
	if response := HostRPC(context.Background(), foreign); response.Error == "" || len(response.Events) != 0 {
		t.Fatal("foreign caller obtained or reconciled task evidence")
	}
	if err := os.Remove(a.NativeStateFile); err != nil {
		t.Fatal(err)
	}
	paused := false
	request.Operation, request.Recording = "policy", &paused
	if got := taskFromRPC(t, request); got.Status != "unknown" || got.Reason != "recording-paused" || got.SourceFile != "" {
		t.Fatal("paused policy inspected or exposed new journal state", got)
	}
	paused = true
	if got := taskFromRPC(t, request); got.Status != "unknown" || got.Reason != "native-journal-unavailable" {
		t.Fatal("missing journal retained a confident task", got)
	}
}

func TestCorruptTaskCacheCannotOverrideNativeJournal(t *testing.T) {
	hostFixture(t)
	a, _ := taskJournalFixture(t, taskBoundary("task_started", "actual-unfinished"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	checkpoint := taskFromRPC(t, request)
	if checkpoint.Status != "in-progress" || !authenticTaskCheckpoint(checkpoint, testHostKey) {
		t.Fatal(checkpoint)
	}
	_, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error {
		// Keep the exact file path/size/mtime but corrupt the cached semantic
		// state. A metadata-only cache hit must not bless this as completion.
		state.Task.Status = "complete"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	corrected := taskFromRPC(t, request)
	if corrected.Status != "in-progress" || corrected.TaskID != "actual-unfinished" || !authenticTaskCheckpoint(corrected, testHostKey) {
		t.Fatal("corrupt cache suppressed the real unfinished task", corrected)
	}
	foreign := corrected.Clone()
	foreign.Signature = sealTaskCheckpoint(foreign, "another-session-key").Signature
	if authenticTaskCheckpoint(foreign, testHostKey) {
		t.Fatal("another session authenticated this task checkpoint")
	}
}

func TestMissingThenOlderJournalCannotResurrectDurableCompletion(t *testing.T) {
	hostFixture(t)
	start := taskBoundary("task_started", "finished")
	a, source := taskJournalFixture(t, start, taskBoundary("task_complete", "finished"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	completed := taskFromRPC(t, request)
	if completed.Status != "complete" {
		t.Fatal(completed)
	}
	if err := os.Remove(a.NativeStateFile); err != nil {
		t.Fatal(err)
	}
	if got := taskFromRPC(t, request); got.Status != "unknown" {
		t.Fatal("missing journal was not explicit", got)
	}
	if saved := hostSnapshot(t).TaskCheckpoint; saved == nil || saved.Status != "complete" || !authenticTaskCheckpoint(saved, testHostKey) {
		t.Fatal("observation failure discarded the durable completion", saved)
	}
	header := source[:strings.IndexByte(source, '\n')+1]
	if err := os.WriteFile(a.NativeStateFile, []byte(header+start), 0600); err != nil {
		t.Fatal(err)
	}
	if got := taskFromRPC(t, request); got.Status != "complete" || got.Reason != "native-journal-behind-checkpoint" {
		t.Fatal("an older log revived completed work", got)
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_started", "later-task")), 0600); err != nil {
		t.Fatal(err)
	}
	if got := taskFromRPC(t, request); got.Status != "in-progress" || got.TaskID != "later-task" {
		t.Fatal("verified later source did not supersede the durable completion", got)
	}
}

func TestRewrittenJournalCannotBorrowCheckpointOrder(t *testing.T) {
	hostFixture(t)
	a, source := taskJournalFixture(t, taskBoundary("task_started", "old"), taskBoundary("task_complete", "old"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	_ = taskFromRPC(t, request)
	rewritten := strings.ReplaceAll(source, "\"old\"", "\"bad\"") + taskBoundary("task_started", "newer-looking")
	if err := os.WriteFile(a.NativeStateFile, []byte(rewritten), 0600); err != nil {
		t.Fatal(err)
	}
	if got := taskFromRPC(t, request); got.Status != "unknown" || got.Reason != "native-journal-history-conflict" {
		t.Fatal("rewritten history borrowed the old checkpoint's ordering", got)
	}
}

func TestOlderTaskObserverCannotOverwriteNewerCompletion(t *testing.T) {
	hostFixture(t)
	a, source := taskJournalFixture(t, taskBoundary("task_started", "one"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	old := taskFromRPC(t, request)
	observed := hostSnapshot(t)
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "one")), 0600); err != nil {
		t.Fatal(err)
	}
	completed := taskFromRPC(t, request)
	if completed.Status != "complete" {
		t.Fatal(completed)
	}
	current, err := commitHostTaskObservation(testHostSession, testHostKey, observed, old, nil)
	if err != nil || current.Task.Status != "complete" || current.TaskCheckpoint.Status != "complete" {
		t.Fatal("a stale concurrent observation revived completed work", current.Task, err)
	}
}

func TestTaskCheckpointCrashChild(t *testing.T) {
	if os.Getenv("WEBMUX_TEST_TASK_CHECKPOINT_CHILD") != "1" {
		t.Skip("explicit owned crash-checkpoint child")
	}
	taskFromRPC(t, RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey})
	_, _ = io.WriteString(os.Stdout, "TASK_CHECKPOINT_COMMITTED\n")
	for {
		time.Sleep(time.Hour)
	}
}

func TestTaskCheckpointSurvivesProcessKillAndReconcilesLaterJournal(t *testing.T) {
	hostFixture(t)
	a, source := taskJournalFixture(t, taskBoundary("task_started", "old"), taskBoundary("task_complete", "old"))
	installTaskActivity(t, a)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-test.run=^TestTaskCheckpointCrashChild$")
	cmd.Env = append(os.Environ(), "WEBMUX_TEST_TASK_CHECKPOINT_CHILD=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(output).ReadString('\n'); ready <- line }()
	select {
	case line := <-ready:
		if line != "TASK_CHECKPOINT_COMMITTED\n" {
			_ = cmd.Wait()
			t.Fatalf("child did not commit evidence: %q %s", line, stderr.String())
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal("owned checkpoint child did not become ready")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("crash child unexpectedly exited cleanly")
	}
	if got := hostSnapshot(t).Task; got == nil || got.Status != "complete" || got.TaskID != "old" {
		t.Fatal("process death lost committed task checkpoint", got)
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_started", "new")), 0600); err != nil {
		t.Fatal(err)
	}
	got := taskFromRPC(t, RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey})
	if got.Status != "in-progress" || got.TaskID != "new" {
		t.Fatal("stale completed cache hid newer native task evidence", got)
	}
}

func TestUnknownCommittedHistoryCannotBeDeletedToReviveTask(t *testing.T) {
	for _, tail := range []string{taskBoundary("turn_aborted", ""), "{invalid}\n", "{\"type\":\"event_msg\",\"payload\":{\"type\":\"thread_rolled_back\"}}\n"} {
		t.Run(tail, func(t *testing.T) {
			hostFixture(t)
			a, source := taskJournalFixture(t, taskBoundary("task_started", "one"))
			installTaskActivity(t, a)
			request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
			if got := taskFromRPC(t, request); got.Status != "in-progress" {
				t.Fatal(got)
			}
			if err := os.WriteFile(a.NativeStateFile, []byte(source+tail), 0600); err != nil {
				t.Fatal(err)
			}
			if got := taskFromRPC(t, request); got.Status != "unknown" {
				t.Fatal(got)
			}
			if saved := hostSnapshot(t).TaskHistory; saved == nil || !authenticTaskCheckpoint(saved, testHostKey) || saved.Status != "unknown" {
				t.Fatal("unknown committed history was not retained", saved)
			}
			if err := os.WriteFile(a.NativeStateFile, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			if got := taskFromRPC(t, request); got.Status != "unknown" || got.Reason != "native-journal-history-conflict" {
				t.Fatal("deleted unknown history revived old task", got)
			}
			if err := os.WriteFile(a.NativeStateFile, []byte(source+tail+taskBoundary("task_started", "new")), 0600); err != nil {
				t.Fatal(err)
			}
			if got := taskFromRPC(t, request); got.Status != "in-progress" || got.TaskID != "new" {
				t.Fatal("later committed task did not supersede unknown history", got)
			}
		})
	}
}

func TestHeaderOnlyJournalCanAdvanceToFirstTask(t *testing.T) {
	hostFixture(t)
	a, source := taskJournalFixture(t)
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	if got := taskFromRPC(t, request); got.Status != "unknown" {
		t.Fatal(got)
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_started", "first")), 0600); err != nil {
		t.Fatal(err)
	}
	if got := taskFromRPC(t, request); got.Status != "in-progress" || got.TaskID != "first" {
		t.Fatal("first committed task could not advance the header-only history", got)
	}
}

func taskGoal(status, thread string, created int64) string {
	data, _ := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "thread_goal_updated", "threadId": thread, "goal": map[string]any{"threadId": thread, "createdAt": created, "status": status, "objective": "private-goal-objective"}}})
	return string(data) + "\n"
}

func TestNativePersistentGoalAndTurnOrdering(t *testing.T) {
	start, end := taskBoundary("task_started", "one"), taskBoundary("task_complete", "one")
	active := taskGoal("active", taskNativeID, 123)
	for _, tc := range []struct{ name, records, status, scope string }{
		{"active goal survives turn completion", active + start + end, "in-progress", "goal"},
		{"completed goal remains idle after accounting", active + start + taskGoal("complete", taskNativeID, 123) + end, "complete", "turn"},
		{"goal completion alone is durable", active + taskGoal("complete", taskNativeID, 123), "complete", "goal"},
		{"paused goal remains paused", active + taskGoal("paused", taskNativeID, 123), "paused", "goal"},
		{"budget stop stays blocked", active + taskGoal("budgetLimited", taskNativeID, 123), "blocked", "goal"},
		{"usage stop stays blocked", active + taskGoal("usageLimited", taskNativeID, 123), "blocked", "goal"},
		{"accounting cannot revive abort", active + start + taskBoundary("turn_aborted", "one") + active, "paused", "turn"},
		{"late completion cannot revive aborted goal", active + start + taskBoundary("turn_aborted", "one") + end, "complete", "turn"},
		{"new turn can continue active goal after abort", active + start + taskBoundary("turn_aborted", "one") + taskBoundary("task_started", "two") + taskBoundary("task_complete", "two"), "in-progress", "goal"},
		{"explicit new goal supersedes completion", active + taskGoal("complete", taskNativeID, 123) + taskGoal("active", taskNativeID, 124), "in-progress", "goal"},
		{"explicit resume supersedes pause", active + taskGoal("paused", taskNativeID, 123) + active, "in-progress", "goal"},
		{"foreign goal is unknown", taskGoal("active", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", 123), "unknown", ""},
		{"unknown goal status", taskGoal("future-status", taskNativeID, 123), "unknown", "goal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := taskJournalFixture(t, tc.records)
			got := observeNativeTask(context.Background(), a, nil)
			if got.Status != tc.status || got.Scope != tc.scope || got.Validate() != nil {
				t.Fatal(got)
			}
			data, _ := json.Marshal(got)
			if bytes.Contains(data, []byte("private-goal-objective")) {
				t.Fatal("goal objective copied into checkpoint")
			}
		})
	}
}

func TestExactJournalContinuityAfterShortLivedResumeIsReadOnly(t *testing.T) {
	hostFixture(t)
	a, source := taskJournalFixture(t, taskBoundary("task_started", "one"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	if got := taskFromRPC(t, request); got.Status != "in-progress" {
		t.Fatal(got)
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "one")), 0600); err != nil {
		t.Fatal(err)
	}
	a.NativeEvidence = "launch-selector"
	a.ShellInstance = "short-lived-resume"
	installTaskActivity(t, a)
	complete := taskFromRPC(t, request)
	if complete.Status != "complete" || complete.Reason != "native-journal-continuity-only" || !authenticTaskCheckpoint(complete, testHostKey) {
		t.Fatal("short-lived completion was not reconciled", complete)
	}
	current := cachedActivity(hostSnapshot(t))
	if current.NativeEvidence != "launch-selector" || complete.AllowsAutomaticNative(&current) {
		t.Fatal("journal observation promoted launch-selector authority")
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "one")+taskBoundary("task_started", "two")), 0600); err != nil {
		t.Fatal(err)
	}
	later := taskFromRPC(t, request)
	if later.Status != "in-progress" || later.TaskID != "two" || later.AllowsAutomaticNative(&current) {
		t.Fatal("continuity lost task order or granted execution", later)
	}
	other := filepath.Join(filepath.Dir(a.NativeStateFile), "different-journal.jsonl")
	data, err := os.ReadFile(a.NativeStateFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, data, 0600); err != nil {
		t.Fatal(err)
	}
	a.NativeStateFile = other
	installTaskActivity(t, a)
	if got := taskFromRPC(t, request); got.Status != "unknown" || got.Reason != "native-identity-unavailable" {
		t.Fatal("continuity borrowed a different source", got)
	}
}

func TestWaitingCodexReconcilesPreviouslyVerifiedJournalWithoutExecutionAuthority(t *testing.T) {
	hostFixture(t)
	a, source := taskJournalFixture(t, taskBoundary("task_started", "one"))
	installTaskActivity(t, a)
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	if got := taskFromRPC(t, request); got.Status != "in-progress" {
		t.Fatal(got)
	}
	a.NativeEvidence = "unavailable"
	installTaskActivity(t, a)
	if got := taskFromRPC(t, request); got.Status != "unknown" {
		t.Fatal("identity loss for a live provider must remain unknown", got)
	}
	if err := RecordHostEvent(Event{Kind: "control", Mode: "waiting", Instance: "waiting-worker"}); err != nil {
		t.Fatal(err)
	}
	current := cachedActivity(hostSnapshot(t))
	waiting := taskFromRPC(t, request)
	if waiting.Status != "in-progress" || waiting.TaskID != "one" || !authenticTaskCheckpoint(waiting, testHostKey) || waiting.AllowsAutomaticNative(&current) {
		t.Fatal("waiting worker lost a signed task or gained execution authority", waiting)
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "one")), 0600); err != nil {
		t.Fatal(err)
	}
	if got := taskFromRPC(t, request); got.Status != "complete" {
		t.Fatal("waiting worker did not reconcile a later completion", got)
	}
	if err := os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "two")+taskBoundary("task_started", "three")), 0600); err != nil {
		t.Fatal(err)
	}
	if got := taskFromRPC(t, request); got.Status != "unknown" || got.Reason != "native-journal-history-conflict" {
		t.Fatal("a rewritten journal prefix supplied waiting task evidence", got)
	}
}
