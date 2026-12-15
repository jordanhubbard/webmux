package session

import (
	"context"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

// ReviewLocalStop resolves Linux scope ownership only when the owner opens a
// review. Listing terminals does not perform execution-host RPCs.
func (b *Broker) ReviewLocalStop(ctx context.Context, value Session) Session {
	if b.linuxLocalRPC == nil || !ordinaryLocal(value) || value.LocalOwnerManaged || value.LocalStop != nil {
		return value
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	preview := b.linuxLocalRPC(ctx, recovery.RPCRequest{Protocol: 1, SessionID: value.ID, Key: value.RecoveryKey, Operation: "local-stop-preview"})
	value.LocalLifecycle = &LocalLifecycle{Contract: "webmux-local-provider-lifecycle/v1", State: "unavailable"}
	if preview.Error == "" && len(preview.LocalStopSelection) == 64 {
		value.LocalLifecycle.State = "running"
		value.LocalLifecycle.Selection = preview.LocalStopSelection
	}
	return value
}

func (b *Broker) stopLinuxLocal(ctx context.Context, owner, id string, request LocalStopRequest) (LocalStopResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return LocalStopResult{}, ErrClosed
	}
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return LocalStopResult{}, err
	}
	if !ordinaryLocal(e.value) || e.value.LocalOwnerManaged || e.launchDone != nil {
		return LocalStopResult{}, ErrRecoveryConflict
	}
	intent := e.value.LocalStop
	dispatch := false
	if intent == nil {
		if request.Mode != "stop" {
			return LocalStopResult{}, ErrRecoveryConflict
		}
		value, generation := e.value.clone(), e.generation
		b.mu.Unlock()
		preview := b.ReviewLocalStop(ctx, value)
		b.mu.Lock()
		if b.closed || b.entries[id] != e || e.generation != generation || e.launchDone != nil ||
			e.value.LocalStop != nil || preview.LocalLifecycle == nil || preview.LocalLifecycle.Selection != request.Selection {
			return LocalStopResult{}, ErrRecoveryConflict
		}
		old := e.value
		intent = &LocalStopIntent{ID: request.ID, Outcome: "requested", LinuxSelection: request.Selection}
		e.value.LocalStop = intent
		e.value.Persistent = false
		if err := b.persistLocked(); err != nil {
			e.value = old
			return LocalStopResult{}, err
		}
		if e.run != nil {
			e.run.stop()
		}
		dispatch = true
	} else {
		if intent.ID != request.ID || intent.LinuxSelection != request.Selection {
			return LocalStopResult{}, ErrRecoveryConflict
		}
		if intent.Outcome == "stopped" {
			return LocalStopResult{Outcome: "stopped", Session: e.value.clone()}, nil
		}
		// The execution host rechecks the original selection before a first
		// dispatch and treats repeats of a saved operation as inspection.
		dispatch = request.Mode == "continue" && intent.Outcome == "uncertain"
	}
	if e.localStopBusy {
		return LocalStopResult{Outcome: "uncertain", Message: "The original stop is still being checked.", Session: e.value.clone()}, nil
	}
	e.localStopBusy = true
	key := e.value.RecoveryKey
	operation := "local-stop-inspect"
	if dispatch {
		operation = "local-stop"
		if request.Mode == "continue" {
			operation = "local-stop-continue"
		}
	}
	b.mu.Unlock()
	response := b.linuxLocalRPC(ctx, recovery.RPCRequest{Protocol: 1, Operation: operation, SessionID: id, Key: key,
		Action: &recovery.RecoveryAction{ID: request.ID, Instance: request.Selection, Kind: "stop", Confirm: dispatch}})
	b.mu.Lock()
	e.localStopBusy = false
	if b.entries[id] != e || e.value.LocalStop != intent {
		return LocalStopResult{}, ErrRecoveryConflict
	}
	previous := intent.Outcome
	intent.Outcome = "uncertain"
	message := "The original stop is not confirmed. Inspect it before continuing."
	if response.Error == "" && response.Outcome == "stopped" {
		intent.Outcome, message = "stopped", ""
	}
	if err := b.persistLocked(); err != nil {
		intent.Outcome = previous
		return LocalStopResult{}, err
	}
	return LocalStopResult{Outcome: intent.Outcome, Message: message, Session: e.value.clone()}, nil
}
