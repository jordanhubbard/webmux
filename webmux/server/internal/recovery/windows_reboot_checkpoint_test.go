package recovery

import "testing"

func TestWindowsRebootCheckpointRequiresOriginalBindingAndNewBoot(t *testing.T) {
	activity, _ := taskJournalFixture(t, taskBoundary("task_started", "turn-a"))
	before := executionBoot("host-and-account", taskNativeID)
	after := executionBoot("host-and-account", "8c1e656b-b19a-4444-b83b-9a88e4175104")
	checkpoint := sealTaskCheckpoint(observeNativeTask(t.Context(), activity, nil), testHostKey)
	cli := Event{
		Kind: "cli", CLI: "codex", Instance: "original-shell", Platform: "windows",
		SessionID: activity.NativeSessionID, StateFile: activity.NativeStateFile,
		NativeEvidence: "process-state", ExecutionBoot: before, Cwd: activity.Cwd,
		Configuration: activity.Configuration,
	}
	state := HostState{Recording: true, CLI: &cli, TaskHistory: checkpoint}
	state.WindowsRebootCheckpoint = state.bindWindowsRebootCheckpoint(testHostKey, before, checkpoint)
	if state.WindowsRebootCheckpoint == nil || state.bindWindowsRebootCheckpoint(testHostKey, after, checkpoint) != nil {
		t.Fatal("only the original boot may record process-state proof")
	}
	cli.NativeEvidence = "unavailable"
	state.Control = &Event{Kind: "control", Mode: "waiting", Platform: "windows", Instance: "replacement-shell", ExecutionBoot: after}
	got := state.rebootCheckpointCLI(testHostKey, after)
	if got == nil || got.NativeEvidence != rebootCheckpointEvidence || state.CLI.NativeEvidence != "unavailable" {
		t.Fatal("verified reboot must project the saved identity without replacing live evidence")
	}
	projected := state
	projected.CLI = got
	recovered := cachedActivity(projected)
	if !checkpoint.AllowsAutomaticNativeOnHost(&recovered, state.Control) ||
		observeNativeTask(t.Context(), recovered, checkpoint).Status != "in-progress" {
		t.Fatal("the original journal should remain eligible in the new waiting worker")
	}
	for _, tc := range []struct {
		name   string
		change func(*HostState)
	}{
		{"same boot", func(s *HostState) { s.Control.ExecutionBoot = before }},
		{"active shell", func(s *HostState) { s.Control.Mode = "active" }},
		{"same shell", func(s *HostState) { s.Control.Instance = cli.Instance }},
		{"capture paused", func(s *HostState) { s.Recording = false }},
		{"changed invocation", func(s *HostState) { s.CLI.Instance = "new-invocation" }},
		{"changed journal", func(s *HostState) { s.CLI.StateFile += ".other" }},
		{"forged task history", func(s *HostState) { s.TaskHistory.Signature = "bad" }},
		{"missing proof", func(s *HostState) { s.WindowsRebootCheckpoint = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := state
			cli, control := *state.CLI, *state.Control
			copy.CLI, copy.Control, copy.TaskHistory = &cli, &control, state.TaskHistory.Clone()
			tc.change(&copy)
			if copy.rebootCheckpointCLI(testHostKey, after) != nil {
				t.Fatal("unverified replacement was admitted")
			}
		})
	}
}
