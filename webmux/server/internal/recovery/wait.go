package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"reflect"
	"runtime"
	"strings"
	"time"
)

type preparedAction struct {
	ID            string
	CLI           string
	Configuration *NativeConfiguration
	Kind          string
	Cwd           string
	Command       string
	Argv          []string
	OpenCode      *openCodeContinuation
}

type refreshRequiredError struct{ message string }

func (e *refreshRequiredError) Error() string { return e.message }

func refreshRequired(message string) error { return &refreshRequiredError{message} }

func refusalRetry(err error) string {
	var refresh *refreshRequiredError
	if errors.As(err, &refresh) {
		return RefreshSameTask
	}
	return ""
}

const (
	refusalWaitingState          = "waiting-state"
	refusalCheckpointObservation = "checkpoint-observation"
	refusalNativePreflight       = "native-preflight"
	refusalCheckpointPublication = "checkpoint-publication"
	refusalIntentPublication     = "intent-publication"
)

type stagedRefusal struct {
	error
	stage string
}

func (e stagedRefusal) Unwrap() error { return e.error }

func cachedActivity(state HostState) Activity {
	var activity Activity
	if event := state.Command; event != nil {
		activity = Activity{Platform: event.Platform, ShellInstance: event.Instance, Cwd: event.Cwd, Command: event.Command, Replayable: !event.Redacted, Running: state.Complete == nil}
	}
	if event := state.CLI; event != nil {
		// Windows native aliases can be the first reliable observation: cmd
		// has no command hook to provide this identity on their behalf.
		activity.Platform, activity.ShellInstance = event.Platform, event.Instance
		activity.Running = state.Complete == nil || state.Complete.Instance != event.Instance
		activity.CLI, activity.CLIVersion, activity.NativeSessionID, activity.NativeStateFile = event.CLI, event.Version, event.SessionID, event.StateFile
		activity.NativeEvidence = event.NativeEvidence
		activity.ExecutionBoot = event.ExecutionBoot
		activity.Coordination = event.Coordination
		activity.Argv = append([]string(nil), event.Argv...)
		activity.Configuration = event.Configuration.Clone()
		activity.Cwd = event.Cwd
	}
	return activity
}

func checkpointActivity(state HostState, key string) Activity {
	if cli := state.waitingCodexWriterCLI(key, true); cli != nil {
		state.CLI = cli
	}
	if state.WindowsRebootCheckpoint != nil && state.CLI != nil && state.CLI.NativeEvidence == "unavailable" && state.Control != nil && state.Control.Mode == "waiting" {
		if verified := state.rebootCheckpointCLI(key, currentExecutionBoot()); verified != nil {
			state.CLI = verified
		}
	}
	activity := cachedActivity(state)
	activity.waiting = state.Control != nil && state.Control.Mode == "waiting"
	if activity.NativeEvidence == codexWriterExitEvidence && state.CodexWriter != nil {
		activity.codexWriter = &state.CodexWriter.Processes
	}
	if state.Recording && activity.CLI == "claude" && activity.NativeEvidence == "native-hook" &&
		state.ClaudeTurn != nil && state.ClaudeTurn.binds(activity, key) {
		activity.claudeTurn = state.ClaudeTurn
	}
	return activity
}

func preflightAction(state HostState, action RecoveryAction) (preparedAction, error) {
	activity := cachedActivity(state)
	if (action.Kind == NativeCheckpointAction) != (action.Checkpoint != nil) {
		return preparedAction{}, errors.New("named checkpoint recovery requires retained native activity")
	}
	if action.Checkpoint != nil {
		if !action.Confirm || action.Task != nil || action.Context != "" || action.NativeSessionID != "" ||
			!action.Checkpoint.NativeRecoverable() || action.Checkpoint.Platform != runtime.GOOS {
			return preparedAction{}, errors.New("the named checkpoint has no approved native conversation on this host")
		}
		activity = *action.Checkpoint
	}
	if action.NativeSessionID != "" && action.Kind != NativeSelectAction {
		return preparedAction{}, errors.New("native selection requires a versioned explicit recovery action")
	}
	switch action.Kind {
	case "shell":
		if action.Context != "" {
			return preparedAction{}, errors.New("shell recovery does not accept transcript handoff")
		}
		return preparedAction{Kind: "shell"}, nil
	case NativePickerAction:
		if !action.Confirm || action.Context != "" || action.Task != nil || action.NativeSessionID != "" {
			return preparedAction{}, errors.New("opening the native conversation picker requires explicit confirmation")
		}
		args, err := prepareNativeResume(NativeResume{Activity: activity, Picker: true})
		return preparedAction{Kind: "native", Cwd: activity.Cwd, Argv: args, CLI: activity.CLI, Configuration: activity.Configuration.Clone()}, err
	case "native", NativeTaskAction, NativeSelectAction, NativeCheckpointAction:
		if action.Kind == NativeSelectAction {
			if !action.Confirm || action.Task != nil || action.Context != "" || !ValidNativeID(activity.CLI, action.NativeSessionID) {
				return preparedAction{}, errors.New("selecting a native conversation requires an explicit valid selection")
			}
			activity.NativeSessionID, activity.NativeStateFile = action.NativeSessionID, ""
		}
		if action.Context != "" && !action.Confirm {
			return preparedAction{}, errors.New("transcript handoff requires explicit confirmation")
		}
		resume := NativeResume{Activity: activity, Context: action.Context, Task: action.Task.Clone()}
		if action.Task != nil && state.Control != nil {
			resume.WaitingBoot = state.Control.ExecutionBoot
		}
		args, err := prepareNativeResume(resume)
		return preparedAction{Kind: "native", Cwd: activity.Cwd, Argv: args, CLI: activity.CLI, Configuration: activity.Configuration.Clone()}, err
	case "replay":
		if !action.Confirm || !activity.Replayable || activity.Command == "" || action.Context != "" {
			return preparedAction{}, errors.New("command replay requires an unredacted command and explicit confirmation")
		}
		info, err := os.Stat(activity.Cwd)
		if err != nil || !info.IsDir() {
			return preparedAction{}, errors.New("the original command directory is unavailable")
		}
		return preparedAction{Kind: "replay", Cwd: activity.Cwd, Command: activity.Command}, nil
	default:
		return preparedAction{}, errors.New("unknown recovery action")
	}
}

// The dedicated worker is the only execution authority. Its serial accept loop
// can consume one intent, then closes before a child is started. A shell-ready
// frame is never sufficient authority to inject an action into a running TTY.
func serveWaiting(ctx context.Context, listener *net.UnixListener, id, key, instance string, prepare func(HostState, RecoveryAction) (preparedAction, error)) (preparedAction, error) {
	for {
		if err := ctx.Err(); err != nil {
			return preparedAction{}, err
		}
		_ = listener.SetDeadline(time.Now().Add(200 * time.Millisecond))
		connection, err := listener.AcceptUnix()
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				continue
			}
			return preparedAction{}, err
		}
		// Slow/incomplete local clients cannot hold the worker indefinitely.
		deadline := time.Now().Add(20 * time.Second)
		_ = connection.SetDeadline(deadline)
		actionContext, cancelAction := context.WithDeadline(ctx, deadline)
		var request RPCRequest
		var prepared preparedAction
		err = readWorkerRPC(connection, &request)
		if err == nil {
			prepared, err = acceptWaitingActionContext(actionContext, request, id, key, instance, prepare)
		}
		cancelAction()
		response := RPCResponse{Protocol: 1, Outcome: "consumed"}
		if err != nil {
			response.Outcome, response.Error = "rejected", err.Error()
			if request.Action != nil && request.Action.Kind == NativeTaskAction && request.Action.Task != nil {
				response.Retry = refusalRetry(err)
				var refusal stagedRefusal
				if errors.As(err, &refusal) {
					response.RefusalStage = refusal.stage
				}
			}
		}
		// Consumption is already durable. A lost response must never cause replay.
		_ = json.NewEncoder(connection).Encode(response)
		_ = connection.Close()
		if err == nil {
			return prepared, nil
		}
	}
}

func acceptWaitingAction(request RPCRequest, id, key, instance string, prepare func(HostState, RecoveryAction) (preparedAction, error)) (preparedAction, error) {
	return acceptWaitingActionContext(context.Background(), request, id, key, instance, prepare)
}

func acceptWaitingActionContext(ctx context.Context, request RPCRequest, id, key, instance string, prepare func(HostState, RecoveryAction) (preparedAction, error)) (preparedAction, error) {
	if request.Protocol != 1 || request.Operation != "action" || request.SessionID != id || request.Key != key || request.Action == nil {
		return preparedAction{}, errors.New("recovery worker authentication failed")
	}
	action := *request.Action
	action.Task = action.Task.Clone()
	if (action.Kind == NativeTaskAction) != (action.Task != nil) || action.Task != nil && (action.Confirm || action.Context != "") {
		return preparedAction{}, errors.New("invalid task continuation action")
	}
	if !nativeUUID.MatchString(action.ID) || action.Instance != instance {
		return preparedAction{}, errors.New("stale or invalid recovery action")
	}
	state, err := updateHostStateWithDurability(id, key, false, action.Task != nil, nil)
	if err != nil {
		return preparedAction{}, stagedRefusal{err, refusalWaitingState}
	}
	valid := func(state *HostState) error {
		if state.Revision != action.Revision || state.Control == nil || state.Control.Mode != "waiting" || state.Control.Instance != instance {
			return refreshRequired("recovery state changed; refresh the preview before continuing")
		}
		for _, consumed := range state.Consumed {
			if consumed == action.ID {
				return errors.New("this recovery action was already consumed")
			}
		}
		return nil
	}
	if err := valid(&state); err != nil {
		return preparedAction{}, stagedRefusal{err, refusalWaitingState}
	}
	if action.Task != nil && state.Recording && state.CLI != nil && state.CLI.CLI == "claude" {
		err := preflightClaudeTask(id, key, checkpointActivity(state, key), action.Task)
		return preparedAction{}, stagedRefusal{err, refusalNativePreflight}
	}
	if action.Task != nil && state.OpenCodeContinuation != nil && state.OpenCodeContinuation.Mode == "refused" {
		return preparedAction{}, errors.New("the original OpenCode continuation requires manual review")
	}
	if action.Task != nil && state.Recording && state.CLI != nil && state.CLI.CLI == "claude" {
		err := preflightClaudeTask(id, key, checkpointActivity(state, key), action.Task)
		return preparedAction{}, stagedRefusal{err, refusalNativePreflight}
	}
	if _, err := freshAutomaticTask(ctx, state, action, key, false); err != nil {
		return preparedAction{}, stagedRefusal{err, refusalCheckpointObservation}
	}
	preparedState := state
	if action.Task != nil {
		if cli := state.waitingCodexWriterCLI(key, true); cli != nil {
			preparedState.CLI = cli
		}
	}
	if action.Task != nil && state.WindowsRebootCheckpoint != nil {
		if verified := state.rebootCheckpointCLI(key, currentExecutionBoot()); verified != nil {
			preparedState.CLI = verified
		}
	}
	prepared, err := prepare(preparedState, action)
	if err != nil {
		return preparedAction{}, stagedRefusal{err, refusalNativePreflight}
	}
	if action.Task != nil && prepared.Kind != "native" {
		return preparedAction{}, stagedRefusal{errors.New("task continuation must prepare a native action"), refusalNativePreflight}
	}
	// Check the latest policy/worker revision before another journal read.
	current, err := updateHostState(id, key, false, nil)
	if err != nil {
		return preparedAction{}, stagedRefusal{err, refusalWaitingState}
	}
	if err := valid(&current); err != nil {
		return preparedAction{}, stagedRefusal{err, refusalWaitingState}
	}
	fresh, err := freshAutomaticTask(ctx, current, action, key, true)
	if err != nil {
		return preparedAction{}, stagedRefusal{err, refusalCheckpointPublication}
	}
	_, err = updateHostStateWithDurability(id, key, false, action.Task != nil, func(state *HostState) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := valid(state); err != nil {
			return err
		}
		if action.Kind == "native" && prepared.Kind == "native" && prepared.CLI == "codex" {
			if err := repairCodexWriterPackage(ctx, *state, key, prepared); err != nil {
				return err
			}
		}
		if fresh != nil {
			activity := cachedActivity(*state)
			if activity.NativeEvidence == "native-selection" {
				if err := claimSharedCodexRecovery(ctx, activity, *state.Control, fresh); err != nil {
					return err
				}
			}
			state.Task = sealTaskCheckpoint(fresh, key)
			state.TaskCheckpoint, state.TaskHistory = state.Task.Clone(), state.Task.Clone()
		}
		state.NativeRecoveryFailure = ""
		state.Consumed = append(state.Consumed, action.ID)
		if len(state.Consumed) > 64 {
			state.Consumed = state.Consumed[len(state.Consumed)-64:]
		}
		state.Control = &Event{Kind: "control", Platform: runtime.GOOS, Mode: "consumed", Instance: instance}
		state.OpenCodeContinuation = nil
		if fresh != nil && fresh.NativeOpenCode != nil {
			state.OpenCodeContinuation = &Event{Kind: OpenCodeContinuationEvent, Instance: action.ID, Mode: "claimed"}
		}
		if prepared.Kind == "replay" {
			state.Replay = &ReplayIntent{Instance: instance, Cwd: prepared.Cwd, Command: prepared.Command}
		}
		if prepared.Kind == "shell" {
			state.Complete = &Event{Kind: "complete", Instance: cachedActivity(*state).ShellInstance}
		}
		return nil
	})
	if err != nil {
		return prepared, stagedRefusal{err, refusalIntentPublication}
	}
	if fresh != nil && fresh.NativeOpenCode != nil {
		prepared.OpenCode = &openCodeContinuation{activity: cachedActivity(current), checkpoint: fresh, actionID: action.ID, outcome: "refused"}
	}
	prepared.ID = action.ID
	return prepared, nil
}

// ReadReplay consumes the approved command before returning any bytes. Only the
// startup shell which owns this waiting worker can evaluate it, before readline
// or an application accepts terminal input. A lost response is not retried.
func ReadReplay() (string, error) {
	id, key, instance := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY"), os.Getenv("WEBMUX_RECOVERY_INSTANCE")
	var intent *ReplayIntent
	_, err := updateHostState(id, key, false, func(state *HostState) error {
		if state.Replay == nil || state.Replay.Instance != instance || state.Control == nil || state.Control.Mode != "consumed" || state.Control.Instance != instance {
			return errors.New("no approved command belongs to this startup shell")
		}
		intent, state.Replay = state.Replay, nil
		return nil
	})
	if err != nil {
		return "", err
	}
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }
	return "cd -- " + quote(intent.Cwd) + " && { \"$WEBMUX_RECOVERY_HELPER\" --recovery-event command \"$PWD\" " + quote(intent.Command) + "; eval " + quote(intent.Command) + "; }", nil
}

type ExitStatusError int

func (e ExitStatusError) Error() string { return "recovery helper exited" }
func (e ExitStatusError) ExitCode() int { return int(e) }

// ShellWait is appended after user profiles and before capture hooks/readline.
// It never turns terminal output or arbitrary OSC packets into shell commands.
func ShellWait() string {
	return `
if [ "${WEBMUX_RECOVERY_WAIT:-}" = 1 ]; then
  unset WEBMUX_RECOVERY_WAIT
  "$WEBMUX_RECOVERY_HELPER" --recovery-wait
  _webmux_wait_status=$?
  if [ "$_webmux_wait_status" = 10 ]; then
    if _webmux_approved_replay=$("$WEBMUX_RECOVERY_HELPER" --recovery-read-command); then
      eval "$_webmux_approved_replay"
    fi
    unset _webmux_approved_replay
  elif [ "$_webmux_wait_status" != 0 ]; then
    printf '\nWebMux recovery worker stopped; previous logs remain available.\n' >&2
  fi
  unset _webmux_wait_status
fi
`
}

// Read outside the cache lock. A final cache revision CAS below refuses policy,
// worker or association changes during this observation and native preflight.
func freshAutomaticTask(ctx context.Context, state HostState, action RecoveryAction, key string, publish bool) (*TaskCheckpoint, error) {
	if action.Task == nil {
		return nil, nil
	}
	activity := checkpointActivity(state, key)
	proof := action.Task
	if !state.Recording || proof.Validate() != nil || !authenticTaskCheckpoint(proof, key) || !proof.AllowsAutomaticNativeOnHost(&activity, state.Control) {
		return nil, errors.New("unfinished task continuation evidence is unavailable")
	}
	fresh := inspectNativeTask(ctx, activity, proof, publish)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !fresh.AllowsAutomaticNativeOnHost(&activity, state.Control) || fresh.TaskID != proof.TaskID || fresh.Scope != proof.Scope || fresh.SourceFile != proof.SourceFile || fresh.BoundaryOffset != proof.BoundaryOffset || fresh.Sequence != proof.Sequence {
		if fresh.Status != "unknown" {
			return nil, refreshRequired("native task changed or is no longer unfinished; refresh recovery")
		}
		return nil, errors.New("native task evidence is unavailable; recover manually")
	}
	if !reflect.DeepEqual(fresh.NativeGoal, proof.NativeGoal) {
		return nil, refreshRequired("native goal revision changed; refresh recovery")
	}
	return fresh, nil
}
