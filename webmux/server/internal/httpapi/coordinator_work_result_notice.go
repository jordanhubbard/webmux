package httpapi

import (
	"context"
	"errors"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

// Deterministic maintenance has no model dependency. Notification uses the
// ordinary native dispatch ledger, never terminal injection or goal resumption.
func (s *Server) maintainWorkResultNotices(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	rows, err := s.sessionCoord.service.PendingWorkResultNotices(node)
	if err != nil || len(rows) == 0 {
		return
	}
	for scanned := 0; scanned < min(4, len(rows)) && ctx.Err() == nil; scanned++ {
		i := s.sessionCoord.workResultCursor % len(rows)
		s.sessionCoord.workResultCursor = (i + 1) % len(rows)
		a := rows[i]
		if !s.workOwnerAuthorized(a.Owner) {
			continue
		}
		engine, err := s.evaluatorFor(a.Owner)
		if err != nil {
			continue
		}
		text, digest, err := plane.WorkResultNotification(a)
		if err != nil {
			continue
		}
		if a.SourceNotice != nil {
			text = a.SourceNotice.Input
		}
		target := "work:result:" + a.ID + ":" + digest
		if engine.RecordWorkNotification(target, "WebMux independent evaluator: "+text, "", "intent") != nil {
			continue
		}
		s.operation.effects.RLock()
		scoped, stop, modeErr := s.coordinatorContext(ctx)
		if modeErr != nil {
			s.operation.effects.RUnlock()
			return
		}
		receipt, sendErr := s.deliverWorkResultNotice(scoped, a, text, digest)
		stop()
		s.operation.effects.RUnlock()
		outcome := "acknowledged"
		if sendErr != nil {
			outcome = "uncertain"
			var refused *evaluator.SteeringRefused
			if errors.As(sendErr, &refused) {
				outcome = "deferred"
			}
		}
		_ = engine.RecordWorkNotification(target, "WebMux independent evaluator: "+text, receipt, outcome)
	}
}

func (s *Server) deliverWorkResultNotice(ctx context.Context, a plane.WorkAssignment, text, digest string) (string, error) {
	source, err := s.nativeSourceForRuntime(ctx, a.Owner, a.ParentRuntime, a.ParentNativeSession, false)
	if err != nil || !source.task.Goal || !source.task.canSteerWork() || source.input.Project == nil || source.input.Project.ID != a.Project || source.input.Project.Worktree != a.SourceWorktree || source.task.Revision != a.ParentNativeRevision || source.task.Scope != a.ParentScope {
		return "", evaluatorRefused("The original source goal or repository is unavailable or changed; result retained.")
	}
	if _, err = s.sessionCoord.service.RefreshNativeTaskRecord(source.node, a.Owner, source.input, source.spec); err != nil {
		return "", evaluatorRefused("Source task custody cannot be refreshed; result retained.")
	}
	current := func() error {
		if !s.workOwnerAuthorized(a.Owner) || time.Since(source.task.ObservedAt) > 10*time.Second || source.assert() != nil {
			return plane.ErrUnauthorized
		}
		_, e := s.sessionCoord.service.RecordWorkResultNotice(source.node, a.Owner, a.ID, digest, text, "prepared", "", source.input)
		return e
	}
	if current() != nil {
		return "", evaluatorRefused("Source authority or result changed; notification deferred.")
	}
	// The same key survives process restarts and provider outages. Native dispatch
	// readback resolves uncertain input; a receipt loss can never cause a resend.
	request := "work-result-" + evaluatorDigest(a.ID+"\n"+digest)
	receipt, sendErr := s.steerObservedNativeSubject(ctx, a.Owner, source, text, request, current)
	outcome := "acknowledged"
	if sendErr != nil {
		outcome = "uncertain"
	}
	_, recordErr := s.sessionCoord.service.RecordWorkResultNotice(source.node, a.Owner, a.ID, digest, text, outcome, evaluatorDigest(receipt+"\n"+outcome), source.input)
	if recordErr != nil {
		return receipt, errors.New("Source notification evidence could not be retained; native input will not be replayed")
	}
	return receipt, sendErr
}
