package httpapi

import (
	"context"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func openCodeStepOutcome(readback nativeSteeringReadback) string {
	if readback.OpenCodeStep != nil {
		return readback.OpenCodeStep.Outcome
	}
	if readback.WatchingOpenCodeStep {
		return "pending"
	}
	return "unverified"
}

func (s *Server) maintainOpenCodeSteps(parent context.Context) {
	ctx, stop := context.WithTimeout(parent, 6*time.Second)
	defer stop()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	queue, err := s.sessionCoord.service.PendingOpenCodeSteps(node)
	if err != nil || len(queue) == 0 {
		return
	}
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.coordinatorEnabled() {
		return
	}
	start := s.sessionCoord.openCodeStepCursor % len(queue)
	for i := 0; i < min(16, len(queue)) && ctx.Err() == nil; i++ {
		index := (start + i) % len(queue)
		s.sessionCoord.openCodeStepCursor = (index + 1) % len(queue)
		work := queue[index]
		if work.Dispatch.OpenCodeStep == "pending" && !s.settleOpenCodeStep(ctx, node, &work) {
			continue
		}
		engine, err := s.evaluatorFor(work.Task.Owner)
		if err != nil {
			continue
		}
		target := "opencode:" + work.Task.Spec.NativeSession
		if err = engine.RecordConversationAdviceReceipt(target, work.Task.ID, work.Dispatch.ID, work.Dispatch.Fence); err != nil {
			continue
		}
		if err = engine.RecordOpenCodeStep(target, work.Task.ID, work.Dispatch.ID, work.Dispatch.Fence, work.Dispatch.OpenCodeStep, work.Dispatch.OpenCodeStepDigest); err == nil {
			_ = s.sessionCoord.service.ConfirmOpenCodeStepAudit(node, work)
		}
	}
}

func (s *Server) settleOpenCodeStep(ctx context.Context, node string, work *plane.OpenCodeStepWork) bool {
	task, dispatch := work.Task, work.Dispatch
	source, err := s.openCodeCoordinatorSource(ctx, task.Owner, task.Spec.NativeSession)
	var outcome, digest string
	if err == nil && source.spec.Key == task.Spec.Key && source.task.Instance == task.Spec.NativeIncarnation &&
		source.input.Ref == task.Spec.Original && source.input.Project.ID == task.Project {
		evidence, err := source.task.Readback(ctx, dispatch, "")
		if err == nil && evidence.Receipt.Outcome == "acknowledged" && evidence.Receipt.ClientID == dispatch.ID &&
			evidence.Receipt.Digest == dispatch.InputDigest && evidence.MessageID == dispatch.Receipt {
			outcome = openCodeStepOutcome(evidence)
			digest = evaluatorDigest(nativeTaskJSON(evidence))
		}
	}
	if outcome == "pending" {
		return false
	}
	if outcome == "" {
		// An unavailable source may be transient. Bound retention of the
		// polling obligation even if the original invocation never returns.
		if time.Since(dispatch.Updated) < 24*time.Hour {
			return false
		}
		outcome, digest = "unverified", ""
	}
	if err := s.sessionCoord.service.SettleOpenCodeStep(node, *work, outcome, digest); err != nil {
		return false
	}
	work.Dispatch.OpenCodeStep, work.Dispatch.OpenCodeStepDigest = outcome, digest
	return true
}
