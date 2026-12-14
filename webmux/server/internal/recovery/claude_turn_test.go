package recovery

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeTurnRequiresAuthenticatedInterruptionOfLatestJournalPrompt(t *testing.T) {
	hostFixture(t)
	home, cwd := t.TempDir(), t.TempDir()
	project := filepath.Join(home, "projects", "private-project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "08bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	const instance = "cli-instance"
	const unknown = "provider-task-evidence-unavailable"
	const interrupted = "native-claude-user-interrupt-recorded"
	file := filepath.Join(project, id+".jsonl")
	if err := RecordHostEvent(Event{
		Kind: "cli", CLI: "claude", Version: "2.1.341 (Claude Code)", Instance: instance,
		Cwd: cwd, SessionID: id, StateFile: file, NativeEvidence: "native-hook",
		Configuration: &NativeConfiguration{
			Version: 2, Roots: map[string]string{"CLAUDE_CONFIG_DIR": home},
			Executable: &NativeExecutable{Path: filepath.Join(home, "claude"), SHA256: strings.Repeat("0", 64)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	writePrompt := func(promptID string) {
		t.Helper()
		line := fmt.Sprintf(`{"type":"user","sessionId":%q,"cwd":%q,"promptId":%q,"message":{"content":"same private prompt"}}`+"\n",
			id, cwd, promptID)
		if err := os.WriteFile(file, []byte(line), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(state HostState, reason string) {
		t.Helper()
		a := checkpointActivity(state, testHostKey)
		got := observeNativeTask(context.Background(), a, nil)
		if got.Validate() != nil || got.Status != "unknown" || got.Reason != reason || got.AllowsAutomaticNative(&a) {
			t.Fatalf("unexpected Claude recovery decision: %+v, want %s", got, reason)
		}
		if got.DiagnosticReason() != reason {
			t.Fatalf("startup diagnostic = %q, want %q", got.DiagnosticReason(), reason)
		}
	}
	submit := claudeSessionObservation{Event: "UserPromptSubmit", SessionID: id, Transcript: file, Cwd: cwd, PromptID: "prompt-one"}
	cancel := submit
	cancel.Event, cancel.Source, cancel.Reason, cancel.Via = "Interrupt", "user", "stop", "terminal"
	record := func(event claudeSessionObservation) bool {
		return recordClaudeTurn(testHostSession, testHostKey, instance, cwd, event)
	}
	writePrompt(submit.PromptID)
	if record(cancel) || !record(submit) {
		t.Fatal("an interruption must follow an authenticated submission")
	}
	check(hostSnapshot(t), unknown)
	wrongPrompt := cancel
	wrongPrompt.PromptID = "prompt-other"
	if record(wrongPrompt) || !record(cancel) {
		t.Fatal("an interruption must match its submitted prompt")
	}
	state := hostSnapshot(t)
	check(state, interrupted)
	tampered := *state.ClaudeTurn
	tampered.Signature = "invalid"
	state.ClaudeTurn = &tampered
	check(state, unknown)

	writePrompt("prompt-two")
	check(hostSnapshot(t), unknown)
	writePrompt("")
	check(hostSnapshot(t), unknown)
	paused := false
	response := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "policy", Recording: &paused})
	if response.Error != "" || record(submit) || hostSnapshot(t).ClaudeTurn != nil {
		t.Fatalf("capture pause retained or accepted a prompt receipt: %+v", response)
	}
}

func TestClaudeCompletionRequiresQuietStopAndSettledJournal(t *testing.T) {
	hostFixture(t)
	home, cwd := t.TempDir(), t.TempDir()
	project := filepath.Join(home, "projects", "fixture")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "08bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	const instance = "claude-completion-fixture"
	file := filepath.Join(project, id+".jsonl")
	if err := RecordHostEvent(Event{
		Kind: "cli", CLI: "claude", Version: "2.1.341 (Claude Code)", Instance: instance,
		Cwd: cwd, SessionID: id, StateFile: file, NativeEvidence: "native-hook",
		Configuration: &NativeConfiguration{
			Version: 2, Roots: map[string]string{"CLAUDE_CONFIG_DIR": home},
			Executable: &NativeExecutable{Path: filepath.Join(home, "claude"), SHA256: strings.Repeat("0", 64)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	record := func(fields string) string {
		return fmt.Sprintf("{\"sessionId\":%q,\"cwd\":%q,%s}\n", id, cwd, fields)
	}
	prompt := record(`"type":"user","promptId":"prompt-one","message":{"content":"Fixture"}`)
	answer := record(`"type":"assistant","message":{"stop_reason":"end_turn","content":[]}`)
	summary := record(`"type":"system","subtype":"stop_hook_summary","uuid":"summary-one","preventedContinuation":false,"stopReason":"","hookErrors":[],"failedHookErrorIndexes":[]`)
	duration := record(`"type":"system","subtype":"turn_duration","parentUuid":"summary-one","durationMs":10,"isMeta":false`)
	journal := prompt + answer + summary + duration
	submit := claudeSessionObservation{Event: "UserPromptSubmit", SessionID: id, Transcript: file, Cwd: cwd, PromptID: "prompt-one"}
	stop := submit
	stop.Event, stop.Quiescent = "Stop", true
	capture := func(event claudeSessionObservation) bool {
		return recordClaudeTurn(testHostSession, testHostKey, instance, cwd, event)
	}
	if capture(stop) || !capture(submit) || !capture(stop) {
		t.Fatal("a matching authenticated submission must precede Stop")
	}
	for _, tc := range []struct {
		name, content string
		complete      bool
	}{
		{name: "settled prompt", content: journal, complete: true},
		{name: "response still streaming", content: prompt + answer},
		{name: "Stop ran before continuation", content: prompt + answer + summary},
		{name: "unrelated duration", content: strings.ReplaceAll(journal, "\"parentUuid\":\"summary-one\"", "\"parentUuid\":\"other\"")},
		{name: "Stop blocked", content: strings.ReplaceAll(journal, "\"preventedContinuation\":false", "\"preventedContinuation\":true")},
		{name: "Stop hook error", content: strings.ReplaceAll(journal, "\"hookErrors\":[]", "\"hookErrors\":[\"fixture\"]")},
		{name: "new prompt", content: journal + strings.ReplaceAll(prompt, "prompt-one", "prompt-two")},
		{name: "later assistant", content: journal + answer},
		{name: "unmatched tool call", content: prompt + record(`"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_fixture"}]}`) + answer + summary + duration},
		{name: "incomplete record", content: journal + "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			a := checkpointActivity(hostSnapshot(t), testHostKey)
			got := observeNativeTask(context.Background(), a, nil)
			if got.Validate() != nil || (got.Status == "complete") != tc.complete || got.AllowsAutomaticNative(&a) {
				t.Fatalf("unexpected Claude decision: %+v", got)
			}
		})
	}
	if err := os.WriteFile(file, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}
	for _, modern := range []bool{false, true} {
		response := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey,
			Operation: "snapshot", TaskEvidence: true, ClaudeTaskEvidence: modern})
		if response.Error != "" {
			t.Fatal(response.Error)
		}
		var task *TaskCheckpoint
		for _, event := range response.Events {
			if event.Kind == "task" {
				task = event.Task
			}
		}
		if task == nil || !authenticTaskCheckpoint(task, testHostKey) || (task.Status == "complete") != modern {
			t.Fatalf("task negotiation %t: %+v", modern, task)
		}
	}
	original := hostSnapshot(t).TaskCheckpoint
	if !authenticTaskCheckpoint(original, testHostKey) || original.Status != "complete" {
		t.Fatalf("expected a signed completion before changing the journal: %+v", original)
	}
	for _, tc := range []struct{ name, content, reason string }{
		{"shorter journal", strings.Replace(journal, "Fixture", "Short", 1), "native-journal-behind-checkpoint"},
		{"same-size edit", strings.Replace(journal, "Fixture", "Changed", 1), "native-journal-history-conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			state, err := reconcileHostTask(t.Context(), testHostSession, testHostKey, hostSnapshot(t))
			if err != nil {
				t.Fatal(err)
			}
			if !authenticTaskCheckpoint(state.Task, testHostKey) || state.Task.Status != "unknown" ||
				state.Task.Reason != tc.reason || state.TaskCheckpoint == nil || state.TaskHistory == nil ||
				state.TaskCheckpoint.Signature != original.Signature || state.TaskHistory.Signature != original.Signature {
				t.Fatalf("changed journal replaced signed history: task=%+v checkpoint=%+v history=%+v",
					state.Task, state.TaskCheckpoint, state.TaskHistory)
			}
		})
	}
	extended := journal + "{\"type\":\"file-history-snapshot\"}\n"
	if err := os.WriteFile(file, []byte(extended), 0600); err != nil {
		t.Fatal(err)
	}
	state, err := reconcileHostTask(t.Context(), testHostSession, testHostKey, hostSnapshot(t))
	if err != nil {
		t.Fatal(err)
	}
	if !authenticTaskCheckpoint(state.Task, testHostKey) || state.Task.Status != "complete" ||
		state.Task.SourceBytes != int64(len(extended)) || state.Task.BoundaryOffset != original.BoundaryOffset {
		t.Fatalf("valid append did not preserve the settled turn: %+v", state.Task)
	}
	stop.Quiescent = false
	if !capture(stop) {
		t.Fatal("a matching nonquiet Stop must invalidate the earlier observation")
	}
	a := checkpointActivity(hostSnapshot(t), testHostKey)
	if got := observeNativeTask(context.Background(), a, nil); got.Status != "unknown" {
		t.Fatalf("registered background work reported as complete: %+v", got)
	}
}

func TestClaudePendingCheckpointFollowsAuthenticatedJournal(t *testing.T) {
	hostFixture(t)
	home, cwd := t.TempDir(), t.TempDir()
	project := filepath.Join(home, "projects", "fixture")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "08bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	const instance = "claude-pending-fixture"
	file := filepath.Join(project, id+".jsonl")
	if err := RecordHostEvent(Event{
		Kind: "cli", CLI: "claude", Version: "2.1.341 (Claude Code)", Instance: instance,
		Cwd: cwd, SessionID: id, StateFile: file, NativeEvidence: "native-hook",
		Configuration: &NativeConfiguration{
			Version: 2, Roots: map[string]string{"CLAUDE_CONFIG_DIR": home},
			Executable: &NativeExecutable{Path: filepath.Join(home, "claude"), SHA256: strings.Repeat("0", 64)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	line := func(fields string) string {
		return fmt.Sprintf("{\"sessionId\":%q,\"cwd\":%q,%s}\n", id, cwd, fields)
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	prompt := line(`"type":"user","uuid":"user-one","promptId":"prompt-one","message":{"content":"private prompt"}`)
	tool := line(`"type":"assistant","uuid":"tool-message","parentUuid":"user-one","message":{"stop_reason":"tool_use","content":[{"type":"tool_use","id":"toolu_one"}]}`)
	contextAttachment := line(`"type":"attachment","uuid":"context-one","parentUuid":"user-one","attachment":{"type":"session_context"}`)
	toolAfterContext := strings.ReplaceAll(tool, "user-one", "context-one")
	result := line(`"type":"user","uuid":"tool-result","parentUuid":"tool-message","promptId":"prompt-one","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_one","content":"private result"}]}`)
	failedResult := strings.Replace(result, `"content":"private result"`, `"is_error":true,"content":"Exit code 137"`, 1)
	submit := claudeSessionObservation{Event: "UserPromptSubmit", SessionID: id, Transcript: file, Cwd: cwd, PromptID: "prompt-one"}
	write(prompt)
	if !recordClaudeTurn(testHostSession, testHostKey, instance, cwd, submit) {
		t.Fatal("authenticated prompt was rejected")
	}
	state := hostSnapshot(t)
	activity := checkpointActivity(state, testHostKey)
	pending := observeNativeTask(t.Context(), activity, nil)
	if pending.Validate() != nil || pending.Status != "in-progress" || pending.Reason != claudePromptPendingReason ||
		pending.TaskID != submit.PromptID || pending.BoundaryOffset != int64(len(prompt)) || pending.Sequence != 1 ||
		pending.AllowsAutomaticNative(&activity) {
		t.Fatalf("unexpected prompt checkpoint: %+v", pending)
	}
	for _, tc := range []struct{ name, content, status, reason string }{
		{"committed tool result", prompt + tool + result, "in-progress", claudeFollowupPendingReason},
		{"failed tool result may have side effects", prompt + tool + failedResult, "unknown", "native-claude-tool-outcome-uncertain"},
		{"native context chain", prompt + contextAttachment + toolAfterContext + result, "in-progress", claudeFollowupPendingReason},
		{"unrecognized attachment", prompt + strings.ReplaceAll(contextAttachment, "session_context", "unknown") + toolAfterContext + result, "unknown", "provider-task-evidence-unavailable"},
		{"unmatched tool", prompt + tool, "unknown", "native-claude-tool-outcome-uncertain"},
		{"wrong parent", prompt + tool + strings.ReplaceAll(result, "tool-message", "another-message"), "unknown", "provider-task-evidence-unavailable"},
		{"journal behind proof", strings.ReplaceAll(prompt, "private prompt", "shorter"), "unknown", "native-journal-behind-checkpoint"},
		{"modified prefix", strings.ReplaceAll(prompt, "private prompt", "changed prompt") + tool + result, "unknown", "native-journal-history-conflict"},
		{"partial line", prompt + tool + result + "{", "unknown", "provider-task-evidence-unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(tc.content)
			got := observeNativeTask(t.Context(), activity, pending)
			if got.Validate() != nil || got.Status != tc.status || got.Reason != tc.reason || got.AllowsAutomaticNative(&activity) {
				t.Fatalf("unexpected observation: %+v", got)
			}
		})
	}
	plan := strings.ReplaceAll(contextAttachment, "session_context", "plan_mode")
	for _, tc := range []struct {
		name, mode, receiptPrompt, attachment, want string
	}{
		{"authenticated plan context", "plan", "prompt-one", plan, "in-progress"},
		{"plan context with other mode", "acceptEdits", "prompt-one", plan, "unknown"},
		{"plan context from another prompt", "plan", "different-prompt", plan, "unknown"},
		{"plan context with wrong parent", "plan", "prompt-one", strings.ReplaceAll(plan, "user-one", "wrong-parent"), "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withPlan := state
			receipt := *state.ClaudeTurn
			receipt.PermissionMode, receipt.PromptID = tc.mode, tc.receiptPrompt
			receipt.Signature = receipt.sign(testHostKey)
			withPlan.ClaudeTurn = &receipt
			write(prompt + tc.attachment + toolAfterContext + result)
			got := observeNativeTask(t.Context(), checkpointActivity(withPlan, testHostKey), pending)
			if got.Validate() != nil || got.Status != tc.want || got.AllowsAutomaticNative(nil) {
				t.Fatalf("unexpected plan context observation: %+v", got)
			}
		})
	}
	write(prompt + tool + result)
	legacy := *state.ClaudeTurn
	legacy.Event = ""
	legacy.Signature = legacy.sign(testHostKey)
	state.ClaudeTurn = &legacy
	if got := observeNativeTask(t.Context(), checkpointActivity(state, testHostKey), pending); got.Status != "unknown" {
		t.Fatalf("receipt without explicit submission gained pending evidence: %+v", got)
	}
	for _, supportsPending := range []bool{false, true} {
		response := HostRPC(t.Context(), RPCRequest{
			Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "snapshot", TaskEvidence: true,
			ClaudeTaskEvidence: true, ClaudePendingEvidence: supportsPending,
		})
		if response.Error != "" {
			t.Fatal(response.Error)
		}
		var checkpoint *TaskCheckpoint
		for _, event := range response.Events {
			if event.Kind == "task" {
				checkpoint = event.Task
			}
		}
		if checkpoint == nil || !authenticTaskCheckpoint(checkpoint, testHostKey) ||
			(checkpoint.Status == "in-progress") != supportsPending {
			t.Fatalf("pending evidence negotiation %t: %+v", supportsPending, checkpoint)
		}
	}
	persisted := hostSnapshot(t).Task
	if persisted == nil || persisted.Reason != claudeFollowupPendingReason ||
		persisted.BoundaryOffset != int64(len(prompt+tool+result)) || persisted.Sequence != 3 ||
		!authenticTaskCheckpoint(persisted, testHostKey) {
		t.Fatalf("pending result was not retained as an authenticated checkpoint: %+v", persisted)
	}
}
