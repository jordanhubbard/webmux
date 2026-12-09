//go:build linux

// Package handoffresult finalizes a positively completed managed continuation.
// It never declares success from an agent report, log quietness or a missing PID.
package handoffresult

import (
	"context"
	"path/filepath"
	"reflect"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"os"
)

const contract = "webmux-handoff-result/v1"

type Finalizer struct {
	Task       plane.CoordinatorTask
	Worker     *native.ManagedWorker
	Catalog    *native.AuthorizedCatalog
	Thread     native.Thread
	Accounting checkpoint.Accounting
	Assert     func() error
}
type Finalized struct {
	Result  plane.HandoffResult
	Capsule checkpoint.Capsule
}
type record struct {
	Contract     string              `json:"contract"`
	Task         string              `json:"task"`
	Handoff      string              `json:"handoff"`
	Fence        uint64              `json:"fence"`
	Continuation string              `json:"continuation"`
	Capsule      checkpoint.Receipt  `json:"capsule"`
	Result       plane.HandoffResult `json:"result"`
}

func goalIntent(t native.TaskSnapshot) plane.GoalResumeIntent {
	i := t.GoalResumeIntent()
	return plane.GoalResumeIntent{PausedTurnID: i.PausedTurnID, ThreadID: i.ThreadID, GoalID: i.GoalID, Revision: i.Revision, NativeInstance: i.NativeInstance, ObjectiveSHA256: i.ObjectiveSHA256, TokenBudget: i.TokenBudget}
}
func activeTask(task plane.CoordinatorTask) bool {
	h := task.Handoff
	return h != nil && h.Continuation != nil && h.Stop != nil && (h.State == "destination-running" || h.State == "destination-start-pending") && task.Custodian == h.Continuation.Ref && task.ValidHandoffFence()
}
func binding(task plane.CoordinatorTask) workersupervisor.Binding {
	return workersupervisor.Binding{Handoff: task.Handoff.ID, Task: task.ID, Scope: task.Spec.NativeRevision, NativeInstance: task.Handoff.Continuation.Goal.NativeInstance, Fence: task.Handoff.Fence}
}

// Capture requires fresh owner/mode/input-fence authority and native completion.
// It freezes the ORIGINAL destination domain, captures its complete supported
// result, and obtains independent verified stop before returning result evidence.
// Unknown or interrupted finalization is reconciled, never re-executed as work.
func (f Finalizer) Capture(ctx context.Context) (Finalized, error) {
	var empty Finalized
	if !activeTask(f.Task) || f.Worker == nil || f.Catalog == nil || f.Assert == nil || f.Assert() != nil || f.Worker.Check() != nil {
		return empty, plane.ErrTaskConflict
	}
	c := f.Task.Handoff.Continuation
	if f.Worker.Peer().Domain != c.Domain || f.Worker.Supervision().ID == "" || sum(f.Accounting) != c.Accounting {
		return empty, plane.ErrTaskConflict
	}
	guard := func() error {
		if f.Assert() != nil || f.Worker.Check() != nil {
			return plane.ErrTaskConflict
		}
		return nil
	}
	snapshot, err := f.Catalog.Task(ctx, f.Task.Owner, f.Thread, guard)
	if err != nil || !snapshot.CompletedManagedWork() || snapshot.Goal == nil {
		return empty, native.ErrTaskUnavailable
	}
	intent := goalIntent(snapshot)
	expected := c.Goal
	expected.PausedTurnID = intent.PausedTurnID
	if !reflect.DeepEqual(intent, expected) || snapshot.Goal.TokensUsed < f.Accounting.Current.Tokens || snapshot.Goal.TimeUsedSeconds < f.Accounting.Current.Seconds {
		return empty, plane.ErrTaskConflict
	}
	info, err := os.Stat(snapshot.Thread.Cwd)
	if err != nil {
		return empty, err
	}
	client, err := workersupervisor.Open(f.Worker.Supervision())
	if err != nil {
		return empty, err
	}
	defer client.Close()
	input, err := client.FenceInput(ctx, binding(f.Task))
	if err != nil || !input.InputFenced || !input.InputDrained {
		return empty, workersupervisor.ErrRetained
	}
	// An in-flight interactive write may have changed completion/scope while
	// the input boundary drained. Re-read after the fence before freezing bytes.
	after, err := f.Catalog.Task(ctx, f.Task.Owner, f.Thread, guard)
	if err != nil || !after.CompletedManagedWork() || after.Goal == nil || !reflect.DeepEqual(goalIntent(after), intent) || after.Goal.TokensUsed < snapshot.Goal.TokensUsed || after.Goal.TimeUsedSeconds < snapshot.Goal.TimeUsedSeconds {
		return empty, native.ErrTaskUnavailable
	}
	snapshot = after
	state, err := client.Freeze(ctx, binding(f.Task))
	if err != nil || state.Domain != c.Domain || state.Phase != "frozen" {
		return empty, workersupervisor.ErrRetained
	}
	observer, err := executiondomain.ObserveFrozen(ctx, c.Domain)
	if err != nil {
		return empty, err
	}
	defer observer.Close()
	frozen := func() error {
		if f.Assert() != nil {
			return plane.ErrTaskConflict
		}
		return observer.CheckFrozen()
	}
	rollout, err := checkpoint.SelectedRollout(ctx, f.Worker.NativeHome(), f.Thread.ID)
	if err != nil {
		return empty, err
	}
	accounting := f.Accounting
	accounting.Current = checkpoint.Goal{Thread: snapshot.ThreadID, Created: snapshot.Goal.CreatedAt, Objective: snapshot.Goal.Objective, Status: snapshot.Goal.Status, Tokens: snapshot.Goal.TokensUsed, Seconds: snapshot.Goal.TimeUsedSeconds, Budget: snapshot.Goal.TokenBudget}
	cp, err := checkpoint.Capture(ctx, filepath.Join(f.Worker.Supervision().Directory, "capsules"), checkpoint.Source{Binding: checkpoint.Binding{Purpose: checkpoint.ResultPurpose, Task: f.Task.ID, Owner: f.Task.Owner, SourceNode: c.Ref.Node, Thread: snapshot.ThreadID, OriginalGoal: f.Task.Spec.NativeTask, CurrentGoal: snapshot.TaskID, NativeRevision: snapshot.Revision, NativeIncarnation: snapshot.NativeInstance, ScopeSHA256: f.Task.Spec.NativeRevision}, Accounting: accounting, Directory: snapshot.Thread.Cwd, ExpectedDirectory: info, NativeHome: f.Worker.NativeHome(), Rollout: rollout}, frozen)
	if err != nil {
		return empty, err
	}
	r := plane.HandoffResult{Goal: intent, GoalStatus: snapshot.Goal.Status, NativeStatus: snapshot.NativeStatus, TurnStatus: snapshot.Turn.Status, NativeObservedAt: snapshot.ObservedAt, Tokens: snapshot.Goal.TokensUsed, Seconds: snapshot.Goal.TimeUsedSeconds, TotalTokens: accounting.PriorTokens + snapshot.Goal.TokensUsed, TotalSeconds: accounting.PriorSeconds + snapshot.Goal.TimeUsedSeconds, Checkpoint: cp.Receipt.SHA256, Accounting: cp.Receipt.AccountingSHA256}
	saved := record{Contract: contract, Task: f.Task.ID, Handoff: f.Task.Handoff.ID, Fence: f.Task.Handoff.Fence, Continuation: c.Digest(), Capsule: cp.Receipt, Result: r}
	if err = writeRecord(f.Worker.Supervision().Directory, saved); err != nil {
		return empty, err
	}
	return Reconcile(ctx, f.Worker.Supervision(), f.Task, f.Assert)
}

func Reconcile(ctx context.Context, ticket workersupervisor.Ticket, task plane.CoordinatorTask, assert func() error) (Finalized, error) {
	return readFinal(ctx, ticket, task, assert, true)
}

// Observe reads a previously stopped final result. It never seals or stops a
// domain, so an authenticated read request cannot initiate finalization.
func Observe(ctx context.Context, ticket workersupervisor.Ticket, task plane.CoordinatorTask, assert func() error) (Finalized, error) {
	return readFinal(ctx, ticket, task, assert, false)
}
func readFinal(ctx context.Context, ticket workersupervisor.Ticket, task plane.CoordinatorTask, assert func() error, advance bool) (Finalized, error) {
	var empty Finalized
	if !task.ValidHandoffFence() || task.Handoff.Continuation == nil || (!activeTask(task) && task.Handoff.State != "result-ready" && task.Handoff.State != "complete") || assert == nil || assert() != nil {
		return empty, plane.ErrTaskConflict
	}
	client, err := workersupervisor.Open(ticket)
	if err != nil {
		return empty, err
	}
	defer client.Close()
	saved, err := readRecord(ticket.Directory)
	if err != nil || saved.Contract != contract || saved.Task != task.ID || saved.Handoff != task.Handoff.ID || saved.Fence != task.Handoff.Fence || saved.Continuation != task.Handoff.Continuation.Digest() || saved.Capsule.Binding.Purpose != checkpoint.ResultPurpose || saved.Capsule.Binding.Task != task.ID || saved.Capsule.Binding.ScopeSHA256 != task.Spec.NativeRevision || saved.Capsule.Binding.NativeIncarnation != task.Handoff.Continuation.Goal.NativeInstance || saved.Capsule.SHA256 != saved.Result.Checkpoint || saved.Capsule.AccountingSHA256 != saved.Result.Accounting {
		return empty, workersupervisor.ErrRetained
	}
	state, err := client.State(ctx)
	if err != nil {
		return empty, err
	}
	expected := binding(task)
	if state.Binding == nil || *state.Binding != expected || state.Domain != task.Handoff.Continuation.Domain {
		return empty, plane.ErrTaskConflict
	}
	if assert() != nil {
		return empty, plane.ErrTaskConflict
	}
	if (!advance || task.Handoff.Result != nil) && state.Phase != "stopped" {
		return empty, plane.ErrTaskConflict
	}
	if state.Phase == "frozen" {
		state, err = client.Seal(ctx, expected, saved.Result.Checkpoint, saved.Result.Accounting)
		if err != nil {
			return empty, err
		}
	}
	if state.Checkpoint != saved.Result.Checkpoint || state.Accounting != saved.Result.Accounting {
		return empty, plane.ErrTaskConflict
	}
	if state.Phase == "sealed" {
		state, err = client.Stop(ctx, expected, saved.Result.Checkpoint, saved.Result.Accounting)
		if err != nil {
			state, err = client.State(ctx)
		}
		if err != nil {
			return empty, err
		}
	}
	if state.Phase != "stopped" || state.Receipt == nil || state.Receipt.Source != task.Handoff.Continuation.Domain || !state.Receipt.Frozen {
		return empty, workersupervisor.ErrRetained
	}
	saved.Result.Stop = *state.Receipt
	if !saved.Result.ValidFor(task) {
		return empty, plane.ErrTaskConflict
	}
	if task.Handoff.Result != nil && !reflect.DeepEqual(*task.Handoff.Result, saved.Result) {
		return empty, plane.ErrTaskConflict
	}
	return Finalized{Result: saved.Result, Capsule: checkpoint.Capsule{Receipt: saved.Capsule, Path: filepath.Join(ticket.Directory, "capsules", saved.Capsule.SHA256+".tar")}}, nil
}
