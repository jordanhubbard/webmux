//go:build linux || darwin

package recovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedCodexRecoveryRecognizesSocketLeftByPreviousBoot(t *testing.T) {
	home := t.TempDir()
	control := filepath.Join(home, "app-server-control")
	if err := os.Mkdir(control, 0700); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(control, "app-server-control.sock")
	if err := os.Symlink(filepath.Join(control, "expired.sock"), endpoint); err != nil {
		t.Fatal(err)
	}
	if err := requireUnloadedCodexThread(t.Context(), home, Activity{}); err != nil {
		t.Fatalf("the previous boot's missing socket was treated as a live daemon: %v", err)
	}
}

func TestSharedCodexRecoveryRequiresRestartAndConsumesOneConversation(t *testing.T) {
	hostFixture(t)
	current := currentExecutionBoot()
	if current == nil {
		t.Skip("the OS did not expose both execution host and boot identifiers")
	}
	currentFixture, _ := taskJournalFixture(t, taskBoundary("task_started", "one"))
	currentFixture.NativeEvidence = "native-selection"
	previous := *current
	previous.Boot = strings.Repeat("a", 64)
	currentFixture.ExecutionBoot = &previous

	makeRequest := func(id, bootKey string, previous *ExecutionBoot) RPCRequest {
		t.Helper()
		if err := InitializeHostState(id, bootKey, true); err != nil {
			t.Fatal(err)
		}
		if _, err := updateHostState(id, bootKey, false, func(state *HostState) error {
			state.CLI = &Event{
				Kind: "cli", CLI: "codex", NativeEvidence: "native-selection", ExecutionBoot: previous,
				Configuration: currentFixture.Configuration, Cwd: currentFixture.Cwd, SessionID: currentFixture.NativeSessionID,
				StateFile: currentFixture.NativeStateFile, Instance: "original-viewer",
			}
			state.Control = &Event{Kind: "control", Mode: "waiting", Instance: "waiting-viewer", ExecutionBoot: current}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		response := HostRPC(context.Background(), RPCRequest{
			Protocol: 1, Operation: "snapshot", SessionID: id, Key: bootKey,
			TaskEvidence: true, ExecutionBootEvidence: true,
		})
		var proof *TaskCheckpoint
		for _, event := range response.Events {
			if event.Kind == "task" {
				proof = event.Task
			}
		}
		if response.Error != "" || proof == nil || proof.Status != "in-progress" {
			t.Fatalf("expected a verified unfinished task, got %v, %s", proof, response.Error)
		}
		return RPCRequest{
			Protocol: 1, Operation: "action", SessionID: id, Key: bootKey,
			Action: &RecoveryAction{ID: testActionID, Kind: NativeTaskAction, Instance: "waiting-viewer", Revision: response.Revision, Task: proof},
		}
	}
	prepare := func(HostState, RecoveryAction) (preparedAction, error) {
		return preparedAction{Kind: "native"}, nil
	}
	sameBoot := makeRequest(testHostSession, testHostKey, current)
	if _, err := acceptWaitingAction(sameBoot, sameBoot.SessionID, sameBoot.Key, "waiting-viewer", prepare); err == nil {
		t.Fatal("a daemon from the same boot could have continued the task")
	}
	first := makeRequest(testHostSession, testHostKey, &previous)
	second := makeRequest("d1d0778b-d9d1-4c4e-97b9-193728ab2e06", "12abaa238f7d78765bdc0598a9333adb", &previous)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, request := range []RPCRequest{first, second} {
		go func() {
			<-start
			_, err := acceptWaitingAction(request, request.SessionID, request.Key, "waiting-viewer", prepare)
			results <- err
		}()
	}
	close(start)
	var consumed, duplicate int
	for range 2 {
		switch err := <-results; {
		case err == nil:
			consumed++
		case strings.Contains(err.Error(), "already has an automatic recovery reservation"):
			duplicate++
		default:
			t.Fatalf("unexpected waiting action result: %v", err)
		}
	}
	if consumed != 1 || duplicate != 1 {
		t.Fatalf("expected one execution and one duplicate refusal, got %d and %d", consumed, duplicate)
	}
}
