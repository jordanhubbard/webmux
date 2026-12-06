package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

var ErrCoordinatorTaskEvidence = errors.New("current authenticated native task evidence is unavailable; observation only")

// CoordinatorTaskEvidence contains identity and task boundaries, not prompts,
// provider credentials, arbitrary commands or permission to restart a worker.
type CoordinatorTaskEvidence struct {
	Session           Session
	NativeIncarnation string
	Runtime           string
	NativeSession     string
	NativeTask        string
	NativeRevision    string
	State             string
}

// ObserveCoordinatorTask performs a fresh authenticated read through the current
// provider. It does not enable logging, change recovery policy or run a CLI.
func (b *Broker) ObserveCoordinatorTask(ctx context.Context, owner, id string) (CoordinatorTaskEvidence, error) {
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		b.mu.Unlock()
		return CoordinatorTaskEvidence{}, err
	}
	r, generation := e.run, e.generation
	if r == nil || e.value.State != "connected" {
		b.mu.Unlock()
		return CoordinatorTaskEvidence{}, ErrCoordinatorTaskEvidence
	}
	controller, ok := r.process.(recoveryController)
	key := e.value.RecoveryKey
	b.mu.Unlock()
	if !ok || key == "" {
		return CoordinatorTaskEvidence{}, ErrCoordinatorTaskEvidence
	}
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	response := controller.RecoveryRPC(ctx, recovery.RPCRequest{Operation: "snapshot", TaskEvidence: true})
	if response.Error != "" || ctx.Err() != nil {
		return CoordinatorTaskEvidence{}, ErrCoordinatorTaskEvidence
	}
	var native, task, complete *recovery.Event
	for _, event := range response.Events {
		if !recovery.Verify(event, key) || event.Validate() != nil {
			return CoordinatorTaskEvidence{}, ErrCoordinatorTaskEvidence
		}
		value := event
		switch event.Kind {
		case "cli":
			native = &value
		case "task":
			task = &value
		case "complete":
			complete = &value
		}
	}
	if native == nil || native.NativeEvidence != "process-state" || task == nil || task.Task == nil || task.Task.Validate() != nil || task.Task.Status == "unknown" || native.CLI != task.Task.Provider || native.SessionID != task.Task.NativeSessionID || complete != nil && complete.Instance == native.Instance {
		return CoordinatorTaskEvidence{}, ErrCoordinatorTaskEvidence
	}
	checkpoint := task.Task
	nativeTask := checkpoint.TaskID
	// Journal byte counts/digests change during work. Bind the original native
	// task boundary, not a repaint or every subsequent tool output byte.
	boundary := []any{native.CLI, native.SessionID, checkpoint.TaskID, checkpoint.Scope, checkpoint.Sequence, checkpoint.BoundaryOffset}
	if goal := checkpoint.NativeGoal; goal != nil {
		boundary = []any{native.CLI, native.SessionID, "goal", goal.ID, goal.CreatedAt}
		nativeTask = goal.ID
	}
	raw, _ := json.Marshal(boundary)
	sum := sha256.Sum256(raw)
	b.mu.Lock()
	defer b.mu.Unlock()
	current, err := b.ownedLocked(owner, id)
	if err != nil || current != e || current.run != r || current.generation != generation || current.value.RecoveryKey != key || current.value.State != "connected" {
		return CoordinatorTaskEvidence{}, ErrRecoveryConflict
	}
	snapshot := current.value.clone()
	snapshot.CoordinationActivity = &CoordinationObservation{Directory: native.Cwd, CLI: native.CLI, Version: native.Version}
	worker := sha256.Sum256([]byte(key + "\x00" + native.Instance))
	return CoordinatorTaskEvidence{Session: snapshot, NativeIncarnation: hex.EncodeToString(worker[:]), Runtime: native.CLI, NativeSession: native.SessionID, NativeTask: nativeTask, NativeRevision: hex.EncodeToString(sum[:]), State: checkpoint.Status}, nil
}
