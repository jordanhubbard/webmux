package recovery

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"reflect"
	"time"
)

// cmd.Wait has joined the exact native child. The alias still owns the
// foreground console until it returns to cmd.exe.
type claudeProcessExit struct {
	event Event
	cause error
}

func (e *claudeProcessExit) Error() string { return "the observed Claude process exited" }

func recoverAfterClaudeExit(exit *claudeProcessExit) error {
	complete := Event{Kind: "complete", Instance: exit.event.Instance, Cwd: exit.event.Cwd}
	defer func() { _ = Emit(complete, os.Stdout) }()

	id, key := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY")
	observed, err := updateHostState(id, key, false, nil)
	if err != nil || !claudeExitCheckpoint(observed, exit.event, key) {
		return exit.cause
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	fresh, err := reconcileHostTask(ctx, id, key, observed)
	cancel()
	if err != nil || !claudeExitCheckpoint(fresh, exit.event, key) ||
		fresh.Task == nil || fresh.Task.Signature != observed.TaskCheckpoint.Signature {
		return exit.cause
	}

	wait, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	admitted, err := waitForRecovery(wait, func(current *HostState) error {
		if !claudeExitCheckpoint(*current, exit.event, key) ||
			!reflect.DeepEqual(current.Task, fresh.Task) ||
			!reflect.DeepEqual(current.Control, fresh.Control) {
			return errors.New("the original Claude task changed before recovery could wait")
		}
		return nil
	})
	if !admitted {
		return exit.cause
	}
	// Return custody to the existing shell after a recovery choice. A
	// competing alias must never receive input intended for the waiter.
	_ = Emit(Event{Kind: "shell", Platform: exit.event.Platform, Instance: exit.event.Instance,
		Helper: os.Getenv("WEBMUX_RECOVERY_HELPER"), Cwd: exit.event.Cwd}, os.Stdout)
	return err
}

func claudeExitCheckpoint(state HostState, event Event, key string) bool {
	cli, control, checkpoint := state.CLI, state.Control, state.TaskCheckpoint
	return state.Recording && state.Complete == nil &&
		cli != nil && cli.Platform == "windows" && cli.CLI == "claude" && cli.NativeEvidence == "native-hook" &&
		cli.Instance == event.Instance && cli.SessionID == event.SessionID && cli.StateFile == event.StateFile &&
		sameDirectory(cli.Cwd, event.Cwd) && ValidNativeID("claude", event.SessionID) &&
		control != nil && control.Mode == "active" && control.Instance == event.Instance &&
		checkpoint != nil && checkpoint.Provider == "claude" && checkpoint.NativeSessionID == event.SessionID &&
		checkpoint.SourceFile == event.StateFile && checkpoint.Status == "in-progress" &&
		checkpoint.Validate() == nil && authenticTaskCheckpoint(checkpoint, key)
}
