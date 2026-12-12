//go:build linux

package recovery

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestCodexWriterExitRequiresMatchingAuthenticatedOwnership(t *testing.T) {
	if !currentExecutionBoot().valid() {
		t.Skip("execution boot identity is unavailable")
	}
	hostFixture(t)
	activity, _ := taskJournalFixture(t, taskBoundary("task_started", "original"))
	command := exec.Command("sh", "-c", `(exec 3>>"$1"; exec sleep 30) & wait; exec sleep 30`, "launcher", activity.NativeStateFile)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	}()

	var writer *codexWriterProcesses
	deadline := time.Now().Add(3 * time.Second)
	for writer == nil && time.Now().Before(deadline) {
		writer = observeCodexWriter(command.Process.Pid, activity.NativeStateFile)
		if writer == nil {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if writer == nil || writer.Launcher.PID != command.Process.Pid || writer.Writer.PID == command.Process.Pid {
		t.Fatal("the writable journal descriptor was not bound to the child writer")
	}
	child, err := os.FindProcess(writer.Writer.PID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !exitedCodexProcess(writer.Writer) {
			_ = child.Kill()
		}
	})
	event := Event{
		Kind: "cli", Platform: "linux", CLI: "codex", Instance: activity.ShellInstance,
		NativeEvidence: "process-state", SessionID: activity.NativeSessionID,
		StateFile: activity.NativeStateFile, Cwd: activity.Cwd, Configuration: activity.Configuration,
		codexWriter: writer,
	}
	if err := RecordHostEvent(event); err != nil {
		t.Fatal(err)
	}
	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey}
	saved := taskFromRPC(t, request)
	if saved.Status != "in-progress" {
		t.Fatal(saved)
	}
	if err := RecordHostEvent(Event{Kind: "control", Mode: "waiting", Instance: "replacement-worker"}); err != nil {
		t.Fatal(err)
	}
	if state := hostSnapshot(t); state.exitedCodexWriterCLI(testHostKey) != nil {
		t.Fatal("a waiting terminal granted recovery authority while its writer was alive")
	}
	live := checkpointActivity(hostSnapshot(t), testHostKey)
	if live.CanAutoResumeNative() || live.NativeEvidence != "unavailable" {
		t.Fatal("published stale live ownership for a waiting terminal", live.NativeEvidence)
	}
	if err := child.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for !exitedCodexProcess(writer.Writer) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !exitedCodexProcess(writer.Writer) || hostSnapshot(t).exitedCodexWriterCLI(testHostKey) != nil {
		t.Fatal("the surviving launcher did not fence automatic recovery")
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	state := hostSnapshot(t)
	verified := state.exitedCodexWriterCLI(testHostKey)
	if verified == nil || verified.NativeEvidence != codexWriterExitEvidence {
		t.Fatal("exact writer exit did not preserve Codex identity")
	}
	after := taskFromRPC(t, request)
	if after.TaskID != saved.TaskID || after.BoundaryOffset != saved.BoundaryOffset ||
		!after.AllowsAutomaticNativeOnHost(&Activity{
			Platform: verified.Platform, CLI: verified.CLI, NativeEvidence: verified.NativeEvidence,
			NativeSessionID: verified.SessionID, ShellInstance: verified.Instance,
			Configuration: verified.Configuration,
		}, state.Control) {
		t.Fatal("the original signed task is unavailable after writer exit", after)
	}
	request.TaskEvidence = true
	raw := HostRPC(t.Context(), request)
	for _, observation := range raw.Events {
		if observation.Kind == "cli" && observation.NativeEvidence != "unavailable" {
			t.Fatal("sent new identity evidence to a legacy controller")
		}
	}
	request.CodexWriterExitEvidence = true
	negotiated := HostRPC(t.Context(), request)
	exitPublished := false
	for _, observation := range negotiated.Events {
		if observation.Kind == "cli" && observation.NativeEvidence == codexWriterExitEvidence && Verify(observation, request.Key) {
			exitPublished = true
		}
	}
	if !exitPublished {
		t.Fatal("the capable controller did not receive the authenticated writer exit")
	}

	witness := *state.CodexWriter
	witness.Processes.Writer.Birth = "1"
	state.CodexWriter = &witness
	if state.exitedCodexWriterCLI(testHostKey) != nil {
		t.Fatal("accepted a modified process witness")
	}
	original, err := os.ReadFile(activity.NativeStateFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(activity.NativeStateFile, activity.NativeStateFile+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activity.NativeStateFile, original, 0600); err != nil {
		t.Fatal(err)
	}
	if state := hostSnapshot(t); state.exitedCodexWriterCLI(testHostKey) != nil {
		t.Fatal("accepted a different journal inode with identical contents")
	}
}
