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

// A foreground CLI wrapper must still own its console when the waiting
// worker is published. Recheck its admission under the host lock.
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
	cwd, err := os.Getwd()
	if err != nil {
		return false, err
	}
	var admitted bool
	var refused *openCodeContinuation
	for {
		prepared, published, err := waitForRecoveryAction(ctx, id, key, instance, refused, admit)
		admitted = admitted || published
		if err != nil {
			return admitted, err
		}
		admit = nil
		switch prepared.Kind {
		case "replay":
			return admitted, ExitStatusError(10)
		case "native":
			err := os.Chdir(prepared.Cwd)
			continuation := prepared.OpenCode
			if continuation != nil {
				continuation.confirm = func() error {
					return recordOpenCodeContinuation(id, key, instance, continuation, nil)
				}
			}
			if err == nil {
				err = runConfiguredCLI(prepared.Argv, prepared.CLI, prepared.Configuration, continuation)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "\r\n[WebMux] Native recovery exited:", err)
				if continuation == nil {
					return admitted, recordNativeRecoveryFailure(id, key, instance, prepared.ID)
				}
			}
			if continuation != nil {
				switch continuation.outcome {
				case "refused":
					if err := os.Chdir(cwd); err != nil {
						return admitted, err
					}
					refused = continuation
					continue
				case "uncertain":
					return admitted, recordOpenCodeContinuation(id, key, instance, continuation, nil)
				}
			}
		}
		return admitted, nil
	}
}

func waitForRecoveryAction(ctx context.Context, id, key, instance string, refused *openCodeContinuation, admit func(*HostState) error) (preparedAction, bool, error) {
	listener, endpoint, cleanup, err := newWaitingSocket()
	if err != nil {
		return preparedAction{}, false, err
	}
	defer cleanup()
	restore, err := discardWaitingInput(os.Stdin)
	if err != nil {
		return preparedAction{}, false, err
	}
	control := Event{Kind: "control", Mode: "waiting", Endpoint: endpoint, Instance: instance, Helper: os.Getenv("WEBMUX_RECOVERY_HELPER"), Platform: runtime.GOOS}
	boot := currentExecutionBoot()
	if refused != nil {
		err = recordOpenCodeContinuation(id, key, instance, refused, &control)
	} else {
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
	}
	if err != nil {
		return preparedAction{}, false, errors.Join(err, restore())
	}
	// The cache already holds the authenticated control state. The terminal
	// hint uses the old packet shape; the RPC snapshot negotiates boot fields.
	if packet, err := Packet(*withoutExecutionBoot(&control)); err == nil {
		_ = SendPacket(packet, os.Stdout)
	}
	fmt.Fprint(os.Stdout, "\r\n[WebMux] Click Recover to reopen this terminal.\r\n")
	prepared, err := serveWaiting(ctx, listener, id, key, instance, prepareWaitingAction)
	_ = listener.Close()
	return prepared, true, errors.Join(err, restore())
}

func recordOpenCodeContinuation(id, key, instance string, continuation *openCodeContinuation, waiting *Event) error {
	_, err := updateHostStateWithDurability(id, key, false, true, func(state *HostState) error {
		claim := state.OpenCodeContinuation
		if claim == nil || claim.Kind != OpenCodeContinuationEvent || claim.Mode != "claimed" ||
			claim.Instance != continuation.actionID || state.Control == nil ||
			state.Control.Mode != "consumed" || state.Control.Instance != instance {
			return errors.New("OpenCode recovery ownership changed before recording the outcome")
		}
		outcome := *claim
		outcome.Mode = continuation.outcome
		state.OpenCodeContinuation = &outcome
		if waiting != nil {
			// Explicit choices can use the replacement socket. Keep the
			// original action consumed and omit automatic boot admission.
			state.Control = waiting
		}
		return nil
	})
	return err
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
