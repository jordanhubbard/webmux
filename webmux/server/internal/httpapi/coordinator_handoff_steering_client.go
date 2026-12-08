package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

func (s *Server) continuationForNative(owner string, source coordinatorNativeSource) (plane.DestinationHandoff, bool, error) {
	rows, err := s.sessionCoord.service.DestinationHandoffs(owner)
	if err != nil {
		return plane.DestinationHandoff{}, false, err
	}
	for _, r := range rows {
		if r.Thread != source.spec.NativeSession {
			continue
		}
		if !r.Published() || r.Continuation == nil || r.Source.Authority == source.node || source.task.Instance != r.Continuation.Goal.NativeInstance || source.task.ID != r.Continuation.Goal.GoalID || source.task.Revision != r.Continuation.Goal.Revision || source.input.Project == nil || source.input.Project.ID != r.Source.Project {
			return r, true, plane.ErrTaskConflict
		}
		return r, true, nil
	}
	return plane.DestinationHandoff{}, false, nil
}
func (s *Server) continuationSteeringCurrent(owner string, r plane.DestinationHandoff, assert func() error) (func() error, error) {
	p, err := handoffpolicy.Load(s.store, owner)
	if err != nil || !p.Allows(r.Launch.SourceRoute.Peer, true) {
		return nil, handoffpolicy.ErrDenied
	}
	check := func() error {
		if assert == nil || assert() != nil || !s.coordinatorEnabled() || !s.migrationOwnerAuthorized(owner) {
			return plane.ErrUnauthorized
		}
		policy, e := handoffpolicy.Load(s.store, owner)
		if e != nil || policy.Revision != p.Revision || !policy.Allows(r.Launch.SourceRoute.Peer, true) {
			return handoffpolicy.ErrDenied
		}
		if _, _, ok := s.handoffSourceConnection(owner, r.Launch.SourceRoute); !ok {
			return errPeerHandoffScope
		}
		return nil
	}
	return check, check()
}

func (s *Server) dispatchRemoteHandoffSteering(ctx context.Context, owner string, source coordinatorNativeSource, instruction, requestID, action, expectedIntent string) (string, bool, error) {
	row, handled, err := s.continuationForNative(owner, source)
	if !handled {
		return "", false, err
	}
	if err != nil {
		return "", true, err
	}
	current, err := s.continuationSteeringCurrent(owner, row, source.assert)
	if err != nil {
		return "", true, err
	}
	// Retained acknowledgements remain readable after the turn/goal state has
	// advanced. The original authority checks readiness before any NEW permit.
	if !source.canMessage {
		return "", true, evaluatorRefused("The admitted continuation is not ready for this exact native operation.")
	}
	q := steeringRequest(row.Source, "admit")
	q.Request = requestID
	q.Action = action
	q.Instruction = instruction
	q.ResumeBinding = expectedIntent
	reply, err := s.handoffSteeringPeer(ctx, owner, row.Launch.SourceRoute, q)
	if err != nil {
		return "", true, errors.New("Original-authority steering admission unavailable; a possible send is not retried")
	}
	if reply.Task == nil || !q.matches(*reply.Task) {
		return "", true, errPeerHandoffScope
	}
	// Installing the source snapshot changes the routing generation. Obtain new
	// native closures afterward; a closure bound to the old route must fail closed.
	row, err = s.sessionCoord.service.ObserveDestinationAuthority(row.Node, owner, row.ID, row.Revision, *reply.Task)
	if err != nil {
		return "", true, err
	}
	if reply.Status != "dispatch-once" {
		if reply.Status == "dispatch-acknowledged" {
			return "retained original-authority native acknowledgement; no resend", true, nil
		}
		reconcile := steeringRequest(row.Source, "reconcile")
		reconcile.Request = requestID
		reconciled, e := s.handoffSteeringPeer(ctx, owner, row.Launch.SourceRoute, reconcile)
		if e == nil && reconciled.Task != nil {
			_, _ = s.sessionCoord.service.ObserveDestinationAuthority(row.Node, owner, row.ID, row.Revision, *reconciled.Task)
		}
		if e == nil && reconciled.Status == "dispatch-acknowledged" {
			return "original-authority native acknowledgement recovered without resend", true, nil
		}
		return "", true, errors.New("Original-authority dispatch remains retained; input is never replayed")
	}
	task := *reply.Task
	if task.Pending == nil || task.Pending.ID != requestID || task.Pending.State != "uncertain" || task.Pending.Target != row.Continuation.Ref {
		return "", true, errPeerHandoffScope
	}
	fresh, err := s.nativeTaskSource(ctx, owner, row.Thread, false)
	if err != nil {
		return "", true, err
	}
	if fresh.task.Instance != row.Continuation.Goal.NativeInstance || fresh.task.ID != row.Continuation.Goal.GoalID || fresh.task.Revision != row.Continuation.Goal.Revision || !fresh.canMessage {
		return "", true, plane.ErrTaskConflict
	}
	if action == "resume_goal" && (!fresh.task.CanResumeGoal || fresh.task.ResumeBinding != expectedIntent) {
		return "", true, errors.New("The admitted paused goal changed before local input; original-authority readback is required")
	}
	if current() != nil {
		return "", true, plane.ErrUnauthorized
	}
	attempt, once, err := s.sessionCoord.service.ClaimHandoffSteeringAttempt(row.Node, owner, row.ID, row.Revision, task)
	if err != nil || !once {
		return "", true, errors.New("Continuation input attempt is already retained or could not be claimed; no replay")
	}
	permit := func() error {
		if current() != nil || fresh.assert() != nil {
			return plane.ErrUnauthorized
		}
		if action == "resume_goal" {
			p, e := s.loadEvaluatorConfiguration()
			if e != nil || !p.ResumePausedGoals {
				return plane.ErrUnauthorized
			}
		}
		q := steeringRequest(task, "permit")
		q.Request = requestID
		q.ControlFence = task.Pending.Fence
		q.Begin = task.Pending.BeginRequest
		r, e := s.handoffSteeringPeer(ctx, owner, row.Launch.SourceRoute, q)
		if e != nil || r.Status != "permit-current" || r.Task == nil || !q.matches(*r.Task) || r.Task.Pending == nil || r.Task.Pending.ID != requestID || r.Task.Pending.Fence != q.ControlFence || r.Task.Pending.InputDigest != task.Pending.InputDigest {
			return plane.ErrTaskFence
		}
		return nil
	}
	var receipt nativeSteeringReceipt
	if action == "resume_goal" {
		receipt, err = fresh.task.Resume(ctx, requestID, permit)
	} else {
		receipt, err = fresh.task.Steer(ctx, requestID, "WebMux independent evaluator: "+instruction, permit)
	}
	raw, _ := json.Marshal(receipt)
	if save := s.sessionCoord.service.RecordHandoffSteeringEvidence(row.Node, owner, attempt, raw); save != nil {
		return "", true, errors.New("Native outcome could not be retained; original-authority readback is required, never resend")
	}
	// This command carries no receipt assertion. The authority independently
	// pulls our durable native outcome or exact native history before recording it.
	reconcile := steeringRequest(task, "reconcile")
	reconcile.Request = requestID
	reconciled, reconcileErr := s.handoffSteeringPeer(ctx, owner, row.Launch.SourceRoute, reconcile)
	if reconcileErr == nil && reconciled.Task != nil {
		_, _ = s.sessionCoord.service.ObserveDestinationAuthority(row.Node, owner, row.ID, row.Revision, *reconciled.Task)
	}
	detail := fmt.Sprintf("original_authority=%s task=%s execution_host=%s dispatch=%s", task.Authority, task.ID, row.Node, requestID)
	if reconcileErr == nil && reconciled.Status == "dispatch-acknowledged" {
		return detail + "; native acknowledgement retained by original authority", true, nil
	}
	if err != nil || receipt.Outcome != "acknowledged" {
		return detail, true, errors.New("Native outcome is retained pending original-authority readback; no resend")
	}
	return detail, true, errors.New("Native acknowledgement observed; original-authority receipt is still pending")
}

func (s *Server) continuationSteeringAdvice(owner string, task plane.CoordinatorTask, assert func() error) (map[string]any, bool, string) {
	advice := map[string]any{"task_id": task.ID, "authority_node_id": task.Authority, "custodian": task.Custodian, "state": "continuation; original remote authority retained"}
	rows, err := s.sessionCoord.service.DestinationHandoffs(owner)
	if err != nil {
		return advice, false, "Retained continuation routing is unavailable."
	}
	for _, r := range rows {
		if r.Source.ID != task.ID {
			continue
		}
		if !r.Published() || r.Continuation == nil {
			return advice, false, "The continuation is not published for steering."
		}
		if _, err = s.continuationSteeringCurrent(owner, r, assert); err != nil {
			return advice, false, "The original-authority route or migration policy is unavailable."
		}
		if task.Pending != nil {
			return advice, false, "Original-authority native input is pending deterministic readback; no new input is admitted."
		}
		advice["execution_fence"] = task.Handoff.Fence
		advice["reviewer_fence"] = task.Fence
		return advice, true, ""
	}
	return advice, false, "No admitted continuation selects this remote authority."
}

// Source-authority reconciliation is independent of model calls and execution-
// host reviewer availability. A failed read never supplies a resend permit.
func (s *Server) maintainHandoffSteeringReceipts(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	pending, err := s.sessionCoord.service.PendingNativeTasks(node, "", "")
	if err != nil {
		return
	}
	tasks := make([]plane.CoordinatorTask, 0, len(pending))
	for _, task := range pending {
		if task.Authority == node && task.Handoff != nil && task.Handoff.Continuation != nil && task.Pending != nil && task.Pending.Target == task.Handoff.Continuation.Ref {
			tasks = append(tasks, task)
		}
	}
	for scanned := 0; scanned < min(2, len(tasks)) && ctx.Err() == nil; scanned++ {
		i := s.sessionCoord.handoffSteeringCursor % len(tasks)
		s.sessionCoord.handoffSteeringCursor = (i + 1) % len(tasks)
		task := tasks[i]
		if task.Handoff == nil || task.Handoff.Continuation == nil || task.Pending == nil || task.Pending.Target != task.Handoff.Continuation.Ref {
			continue
		}
		current := func() error {
			p, e := handoffpolicy.Load(s.store, task.Owner)
			if ctx.Err() != nil || e != nil || !s.coordinatorEnabled() || !s.migrationOwnerAuthorized(task.Owner) || !p.Allows(task.Handoff.DestinationRoute.Peer, false) {
				return plane.ErrUnauthorized
			}
			return nil
		}
		if current() != nil {
			continue
		}
		s.operation.effects.RLock()
		_, _ = s.reconcileHandoffSteering(ctx, task.Owner, task, task.Pending.ID, current)
		s.operation.effects.RUnlock()
	}
}
