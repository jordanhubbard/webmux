//go:build linux

package handoffdestination

import (
	"context"
	"reflect"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

// Finalize fences ordinary routing before granting one capture attempt. A
// completed job may still be start-pending after a lost running acknowledgement;
// finalization does not resend resume or require that acknowledgement first.
func (c Controller) Finalize(ctx context.Context, id string) (plane.DestinationHandoff, error) {
	r, err := c.record(ctx, id)
	if err != nil {
		return r, err
	}
	if r.State == "start-pending" || r.State == "active" {
		h, err := c.attach(ctx, r)
		if err != nil {
			return r, err
		}
		complete := h.Snapshot.CompletedManagedWork()
		h.Close()
		if !complete {
			return r, native.ErrTaskUnavailable
		}
		r, err = c.Ledger.BeginDestinationFinalization(c.Node, c.Owner, r.ID, r.Revision)
		if err != nil {
			return r, err
		}
	}
	var final handoffresult.Finalized
	switch r.State {
	case "finalize-pending":
		// A turn already in flight when routing was fenced must finish before the
		// durable capture permit is consumed. Failed readback does not consume it.
		h, err := c.attach(ctx, r)
		if err != nil {
			return r, err
		}
		defer h.Close()
		if !h.Snapshot.CompletedManagedWork() {
			return r, native.ErrTaskUnavailable
		}
		var once bool
		r, once, err = c.Ledger.ClaimDestinationFinalCapture(c.Node, c.Owner, r.ID, r.Revision)
		if err != nil {
			return r, err
		}
		if !once {
			return c.Finalize(ctx, id)
		}
		final, err = (handoffresult.Finalizer{Task: r.Source, Worker: h.Worker, Catalog: h.Catalog, Thread: h.Snapshot.Thread, Accounting: h.Accounting, Assert: c.guard(ctx, r)}).Capture(ctx)
		if err != nil {
			return r, err
		}
	case "finalize-capture-pending", "result-sealed", "closed":
		if r.Claim == nil {
			return r, plane.ErrTaskConflict
		}
		ticket := workersupervisor.Ticket{ID: r.Claim.SupervisorID, Directory: r.Claim.SupervisorDirectory}
		if r.Final != nil {
			final, err = handoffresult.Observe(ctx, ticket, r.Source, c.guard(ctx, r))
		} else {
			// Missing capture evidence remains retained. Neither native inference nor
			// capture is replayed after a lost permit/capture response.
			final, err = handoffresult.Reconcile(ctx, ticket, r.Source, c.guard(ctx, r))
		}
		if err != nil {
			return r, err
		}
	default:
		return r, workersupervisor.ErrRetained
	}
	snapshot := plane.HandoffFinalSnapshot{Contract: plane.HandoffFinalContract, Task: r.Source.ID, Handoff: r.Source.Handoff.ID, Fence: r.Source.Handoff.Fence, Node: r.Node, Owner: r.Owner, SourceCheckpoint: r.Checkpoint.SHA256, Continuation: r.Continuation.Digest(), Result: final.Result, Capsule: final.Capsule.Receipt}
	if !snapshot.Valid(r.Source) {
		return r, plane.ErrTaskConflict
	}
	if r.Final != nil {
		if !reflect.DeepEqual(*r.Final, snapshot) {
			return r, plane.ErrTaskConflict
		}
		return r, nil
	}
	return c.Ledger.RecordDestinationFinal(c.Node, c.Owner, r.ID, r.Revision, snapshot)
}
