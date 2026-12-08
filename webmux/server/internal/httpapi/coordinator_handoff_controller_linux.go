//go:build linux

package httpapi

import (
	"context"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/handoffdestination"
	"os"
)

func (s *Server) destinationController(ctx context.Context, owner string, assert func() error) (handoffdestination.Controller, error) {
	var empty handoffdestination.Controller
	p, key, err := s.codexRuntimeProfile(owner)
	if err != nil || p.Version != 3 || !p.ManagedExecutions || p.NativeUID == nil || *p.NativeUID != uint32(os.Geteuid()) || assert == nil || assert() != nil || !s.coordinatorEnabled() {
		return empty, errCodexUnavailable
	}
	node, err := s.coordinationNode()
	if err != nil {
		return empty, err
	}
	guard := func() error {
		_, fresh, err := s.codexRuntimeProfile(owner)
		if ctx.Err() != nil || err != nil || fresh != key || assert() != nil || !s.coordinatorEnabled() {
			return errCodexUnavailable
		}
		return nil
	}
	sources := make([]native.ReservationSource, 0, len(p.Reservations))
	for _, r := range p.Reservations {
		sources = append(sources, native.ReservationSource{Path: r.Path, ApplicationID: r.ApplicationID, Contract: r.Contract})
	}
	return handoffdestination.Controller{Ledger: s.sessionCoord.service, Node: node, Owner: owner, Enrollment: native.Enrollment{WebMuxOwner: owner, NativeUID: *p.NativeUID, Reservations: sources}, Assert: guard, Source: peerHandoffAuthority{s, owner}, Import: func(ctx context.Context, r plane.DestinationHandoff) (checkpoint.Imported, error) {
		return s.importHandoffCapsule(ctx, owner, r.ID, guard)
	}}, nil
}
func (s *Server) prepareManagedHandoffDestination(ctx context.Context, owner, id string, assert func() error) (plane.DestinationHandoff, error) {
	controller, err := s.destinationController(ctx, owner, assert)
	if err != nil {
		return plane.DestinationHandoff{}, err
	}
	handle, err := controller.Prepare(ctx, id)
	if err != nil {
		return plane.DestinationHandoff{}, err
	}
	if _, err = s.registerManagedCodexDestination(ctx, owner, handle.Worker, handle.Snapshot.Thread, assert, handle.Record, *handle.Record.Continuation); err != nil {
		handle.Close()
		return handle.Record, err
	}
	// The managed registry now owns this live observation; closing it here would
	// discard the binding immediately after successful preparation.
	return handle.Record, nil
}
func (s *Server) startManagedHandoffDestination(ctx context.Context, owner, id string, assert func() error) (plane.DestinationHandoff, error) {
	controller, err := s.destinationController(ctx, owner, assert)
	if err != nil {
		return plane.DestinationHandoff{}, err
	}
	handle, err := controller.Start(ctx, id)
	if err != nil {
		return plane.DestinationHandoff{}, err
	}
	defer handle.Close()
	return handle.Record, nil
}
func (s *Server) observeHandoffReceiver(ctx context.Context, owner string, r plane.DestinationHandoff, assert func() error) (plane.HandoffReceiverSnapshot, error) {
	var out plane.HandoffReceiverSnapshot
	controller, err := s.destinationController(ctx, owner, assert)
	if err != nil {
		return out, err
	}
	handle, err := controller.Observe(ctx, r.ID)
	if err != nil {
		return out, err
	}
	defer handle.Close()
	if handle.Record.Revision != r.Revision || r.Continuation == nil {
		return out, plane.ErrTaskConflict
	}
	c := r.Continuation
	out = plane.HandoffReceiverSnapshot{Contract: plane.HandoffReceiverContract, Task: r.Source.ID, Handoff: r.Source.Handoff.ID, Fence: r.Source.Fence, Node: r.Node, Owner: r.Owner, State: r.State, Checkpoint: r.Checkpoint.SHA256, Accounting: r.Checkpoint.AccountingSHA256, Continuation: *c}
	if r.State == "prepared" {
		if !handle.Snapshot.CanResumeGoal() || plane.GoalResumeIntent(handle.Snapshot.GoalResumeIntent()).Digest() != c.Goal.Digest() {
			return plane.HandoffReceiverSnapshot{}, plane.ErrTaskConflict
		}
	} else {
		proof, err := handle.Catalog.GoalResumeReadback(ctx, owner, handle.Snapshot.Thread, native.GoalResumeIntent(c.Goal), func() error {
			if controller.Assert() != nil {
				return plane.ErrUnauthorized
			}
			return handle.Worker.Check()
		})
		if err != nil || proof.Outcome != "postcondition_observed" {
			return plane.HandoffReceiverSnapshot{}, plane.ErrTaskConflict
		}
		out.Started = true
	}
	if !out.Valid(r.Source) {
		return plane.HandoffReceiverSnapshot{}, plane.ErrTaskConflict
	}
	return out, nil
}
