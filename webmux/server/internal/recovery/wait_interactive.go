package recovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
)

// Windows has no qualified shell command capture/evaluation contract yet.
// Reject before durable consumption, keeping native and shell-choice actions
// available without silently interpreting a POSIX replay in cmd.exe.
func prepareWaitingAction(state HostState, action RecoveryAction) (preparedAction, error) {
	if runtime.GOOS == "windows" && action.Kind == "replay" {
		return preparedAction{}, errors.New("command replay is not supported by this Windows recovery worker; reconnect manually")
	}
	return preflightAction(state, action)
}

func WaitForRecovery(ctx context.Context) error {
	_, err := waitForRecovery(ctx, nil)
	return err
}

// A foreground CLI wrapper can retain input after its native child exits.
// Check its authority under the host lock before publishing a waiting worker.
func waitForRecovery(ctx context.Context, admit func(*HostState) error) (bool, error) {
	id, key, instance := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY"), os.Getenv("WEBMUX_RECOVERY_INSTANCE")
	if instance == "" {
		return false, errors.New("recovery startup identity is missing")
	}
	state, err := updateHostState(id, key, false, nil)
	if err != nil {
		return false, err
	}
	if admit != nil {
		if err := admit(&state); err != nil {
			return false, err
		}
	}
	listener, endpoint, cleanup, err := newWaitingSocket()
	if err != nil {
		return false, err
	}
	defer cleanup()
	restore, err := discardWaitingInput(os.Stdin)
	if err != nil {
		return false, err
	}
	defer func() {
		if restore != nil {
			_ = restore()
		}
	}()
	control := Event{Kind: "control", Mode: "waiting", Endpoint: endpoint, Instance: instance, Helper: os.Getenv("WEBMUX_RECOVERY_HELPER"), Platform: runtime.GOOS}
	boot := currentExecutionBoot()
	_, err = updateHostState(id, key, false, func(state *HostState) error {
		if admit != nil {
			if err := admit(state); err != nil {
				return err
			}
		}
		if state.CLI != nil && state.CLI.ExecutionBoot != nil {
			control.ExecutionBoot = boot
		}
		state.Control = &control
		return nil
	})
	if err != nil {
		return false, err
	}
	// The cache already holds the authenticated control state. The terminal
	// hint uses the old packet shape; the RPC snapshot negotiates boot fields.
	if packet, err := Packet(*withoutExecutionBoot(&control)); err == nil {
		_ = SendPacket(packet, os.Stdout)
	}
	fmt.Fprint(os.Stdout, "\r\n[WebMux] Click Recover to reopen this terminal.\r\n")
	prepared, err := serveWaiting(ctx, listener, id, key, instance, prepareWaitingAction)
	_ = listener.Close()
	restoreErr := restore()
	restore = nil
	if err != nil || restoreErr != nil {
		return true, errors.Join(err, restoreErr)
	}
	switch prepared.Kind {
	case "replay":
		return true, ExitStatusError(10)
	case "native":
		err := os.Chdir(prepared.Cwd)
		if err == nil {
			err = RunConfiguredCLI(prepared.Argv, prepared.CLI, prepared.Configuration)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "\r\n[WebMux] Native recovery exited:", err)
			return true, recordNativeRecoveryFailure(id, key, instance, prepared.ID)
		}
	}
	return true, nil
}

func recordNativeRecoveryFailure(id, key, instance, action string) error {
	_, err := updateHostState(id, key, false, func(state *HostState) error {
		if state.Control != nil && state.Control.Instance == instance &&
			len(state.Consumed) > 0 && state.Consumed[len(state.Consumed)-1] == action {
			state.NativeRecoveryFailure = action
		}
		return nil
	})
	return err
}
