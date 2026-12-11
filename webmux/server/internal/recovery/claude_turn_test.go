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
