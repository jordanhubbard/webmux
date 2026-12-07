package httpapi

import (
	"context"
	"errors"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func workNativeIdentity(source coordinatorNativeSource) *plane.WorkNativeIdentity {
	return &plane.WorkNativeIdentity{Runtime: source.spec.Runtime, Session: source.spec.NativeSession, Task: source.task.ID, Revision: source.task.Revision, Instance: source.task.Instance}
}

// Observe the enrolled native daemon independently of the CLI challenge. The
// invocation selects a conversation; it cannot attest its own goal or completion.
func (s *Server) workerNativeSource(ctx context.Context, owner string, live session.WorkSource) (coordinatorNativeSource, error) {
	if live.Runtime != "codex" {
		return coordinatorNativeSource{}, errors.New("native worker execution is not qualified for this runtime")
	}
	source, err := s.nativeSourceForRuntime(ctx, owner, live.Runtime, live.NativeSession, false)
	if err != nil {
		return source, err
	}
	if !source.task.Goal || source.input.Project == nil || source.input.ExecutionHost != source.node {
		return source, errors.New("a local enrolled native goal is required for execution")
	}
	binding, err := plane.InspectRepository(ctx, coordinationDirectory(live.Session))
	if err != nil || binding == nil || binding.ID != source.input.Project.ID || binding.Worktree != source.input.Project.Worktree || source.assert() != nil {
		return source, errors.New("native worker project or directory changed")
	}
	return source, nil
}

// Completion maintenance reads only enrolled native state. It never reconnects
// a terminal, resumes a thread, sends steering, invokes a model or trusts CLI exit.
func (s *Server) maintainWorkCompletion(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	rows, next, err := s.sessionCoord.service.PendingWorkCompletion(node, s.sessionCoord.workReceiptCursor, 4)
	if err != nil {
		return
	}
	if len(rows) == 0 {
		s.sessionCoord.workReceiptCursor = next
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		// Advance before a potentially unavailable endpoint. A slow first worker
		// cannot monopolize every maintenance cycle.
		s.sessionCoord.workReceiptCursor = row.ID
		s.reconcileWorkCompletion(ctx, row)
	}
	s.sessionCoord.workReceiptCursor = next
}

func (s *Server) reconcileWorkCompletion(parent context.Context, row plane.WorkAssignment) {
	if row.Native == nil || row.Worker == nil {
		return
	}
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	ctx, cancel, err := s.coordinatorContext(parent)
	if err != nil {
		return
	}
	defer cancel()
	source, err := s.nativeSourceForRuntime(ctx, row.Owner, row.Native.Runtime, row.Native.Session, false)
	if err != nil || !source.task.CompletedGoal || source.input.Project == nil || source.input.Project.ID != row.Project || source.input.Project.Worktree != row.Worktree || source.assert() != nil || ctx.Err() != nil {
		return
	}
	now := source.task.ObservedAt
	proof := plane.WorkNativeCompletion{Native: *workNativeIdentity(source), Project: source.input.Project.ID, Worktree: source.input.Project.Worktree, ExecutionHost: source.input.ExecutionHost, ObservedAt: now, ExpiresAt: now.Add(10 * time.Second), Quiet: source.task.CompletedGoal, EvidenceDigest: evaluatorDigest(string(source.task.Metadata))}
	_, _ = s.sessionCoord.service.ConfirmWorkStopped(source.node, row.Owner, row.ID, *row.Worker, row.WorkerInstance, row.Fence, proof)
}
