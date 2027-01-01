package session

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/config"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

type recoveryController interface {
	RecoveryRPC(context.Context, recovery.RPCRequest) recovery.RPCResponse
}

var ErrRecoveryConflict = errors.New("recovery state changed; refresh the preview before continuing")

// ErrRecoveryPreviewStale identifies a stale broker revision on the original
// waiting worker. The action was refused before recording or dispatch.
var ErrRecoveryPreviewStale = fmt.Errorf("%w: broker revision changed", ErrRecoveryConflict)

func recoveryIntentUnresolved(state *recovery.State) bool {
	return state != nil && state.Intent != nil &&
		(state.Intent.Outcome == "requested" || state.Intent.Outcome == "uncertain")
}

func (b *Broker) startRecoveryPollingLocked(e *entry, r *run) {
	if b.closed || r.recoveryPolling || e.value.Transport == "exec" || e.value.Agent() || e.value.HasSavedFields() {
		return
	}
	if _, ok := r.process.(recoveryController); !ok {
		return
	}
	r.recoveryPolling = true
	b.workers.Add(1)
	go func() {
		defer b.workers.Done()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			b.syncRecovery(e, r)
			select {
			case <-r.stopped:
				return
			case <-ticker.C:
			}
		}
	}()
}

func (b *Broker) syncRecovery(e *entry, r *run) {
	e.logOperation.Lock()
	b.mu.Lock()
	if b.closed || b.entries[e.value.ID] != e || e.run != r {
		b.mu.Unlock()
		e.logOperation.Unlock()
		return
	}
	controller, ok := r.process.(recoveryController)
	if !ok {
		b.mu.Unlock()
		e.logOperation.Unlock()
		return
	}
	recording := r.log.active()
	browserAck := e.value.LastBrowserAck
	var receiptFor *recovery.ActionReceiptQuery
	// OpenCode reports delivery separately from consumption of the host action.
	if state := e.value.Recovery; recoveryIntentUnresolved(state) && !hasOpenCodeRecoveryIntent(state) && state.Intent.WorkerInstance != "" {
		receiptFor = &recovery.ActionReceiptQuery{ID: state.Intent.ID, Instance: state.Intent.WorkerInstance}
	}
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	response := controller.RecoveryRPC(ctx, recovery.RPCRequest{
		Operation: "policy", Recording: &recording, BrowserAck: browserAck,
		ReceiptFor:   receiptFor,
		TaskEvidence: true, OpenCodeTaskEvidence: true, ClaudeTaskEvidence: true, ClaudePendingEvidence: true,
		ExecutionBootEvidence: true, WindowsRebootEvidence: true, CodexWriterExitEvidence: true,
		OpenCodeBootEvidence: true, OpenCodeRecoveryEvidence: true,
	})
	cancel()
	b.mu.Lock()
	var automatic *RecoveryRequest
	owner, id := e.value.Owner, e.value.ID
	if !b.closed && b.entries[id] == e && e.run == r {
		if response.Error != "" {
			r.recoveryReady = false
			r.recoveryError = response.Error
		} else {
			r.recoveryError = ""
			b.applyRecoverySnapshotLocked(e, r, response)
			state, control := e.value.Recovery, r.recoveryControl
			// Startup, opt-in auto-resume and an unclean death share one task-bound continuation.
			// A waiting shell is the recovery prompt, not a live coding CLI.
			// An active provider is left untouched. An uncertain or in-flight
			// intent is not submitted again; a later death can resume once more.
			optIn := state != nil && state.AutoResume
			// CLI liveness and a clean/unclean marker cannot establish unfinished
			// work. Missing, completed, paused and unknown task evidence stays manual.
			resumable := state != nil && !state.ManualRebind && state.Task.AllowsAutomaticNativeOnHost(state.Activity, control) && !e.value.automaticCheckpointDiscarded()
			refresh := r.sameTaskRefresh(state, control, recording && response.Recording)
			waiting := control != nil && control.Mode == "waiting" && (r.autoAttempted != control.Instance || refresh)
			intentOpen := state != nil && !recoveryIntentUnresolved(state)
			if hasOpenCodeRecoveryIntent(state) &&
				(state.Disposition == "manual-review" || state.Disposition == "execution-uncertain") {
				intentOpen = false
			}
			if r.recoveryError == "" && recording && response.Recording && resumable && waiting && intentOpen && (optIn || b.uncleanExit || r.startupTaskRecovery || refresh) {
				r.autoAttempted = control.Instance
				r.autoRefresh = nil
				if actionID, err := uuid(); err == nil {
					automatic = &RecoveryRequest{ID: actionID, Revision: state.Revision, HostRevision: r.recoveryRevision, Instance: control.Instance, Kind: "native", automaticTask: state.Task.Clone()}
				}
			}
			// Consume startup admission at the first authenticated settled observation.
			// It must not turn a later, unrelated task into a delayed startup action.
			if r.recoveryError == "" && (control != nil && (control.Mode == "waiting" || control.Ready) || state != nil && state.Disposition == "reattached") {
				if r.startupTaskRecovery {
					status := "missing"
					reason := ""
					if state != nil && state.Task != nil {
						status = "invalid"
						if state.Task.Validate() == nil {
							status = state.Task.Status
							reason = state.Task.DiagnosticReason()
						}
					}
					b.logger.Info("automatic startup recovery evaluated",
						"session_id", id, "checkpoint_status", status, "checkpoint_reason", reason, "checkpoint_eligible", resumable,
						"recording", recording && response.Recording, "waiting_worker_available", waiting,
						"intent_available", intentOpen, "reattached", state != nil && state.Disposition == "reattached",
						"request_prepared", automatic != nil)
				}
				r.startupTaskRecovery = false
			}
		}
	}
	if automatic != nil && b.uncleanExit {
		b.logger.Info("prepared native recovery request after unclean exit", "session_id", id)
	}
	b.mu.Unlock()
	e.logOperation.Unlock()
	if automatic != nil {
		_, _ = b.Recover(owner, id, *automatic)
	}
}

func (b *Broker) applyRecoverySnapshotLocked(e *entry, r *run, response recovery.RPCResponse) {
	for _, event := range response.Events {
		if !recovery.Verify(event, e.value.RecoveryKey) {
			r.recoveryReady = false
			r.recoveryError = "The execution host returned unauthenticated recovery evidence."
			return
		}
	}
	receipt := response.ActionReceipt
	if receipt != nil && !recovery.Verify(*receipt, e.value.RecoveryKey) {
		r.recoveryReady = false
		r.recoveryError = "The execution host returned an unauthenticated recovery receipt."
		return
	}
	var command, native, complete, shell, provider, control, task, continuation *recovery.Event
	var nativeFailureID string
	for _, event := range response.Events {
		copy := event
		switch event.Kind {
		case "command":
			command = &copy
		case "cli":
			native = &copy
		case "complete":
			complete = &copy
		case "shell":
			shell = &copy
		case "provider":
			provider = &copy
		case "control":
			if event.Mode == recovery.NativeRecoveryFailedControl {
				nativeFailureID = event.Instance
			} else {
				control = &copy
			}
		case "task":
			task = &copy
		case recovery.OpenCodeContinuationEvent:
			continuation = &copy
		}
	}
	// A terminal hint can arrive after the last host poll. Even an unchanged
	// host revision reaffirms only the control observation in this response.
	b.setRecoveryControlLocked(e, r, control)
	r.recoveryReady = true
	e.shellReady = control != nil && control.Ready && control.Mode != "waiting"
	if control != nil {
		e.shellHelper, e.shellPlatform = control.Helper, control.Platform
	}
	b.applyBrowserControlLocked(e, r, response.BrowserRequest, response.BrowserObservedAt)
	state := e.value.Recovery
	acknowledged := receipt != nil && receipt.Kind == "control" && receipt.Mode == recovery.ActionConsumedControl &&
		response.Revision >= r.recoveryRevision && recoveryIntentUnresolved(state) && !hasOpenCodeRecoveryIntent(state) && state.Intent.WorkerInstance != "" &&
		receipt.SessionID == state.Intent.ID && receipt.Instance == state.Intent.WorkerInstance &&
		control != nil && control.Instance == receipt.Instance && (control.Mode == "consumed" || control.Mode == "active")
	if response.Revision == r.recoveryRevision && !acknowledged {
		return
	}
	r.recoveryRevision = response.Revision
	if r.restarting.Load() && control != nil && control.Instance != "" && control.Instance != "restart-pending" && control.Instance != r.restartOldInstance {
		r.restarting.Store(false)
		b.broadcastLocked(e, Event{"type": "input_target", "session_id": e.value.ID, "input_target": inputTarget(r.inputNonce, r.inputEpoch.Load())})
	}
	if provider != nil {
		r.recoveryWarning = provider.Warning
	}
	if provider != nil && e.shellHelper == "" {
		e.shellHelper, e.shellPlatform = provider.Helper, provider.Platform
	}
	if shell != nil {
		e.shellInstance = shell.Instance
	}
	if e.value.Recovery == nil {
		e.value.Recovery = &recovery.State{Version: 1}
	}
	state = e.value.Recovery
	previous := state.Clone()
	if acknowledged {
		state.Intent.Outcome = "consumed"
	}
	state.Task = nil
	if task != nil && task.Task != nil {
		state.Task = task.Task.Clone()
	}
	if command != nil || native != nil {
		a := &recovery.Activity{Running: true, ObservedAt: now()}
		if command != nil {
			a.Platform, a.ShellInstance, a.Cwd = command.Platform, command.Instance, command.Cwd
			a.Command, a.Replayable = recovery.SafeCommand(command.Command)
			a.Replayable = a.Replayable && !command.Redacted
			a.Source = "shell-integration"
		}
		if native != nil {
			a.CLI, a.CLIVersion, a.NativeSessionID, a.NativeStateFile = native.CLI, native.Version, native.SessionID, native.StateFile
			a.Coordination = native.Coordination
			a.NativeEvidence = native.NativeEvidence
			a.ExecutionBoot = native.ExecutionBoot
			a.Configuration = native.Configuration.Clone()
			a.Cwd, a.ShellInstance, a.Platform = native.Cwd, native.Instance, native.Platform
			a.Argv, a.Source = append([]string(nil), native.Argv...), "cli-native-state"
		}
		if complete != nil && complete.Instance == a.ShellInstance {
			a.Running = false
		}
		if state.Activity != nil {
			observed := a.ObservedAt
			a.ObservedAt = state.Activity.ObservedAt
			if !reflect.DeepEqual(a, state.Activity) {
				a.ObservedAt = observed
			}
		}
		state.Activity = a
	}
	if state.Task != nil && (state.Activity == nil || state.Task.Provider != state.Activity.CLI || state.Task.NativeSessionID != state.Activity.NativeSessionID) {
		state.Task = nil
	}
	if state.Task == nil && state.Activity != nil && state.Activity.CLI != "" {
		state.Task = &recovery.TaskCheckpoint{Provider: state.Activity.CLI, NativeSessionID: state.Activity.NativeSessionID,
			Status: "unknown", Reason: "provider-task-evidence-unavailable"}
	}
	if control != nil && control.Mode == "waiting" {
		state.Pending = true
		if state.Disposition != "execution-uncertain" && state.Disposition != "requested" {
			state.Disposition = "waiting"
		}
		e.shellReady = false
		b.restoreRecoveryHistoryLocked(e, r)
	} else if control != nil && control.Mode == "consumed" {
		state.Pending, state.Disposition = false, "continuing"
	} else if provider != nil && provider.Survived {
		state.Pending, state.Disposition = false, "reattached"
	} else if control != nil && control.Mode == "active" && control.Ready && state.Pending &&
		state.Disposition == "waiting" && state.Intent == nil && previous.Task == nil && state.Task == nil &&
		(previous.Activity == nil || previous.Activity.CLI == "") {
		// A host-side shell reopen may finish without a controller intent.
		state.Pending, state.Disposition = false, "reattached"
	}
	if state.Activity != nil && control != nil && state.Activity.ShellInstance == control.Instance && control.Mode == "consumed" {
		state.Disposition = "resumed"
	}
	if control != nil && control.Mode == "active" && state.Intent != nil && state.Intent.Outcome == "consumed" {
		state.Pending, state.Disposition = false, "resumed"
	}
	if control != nil && control.Mode != "waiting" && state.Intent != nil && state.Intent.Kind == "native-picker" && state.Intent.Outcome == "consumed" && (state.Activity == nil || state.Activity.NativeSessionID == "") {
		state.Pending, state.Disposition = false, "native-selection"
	}
	if hasOpenCodeRecoveryIntent(state) {
		if continuation != nil && continuation.Instance == state.Intent.ID {
			state.Intent.Outcome = "consumed"
			switch continuation.Mode {
			case "refused":
				state.Pending = control != nil && control.Mode == "waiting"
				state.Disposition = "manual-review"
			case "confirmed":
				state.Pending, state.Disposition = false, "resumed"
			case "uncertain":
				state.Pending, state.Disposition = false, "execution-uncertain"
			case "claimed":
				if control != nil && control.Mode == "consumed" {
					state.Pending, state.Disposition = false, "continuing"
				} else {
					state.Pending, state.Disposition = false, "execution-uncertain"
				}
			}
		} else if (state.Intent.Outcome == "consumed" || state.Intent.Outcome == "uncertain") && control != nil && control.Mode != "consumed" {
			// A legacy helper or lost outcome cannot establish delivery.
			state.Pending, state.Disposition = false, "execution-uncertain"
		}
	}
	if nativeFailureID != "" && state.Intent != nil && state.Intent.ID == nativeFailureID && state.Intent.Outcome == "consumed" {
		state.Disposition = recovery.NativeRecoveryFailedControl
		if state.Activity != nil {
			state.Activity.Running = false
		}
	}
	if reflect.DeepEqual(previous, state) {
		return
	}
	state.Revision++
	if err := b.persistLocked(); err != nil {
		b.logger.Warn("save host recovery snapshot", "error", err)
		if acknowledged {
			// Keep the unresolved fence until the controller can commit its receipt.
			e.value.Recovery = previous
			return
		}
	}
	event := Event{"type": "recovery_status", "session_id": e.value.ID, "recovery": state.Clone()}
	if state.Disposition == recovery.NativeRecoveryFailedControl && previous.Disposition != state.Disposition {
		event["message"] = nativeRecoveryFailedMessage
	}
	b.broadcastLocked(e, event)
}

func hasOpenCodeRecoveryIntent(state *recovery.State) bool {
	return state != nil && state.Intent != nil && state.Intent.Kind == recovery.OpenCodeContinuationEvent
}

type RecoveryRequest struct {
	NativeSessionID string `json:"native_session_id,omitempty"`
	// Only the broker sets this; HTTP JSON cannot supply automatic task authority.
	automaticTask *recovery.TaskCheckpoint
	checkpointID  string
	Inspect       bool   `json:"inspect,omitempty"`
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Revision      uint64 `json:"revision"`
	HostRevision  uint64 `json:"host_revision"`
	Instance      string `json:"instance"`
	Confirm       bool   `json:"confirm"`
	Context       string `json:"context,omitempty"`
}

type RecoveryResult struct {
	Outcome string `json:"outcome"`
	Code    string `json:"code,omitempty"`
}

func (b *Broker) Recover(owner, id string, input RecoveryRequest) (RecoveryResult, error) {
	if input.Kind == "restart" {
		return b.restartTerminal(owner, id, input)
	}
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	b.mu.Unlock()
	if err != nil {
		return RecoveryResult{}, err
	}
	e.logOperation.Lock()
	defer e.logOperation.Unlock()
	b.mu.Lock()
	if b.closed || b.entries[id] != e || e.run == nil {
		b.mu.Unlock()
		return RecoveryResult{}, ErrClosed
	}
	if e.value.LocalStop != nil {
		b.mu.Unlock()
		return RecoveryResult{}, ErrLocalStopRequired
	}
	r := e.run
	controller, ok := r.process.(recoveryController)
	if !ok || e.value.HasSavedFields() || e.value.Agent() || e.value.Transport == "exec" {
		b.mu.Unlock()
		return RecoveryResult{}, &config.ValidationError{Message: "This session's lifecycle manager owns recovery."}
	}
	if !regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`).MatchString(input.ID) || len(input.Context) > 16<<10 {
		b.mu.Unlock()
		return RecoveryResult{}, &config.ValidationError{Message: "Invalid recovery action or oversized context."}
	}
	if input.Inspect || input.Kind != "native" && input.Kind != "native-picker" && input.Kind != "shell" && input.Kind != "replay" || (input.Kind == "replay" || input.Kind == "native-picker") && !input.Confirm || input.Context != "" && (!input.Confirm || input.Kind != "native") || input.NativeSessionID != "" && (input.Kind != "native" || !input.Confirm || input.Context != "") {
		b.mu.Unlock()
		return RecoveryResult{}, &config.ValidationError{Message: "Command replay and transcript handoff require explicit approval."}
	}
	state := e.value.Recovery
	if input.Kind == "replay" && state != nil && state.ManualRebind {
		b.mu.Unlock()
		return RecoveryResult{}, &config.ValidationError{Message: "A restored inventory entry can reopen its native conversation or shell."}
	}
	if input.NativeSessionID != "" && (state == nil || state.Activity == nil || !recovery.ValidNativeID(state.Activity.CLI, input.NativeSessionID)) {
		b.mu.Unlock()
		return RecoveryResult{}, &config.ValidationError{Message: "Invalid native conversation selection."}
	}

	data, _ := json.Marshal(input)
	if input.automaticTask != nil {
		data, _ = json.Marshal(struct {
			Request RecoveryRequest          `json:"request"`
			Task    *recovery.TaskCheckpoint `json:"task"`
		}{input, input.automaticTask})
	}
	if input.checkpointID != "" {
		data, _ = json.Marshal(struct {
			Request    RecoveryRequest `json:"request"`
			Checkpoint string          `json:"checkpoint"`
		}{input, input.checkpointID})
	}
	digest := sha256.Sum256(data)
	hash := fmt.Sprintf("%x", digest)
	retry := state != nil && state.Intent != nil && state.Intent.ID == input.ID
	if retry {
		if state.Intent.Hash != hash {
			b.mu.Unlock()
			return RecoveryResult{}, ErrRecoveryConflict
		}
		if state.Intent.Outcome == "consumed" {
			b.mu.Unlock()
			return RecoveryResult{Outcome: "consumed"}, nil
		}
	} else if recoveryIntentUnresolved(state) {
		b.mu.Unlock()
		return RecoveryResult{}, ErrRecoveryConflict
	}
	// A consumed request is readable even after the user deletes or replaces
	// its checkpoint. A request that could still dispatch needs a valid target.
	var checkpoint *recovery.Activity
	if input.checkpointID != "" {
		var allowed bool
		checkpoint, allowed = e.value.checkpointTarget(input.checkpointID)
		if !allowed {
			b.mu.Unlock()
			return RecoveryResult{}, ErrRecoveryConflict
		}
	}
	if input.automaticTask != nil && (state == nil || state.ManualRebind || input.Kind != "native" || input.Confirm || input.Context != "" || input.NativeSessionID != "" ||
		e.value.automaticCheckpointDiscarded() || !reflect.DeepEqual(input.automaticTask, state.Task) || !input.automaticTask.AllowsAutomaticNativeOnHost(state.Activity, r.recoveryControl)) {
		b.mu.Unlock()
		return RecoveryResult{}, ErrRecoveryConflict
	}
	if !retry && (!r.recoveryReady || state == nil || r.recoveryRevision != input.HostRevision || r.recoveryControl == nil || r.recoveryControl.Mode != "waiting" || r.recoveryControl.Instance != input.Instance) {
		b.mu.Unlock()
		return RecoveryResult{}, ErrRecoveryConflict
	}
	if !retry && state.Revision != input.Revision {
		b.mu.Unlock()
		return RecoveryResult{}, ErrRecoveryPreviewStale
	}
	if state == nil {
		b.mu.Unlock()
		return RecoveryResult{}, ErrRecoveryConflict
	}
	var refreshSubject recovery.Activity
	if input.automaticTask != nil {
		refreshSubject = automaticSubject(state.Activity)
	}
	previous := state.Clone()
	intentKind := ""
	if input.Kind == "native-picker" {
		intentKind = input.Kind
	}
	if input.automaticTask != nil && input.automaticTask.Provider == "opencode" {
		intentKind = recovery.OpenCodeContinuationEvent
	}
	state.Intent = &recovery.Intent{ID: input.ID, Hash: hash, Outcome: "requested", Kind: intentKind, WorkerInstance: input.Instance}
	state.Disposition = "requested"
	state.Revision++
	if err := b.persistLocked(); err != nil {
		e.value.Recovery = previous
		b.mu.Unlock()
		return RecoveryResult{}, err
	}
	if !retry {
		// A viewer may have joined the waiting pane while the preview was open.
		// Its token must not survive admission of a replacement shell or CLI.
		b.invalidateInputTargetLocked(e, r)
	}
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	kind := input.Kind
	if kind == "native-picker" {
		kind = recovery.NativePickerAction
	} else if input.NativeSessionID != "" {
		kind = recovery.NativeSelectAction
	}
	if input.automaticTask != nil {
		kind = recovery.NativeTaskAction
	}
	if checkpoint != nil {
		kind = recovery.NativeCheckpointAction
	}
	response := controller.RecoveryRPC(ctx, recovery.RPCRequest{Operation: "action", Action: &recovery.RecoveryAction{
		ID: input.ID, Instance: input.Instance, Revision: input.HostRevision, Kind: kind,
		Confirm: input.Confirm, Context: input.Context, NativeSessionID: input.NativeSessionID,
		Task: input.automaticTask.Clone(), Checkpoint: checkpoint,
	}})
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.entries[id] != e || e.run != r {
		return RecoveryResult{}, ErrClosed
	}
	state = e.value.Recovery
	if state == nil || state.Intent == nil || state.Intent.ID != input.ID || state.Intent.Hash != hash {
		return RecoveryResult{}, ErrRecoveryConflict
	}
	if response.Error != "" {
		outcome := response.Outcome
		if outcome != "rejected" {
			outcome = "uncertain"
		}
		state.Intent.Outcome = outcome
		if outcome == "uncertain" {
			state.Disposition = "execution-uncertain"
		} else {
			state.Disposition = "waiting"
		}
		state.Revision++
		if err := b.persistLocked(); err != nil {
			return RecoveryResult{}, err
		}
		if input.automaticTask != nil && outcome == "rejected" {
			refreshRequested := response.Retry == recovery.RefreshSameTask
			b.logger.Info("automatic recovery action rejected", "session_id", id,
				"stage", response.AutomaticRefusalStage(), "refresh_requested", refreshRequested)
			if refreshRequested && state.Intent.ID == input.ID && r.autoAttempted == input.Instance {
				r.autoRefresh = &automaticRefresh{intent: input.ID, instance: input.Instance, hostRevision: input.HostRevision, task: input.automaticTask.Clone(), activity: refreshSubject}
			}
		}
		return RecoveryResult{}, &config.ValidationError{Message: response.Error}
	}
	if response.Outcome != "consumed" {
		state.Intent.Outcome = "uncertain"
		state.Disposition = "execution-uncertain"
		state.Revision++
		_ = b.persistLocked()
		return RecoveryResult{}, ErrRecoveryConflict
	}
	state.Intent.Outcome = "consumed"
	state.Pending, state.Disposition = false, "continuing"
	state.Revision++
	if r.recoveryControl != nil {
		copy := *r.recoveryControl
		copy.Mode = "consumed"
		b.setRecoveryControlLocked(e, r, &copy)
	}
	if err := b.persistLocked(); err != nil {
		return RecoveryResult{}, err
	}
	return RecoveryResult{Outcome: "consumed"}, nil
}

func (b *Broker) SetAutoRecovery(owner, id string, enabled bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return err
	}
	if enabled && (e.value.Agent() || e.value.HasSavedFields() || e.value.Transport == "exec") {
		return &config.ValidationError{Message: "This session's lifecycle manager owns recovery."}
	}
	previous := e.value.Recovery.Clone()
	if e.value.Recovery == nil {
		e.value.Recovery = &recovery.State{Version: 1}
	}
	e.value.Recovery.AutoResume = enabled
	if enabled {
		e.value.Recovery.ManualRebind = false
	}
	e.value.Recovery.Revision++
	if err := b.persistLocked(); err != nil {
		e.value.Recovery = previous
		return err
	}
	return nil
}
