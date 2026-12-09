package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func unfinishedTaskAction(t *testing.T) (RPCRequest, Activity, string) {
	t.Helper()
	request := waitingFixture(t)
	a, source := taskJournalFixture(t, taskBoundary("task_started", "one"))
	installTaskActivity(t, a)
	proof := taskFromRPC(t, RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey})
	request.Action.Kind, request.Action.Task, request.Action.Revision = NativeTaskAction, proof, hostSnapshot(t).Revision
	return request, a, source
}

func TestTaskActionRejectsStaleNativeEvidenceBeforePreflight(t *testing.T) {
	for _, tc := range []struct{ name, tail string }{
		{"completion", taskBoundary("task_complete", "one")},
		{"pause", taskBoundary("turn_aborted", "one")},
		{"later task", taskBoundary("task_started", "two")},
		{"reused task ID", taskBoundary("task_started", "one")},
		{"partial record", "{partial"},
		{"malformed committed record", "{malformed}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, a, source := unfinishedTaskAction(t)
			if err := os.WriteFile(a.NativeStateFile, []byte(source+tc.tail), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
				calls++
				return preparedAction{Kind: "native"}, nil
			})
			if err == nil || calls != 0 || len(hostSnapshot(t).Consumed) != 0 {
				t.Fatal("stale task reached preflight/consumption", calls, err)
			}
		})
	}
}

func TestTaskActionRechecksNativeCompletionAfterPreflight(t *testing.T) {
	request, a, source := unfinishedTaskAction(t)
	calls := 0
	_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
		calls++
		return preparedAction{Kind: "native"}, os.WriteFile(a.NativeStateFile, []byte(source+taskBoundary("task_complete", "one")), 0600)
	})
	if err == nil || calls != 1 || len(hostSnapshot(t).Consumed) != 0 || hostSnapshot(t).Control.Mode != "waiting" {
		t.Fatal("completed task consumed after slow preflight", calls, err)
	}
}

func TestTaskActionConsumesExactTaskOnceDespiteLaterNoise(t *testing.T) {
	request, a, source := unfinishedTaskAction(t)
	noise := "{\"type\":\"event_msg\",\"payload\":{\"type\":\"exec_command_end\",\"output\":\"task_complete is just text\"}}\n"
	if err := os.WriteFile(a.NativeStateFile, []byte(source+noise), 0600); err != nil {
		t.Fatal(err)
	}
	prepared, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) { return preparedAction{Kind: "native"}, nil })
	saved := hostSnapshot(t)
	if err != nil || prepared.Kind != "native" || len(saved.Consumed) != 1 || saved.Task.TaskID != "one" || saved.Task.SourceBytes != int64(len(source+noise)) || !authenticTaskCheckpoint(saved.Task, testHostKey) {
		t.Fatal(saved.Task, err)
	}
	if _, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", preflightAction); err == nil {
		t.Fatal("duplicate task action consumed twice")
	}
}

func TestTaskActionRecoversNewTaskAfterOlderTurnEnds(t *testing.T) {
	for _, end := range []string{"task_complete", "turn_complete", "turn_aborted"} {
		t.Run(end, func(t *testing.T) {
			request, a, source := unfinishedTaskAction(t)
			tail := taskBoundary("task_started", "two") + taskBoundary(end, "one")
			if err := os.WriteFile(a.NativeStateFile, []byte(source+tail), 0600); err != nil {
				t.Fatal(err)
			}
			proof := taskFromRPC(t, RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey})
			if proof.Status != "in-progress" || proof.TaskID != "two" {
				t.Fatal("late old end hid the newer task from durable recovery", proof)
			}
			request.Action.Task, request.Action.Revision = proof, hostSnapshot(t).Revision
			prepared, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
				return preparedAction{Kind: "native"}, nil
			})
			saved := hostSnapshot(t)
			if err != nil || prepared.Kind != "native" || len(saved.Consumed) != 1 || saved.Task.TaskID != "two" || saved.Task.SourceBytes != int64(len(source+tail)) || !authenticTaskCheckpoint(saved.Task, testHostKey) {
				t.Fatal("newer unfinished task did not consume exactly its authenticated intent", saved.Task, err)
			}
			if _, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", preflightAction); err == nil {
				t.Fatal("new task intent was consumed twice")
			}
		})
	}
}

func TestTaskActionRejectsInvalidProofAndLegacyActionShape(t *testing.T) {
	for _, name := range []string{"missing proof", "legacy action", "forged signature", "foreign task", "paused capture", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			request, _, _ := unfinishedTaskAction(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "missing proof":
				request.Action.Task = nil
			case "legacy action":
				request.Action.Kind = "native"
			case "forged signature":
				request.Action.Task.Signature = "forged"
			case "foreign task":
				request.Action.Task.TaskID = "another-task"
				request.Action.Task = sealTaskCheckpoint(request.Action.Task, testHostKey)
			case "paused capture":
				_, err := updateHostState(testHostSession, testHostKey, false, func(s *HostState) error { s.Recording = false; return nil })
				if err != nil {
					t.Fatal(err)
				}
				request.Action.Revision = hostSnapshot(t).Revision
			case "cancelled":
				cancel()
			}
			called := false
			_, err := acceptWaitingActionContext(ctx, request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
				called = true
				return preparedAction{Kind: "native"}, nil
			})
			if err == nil || called || len(hostSnapshot(t).Consumed) != 0 {
				t.Fatal("invalid task reached preflight", called, err)
			}
		})
	}
}

func TestTaskContinuationNativeArgvPreservesGoalRuntimeAndManualResume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix CLI argument fixture; native Windows integration remains required")
	}
	a, _ := taskJournalFixture(t, taskBoundary("task_started", "one"))
	binaryDir := t.TempDir()
	cli := filepath.Join(binaryDir, "codex")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nprintf '%s\\n' 'codex 0.172.0 SESSION_ID PROMPT'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", binaryDir)
	a.Configuration = captureNativeConfiguration("codex")
	bindNativeExecutable(a.Configuration, cli)
	task := observeNativeTask(context.Background(), a, nil)
	manual, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a})
	if err != nil || len(manual) != 3 || manual[2] != a.NativeSessionID {
		t.Fatal(manual, err)
	}
	turn, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a, Task: task})
	if err != nil || len(turn) != 4 || turn[2] != a.NativeSessionID || !strings.Contains(turn[3], "Continue the interrupted task") || !strings.Contains(turn[3], "Do not repeat side effects") {
		t.Fatal(turn, err)
	}
	shared := a
	shared.NativeEvidence = "native-selection"
	shared.ExecutionBoot = executionBoot("fixture", "11111111-1111-4111-8111-111111111111")
	waiting := executionBoot("fixture", "22222222-2222-4222-8222-222222222222")
	var response bytes.Buffer
	wire, err := json.Marshal(NativeResume{Activity: shared, Task: task, WaitingBoot: waiting})
	if err != nil {
		t.Fatal(err)
	}
	if err := ServeNativePreflight(bytes.NewReader(wire), &response); err != nil {
		t.Fatal(err)
	}
	var preflight nativePreflightResult
	if err := json.Unmarshal(response.Bytes(), &preflight); err != nil || preflight.Error != "" || len(preflight.Argv) != 4 {
		t.Fatalf("shared reboot evidence did not reach native preflight: %+v, %v", preflight, err)
	}
	task.Scope = "goal"
	goal, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a, Task: task})
	if err != nil || len(goal) != 3 {
		t.Fatal("extra prompt submitted to native goal runtime", goal, err)
	}
	if _, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a, Task: task, Context: "unapproved transcript"}); err == nil {
		t.Fatal("automatic task accepted transcript handoff")
	}
}
