package recovery

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeProcessExitRequiresOriginalSignedActiveCheckpoint(t *testing.T) {
	const key = "00112233445566778899aabbccddeeff"
	const native = "1e59e917-6798-4e91-87a0-631dd00a1a4a"
	cwd := t.TempDir()
	journal := filepath.Join(cwd, native+".jsonl")
	event := Event{Kind: "cli", Platform: "windows", Instance: "original-shell",
		CLI: "claude", NativeEvidence: "native-hook", Cwd: cwd, SessionID: native, StateFile: journal}
	checkpoint := TaskCheckpoint{
		Provider: "claude", NativeSessionID: native, TaskID: "active-prompt",
		Scope: "turn", Status: "in-progress", Reason: claudePromptPendingReason,
		SourceFile: journal, SourceBytes: 128, BoundaryOffset: 64, Sequence: 1, SourceDigest: strings.Repeat("0", 64),
	}
	tests := []struct {
		name   string
		change func(*HostState)
		want   bool
	}{
		{name: "verified exit", want: true},
		{name: "paused", change: func(s *HostState) { s.Recording = false }},
		{name: "changed console", change: func(s *HostState) { s.Control.Instance = "replacement-shell" }},
		{name: "existing waiter", change: func(s *HostState) { s.Control.Mode = "waiting" }},
		{name: "changed conversation", change: func(s *HostState) { s.CLI.SessionID = "08bbfe0e-d31c-4cb6-9d18-546eea56a08c" }},
		{name: "changed journal", change: func(s *HostState) { s.CLI.StateFile += ".old" }},
		{name: "unverified native identity", change: func(s *HostState) { s.CLI.NativeEvidence = "launch-selector" }},
		{name: "invalid signature", change: func(s *HostState) { s.TaskCheckpoint.Signature = "unverified" }},
		{name: "completed turn", change: func(s *HostState) {
			s.TaskCheckpoint.Status, s.TaskCheckpoint.Reason = "complete", claudeCompleteReason
			s.TaskCheckpoint.Sequence = 2
			s.TaskCheckpoint = sealTaskCheckpoint(s.TaskCheckpoint, key)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cli := event
			state := HostState{Recording: true, CLI: &cli, TaskCheckpoint: sealTaskCheckpoint(&checkpoint, key),
				Control: &Event{Kind: "control", Mode: "active", Instance: event.Instance}}
			if tc.change != nil {
				tc.change(&state)
			}
			if got := claudeExitCheckpoint(state, event, key); got != tc.want {
				t.Fatalf("qualifies interrupted Claude exit = %v, want %v", got, tc.want)
			}
		})
	}
}
