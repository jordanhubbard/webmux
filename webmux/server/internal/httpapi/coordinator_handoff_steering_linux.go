//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func (s *Server) observeHandoffSteeringNative(ctx context.Context, owner string, r plane.DestinationHandoff, assert func() error) (plane.HandoffNativeObservation, error) {
	var out plane.HandoffNativeObservation
	p, key, err := s.codexRuntimeProfile(owner)
	if err != nil || !p.AllowMessages || !r.Published() {
		return out, plane.ErrUnauthorized
	}
	original := assert
	assert = func() error {
		if original == nil || original() != nil {
			return plane.ErrUnauthorized
		}
		fresh, now, e := s.codexRuntimeProfile(owner)
		if e != nil || now != key || !fresh.AllowMessages {
			return plane.ErrUnauthorized
		}
		return nil
	}
	controller, err := s.destinationController(ctx, owner, assert)
	if err != nil {
		return out, err
	}
	h, err := controller.Observe(ctx, r.ID)
	if err != nil {
		return out, err
	}
	defer h.Close()
	if h.Record.Revision != r.Revision || h.Snapshot.Goal == nil {
		return out, plane.ErrTaskConflict
	}
	snapshot := h.Snapshot
	out = plane.HandoffNativeObservation{Task: r.Source.ID, Handoff: r.Source.Handoff.ID, ExecutionFence: r.Source.Handoff.Fence, Continuation: r.Continuation.Digest(), Goal: plane.GoalResumeIntent(snapshot.GoalResumeIntent()), NativeStatus: snapshot.NativeStatus, GoalStatus: snapshot.Goal.Status, ObservedAt: snapshot.ObservedAt}
	if snapshot.Turn != nil {
		out.TurnStatus = snapshot.Turn.Status
	}
	if !out.ValidFor(r.Source) || ctx.Err() != nil {
		return plane.HandoffNativeObservation{}, plane.ErrTaskConflict
	}
	return out, assert()
}
func (s *Server) readHandoffSteeringReceipt(ctx context.Context, owner string, r plane.DestinationHandoff, q handoffSteeringRequest, assert func() error) (nativeSteeringReadback, error) {
	var out nativeSteeringReadback
	if assert == nil || assert() != nil || r.Continuation == nil {
		return out, plane.ErrUnauthorized
	}
	node, err := s.coordinationNode()
	if err != nil {
		return out, err
	}
	attempt, attemptErr := s.sessionCoord.service.HandoffSteeringAttempt(node, owner, r.Source.ID, q.Request)
	var dispatch *plane.TaskDispatch
	if attemptErr == nil {
		if attempt.Reservation != r.ID || attempt.ExecutionFence != r.Source.Handoff.Fence || attempt.Continuation != r.Continuation.Digest() || attempt.Dispatch.Target != r.Continuation.Ref {
			return out, plane.ErrTaskConflict
		}
		dispatch = &attempt.Dispatch
		if len(attempt.Evidence) > 0 {
			var receipt nativeSteeringReceipt
			if json.Unmarshal(attempt.Evidence, &receipt) != nil || receipt.ClientID != dispatch.ID || receipt.Digest != dispatch.InputDigest {
				return out, plane.ErrTaskConflict
			}
			switch receipt.Outcome {
			case "acknowledged", "postcondition_observed", "not_attempted", "native_rejected":
				out = nativeSteeringReadback{Receipt: receipt, MessageID: "native-rpc:" + dispatch.ID}
				return out, assert()
			}
		}
	} else if r.Source.Pending != nil && r.Source.Pending.ID == q.Request {
		dispatch = r.Source.Pending
	}
	if dispatch == nil {
		return out, plane.ErrTaskConflict
	}
	source, err := s.nativeTaskSource(ctx, owner, r.Thread, true)
	if err != nil || source.task.Instance != r.Continuation.Goal.NativeInstance {
		return out, errCodexUnavailable
	}
	if assert() != nil {
		return out, plane.ErrUnauthorized
	}
	out, err = source.task.Readback(ctx, *dispatch, q.Cursor)
	if err == nil {
		err = assert()
	}
	return out, err
}
