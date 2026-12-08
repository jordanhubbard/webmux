//go:build linux

package handoffresult

import (
	"context"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

// Acceptor runs at the original authority. Fetch and Import must use the pinned
// destination route, never a completing agent's supplied proof, URL or paths.
// Policy and Run are owner-selected local configuration fixed before handoff.
type Acceptor struct {
	Ledger      *plane.Service
	Node, Owner string
	Policy      Policy
	Run         string
	Fetch       func(context.Context, plane.CoordinatorTask) (plane.HandoffFinalSnapshot, error)
	Import      func(context.Context, plane.CoordinatorTask, plane.HandoffFinalSnapshot) (checkpoint.Imported, error)
	Assert      func() error
}

func (a Acceptor) Accept(ctx context.Context, id string) (plane.CoordinatorTask, error) {
	var empty plane.CoordinatorTask
	if a.Ledger == nil || a.Assert == nil || a.Assert() != nil || ctx.Err() != nil {
		return empty, plane.ErrUnauthorized
	}
	task, err := a.Ledger.NativeHandoffTask(a.Node, a.Owner, id)
	if err != nil {
		return empty, err
	}
	h := task.Handoff
	if h == nil || h.Continuation == nil || a.Policy.Digest() != h.AcceptancePolicy || a.Policy.Scope != task.Spec.NativeRevision || !a.Policy.valid() {
		return task, plane.ErrTaskConflict
	}
	if h.State == "complete" {
		return task, nil
	}
	if h.State != "result-ready" && h.State != "destination-running" && h.State != "destination-start-pending" {
		return task, plane.ErrTaskConflict
	}
	guard := func() error {
		if ctx.Err() != nil || a.Assert() != nil {
			return plane.ErrUnauthorized
		}
		fresh, err := a.Ledger.NativeHandoffTask(a.Node, a.Owner, id)
		if err != nil {
			return err
		}
		if fresh.Revision != task.Revision {
			return plane.ErrTaskConflict
		}
		return nil
	}
	var final plane.HandoffFinalSnapshot
	// A cached positive receipt can complete a lost ledger-acceptance reply even
	// when the destination is offline and validation changed its imported files.
	var validation Validation
	cached := false
	if h.State == "result-ready" {
		validation, cached, err = ReadValidation(task, a.Policy, a.Run, guard)
		if err != nil {
			return task, err
		}
	}
	if !cached {
		if a.Fetch == nil || a.Import == nil {
			return task, plane.ErrUnauthorized
		}
		final, err = a.Fetch(ctx, task)
		if err != nil {
			return task, err
		}
		if guard() != nil || !final.Valid(task) {
			return task, plane.ErrTaskConflict
		}
		if h.State != "result-ready" {
			recorded, err := a.Ledger.RecordHandoffResult(a.Node, a.Owner, plane.HandoffResultRecord{HandoffDestinationCommand: plane.HandoffDestinationCommand{Request: "final-result-" + sum(h.ID), Task: task.ID, ID: h.ID, Revision: task.Revision, Fence: task.Handoff.Fence, Continuation: h.Continuation.Digest()}, Result: final.Result})
			if err != nil {
				return task, err
			}
			task = recorded.Task
			h = task.Handoff
		}
		imported, err := a.Import(ctx, task, final)
		if err != nil {
			return task, err
		}
		validation, err = Validate(ctx, task, Finalized{Result: final.Result, Capsule: checkpoint.Capsule{Receipt: final.Capsule}}, imported, a.Policy, a.Run, guard)
		if err != nil {
			return task, err
		}
	}
	if guard() != nil {
		return task, plane.ErrUnauthorized
	}
	accepted, err := a.Ledger.AcceptHandoffResult(a.Node, a.Owner, plane.HandoffResultAcceptance{HandoffDestinationCommand: plane.HandoffDestinationCommand{Request: "final-accept-" + sum(h.ID), Task: task.ID, ID: h.ID, Revision: task.Revision, Fence: task.Handoff.Fence, Continuation: h.Continuation.Digest()}, Result: h.Result.Digest(), Policy: a.Policy.Digest(), Validation: validation.Digest()})
	return accepted.Task, err
}
