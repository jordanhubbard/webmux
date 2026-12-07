package httpapi

import (
	"context"
	"errors"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func (s *Server) peerWorkSourceContext(ctx context.Context, a plane.WorkAssignment) (coordinatorNativeSource, plane.WorkerContext, error) {
	parent, err := s.nativeSourceForRuntime(ctx, a.Owner, a.ParentRuntime, a.ParentNativeSession, false)
	if err != nil || !parent.task.Goal || !parent.task.CanSteer || parent.task.Revision != a.ParentNativeRevision || parent.task.Scope != a.ParentScope || parent.input.Project == nil || parent.input.Project.ID != a.Project || parent.input.Project.Worktree != a.SourceWorktree {
		return parent, plane.WorkerContext{}, plane.ErrAssignmentConflict
	}
	proof, err := plane.InspectSourceWorkContext(ctx, parent.input.MemberInput, s.store.Home, parent.input.ExecutionHost == parent.node)
	if err != nil || proof.ContextDigest != a.Spec.ContextDigest || parent.assert() != nil || ctx.Err() != nil {
		return parent, proof, plane.ErrAssignmentConflict
	}
	// A source daemon may restart without replacing its original native goal.
	// The existing custody/rebinding rules, including uncertain-dispatch refusal,
	// still apply. This never rebinds the selected destination worker.
	if _, err = s.sessionCoord.service.RefreshNativeTaskRecord(parent.node, a.Owner, parent.input, parent.spec); err != nil {
		return parent, proof, err
	}
	return parent, proof, nil
}

// Continue exactly one retained route. Every admit follows authenticated absent
// readback and fresh original-parent proof; a model is needed only for selection.
// An ambiguous reply keeps the same envelope, worker and destination forever.
func (s *Server) progressPeerWork(ctx context.Context, a plane.WorkAssignment, current func() error) (plane.WorkAssignment, error) {
	if a.PeerExecution == nil {
		return a, plane.ErrAssignmentConflict
	}
	if current == nil {
		current = func() error { return nil }
	}
	currentAssignment, err := s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || currentAssignment.PeerExecution == nil || currentAssignment.PeerExecution.Route != a.PeerExecution.Route || currentAssignment.PeerExecution.Envelope != a.PeerExecution.Envelope {
		return a, plane.ErrAssignmentConflict
	}
	a = currentAssignment
	if a.State == "completed" || a.State == "failed" || a.PeerExecution.Transport == "history-changed" {
		return a, nil
	}
	peer, credential, ok := s.peerWorkConnection(a)
	mark := func(cause error) (plane.WorkAssignment, error) {
		state := "uncertain"
		if errors.Is(cause, errPeerWorkScope) {
			state = "authorization-unavailable"
		}
		updated, e := s.sessionCoord.service.MarkPeerWorkTransport(a.Authority, a.Owner, a.ID, a.PeerExecution.Route, state)
		if e != nil {
			return a, e
		}
		return updated, cause
	}
	allowed := func() error {
		if current() != nil || ctx.Err() != nil || !s.coordinatorEnabled() || !s.workOwnerAuthorized(a.Owner) {
			return errPeerWorkScope
		}
		p, c, ok := s.peerWorkConnection(a)
		if !ok || c != credential || p.Identity != peer.Identity {
			return errPeerWorkScope
		}
		return nil
	}
	if !ok || allowed() != nil {
		return mark(errPeerWorkScope)
	}
	rpc := func(operation string) (plane.PeerWorkReceipt, error) {
		r, e := s.fetchPeerWorkReply(ctx, peer, credential, operation, a.PeerExecution.Envelope)
		if allowed() != nil {
			return r, errPeerWorkScope
		}
		return r, e
	}
	reply, err := rpc("status")
	if err != nil {
		return mark(err)
	}
	a, err = s.sessionCoord.service.RecordPeerWorkReply(a.Authority, a.Owner, a.ID, a.PeerExecution.Route, reply)
	if err != nil {
		return a, err
	}
	if reply.State != "absent" || a.State != "peer-pending" || a.PeerExecution.Transport == "history-changed" {
		return a, nil
	}
	parent, proof, err := s.peerWorkSourceContext(ctx, a)
	if err != nil {
		return a, evaluatorRefused("Selected peer retained; the original source is inactive, changed, or its frozen commit is unavailable. No admission sent.")
	}
	if allowed() != nil || parent.assert() != nil {
		return mark(errPeerWorkScope)
	}
	a, err = s.sessionCoord.service.BeginPeerWorkAdmission(a.Authority, a.Owner, a.ID, a.PeerExecution.Route, parent.input, proof)
	if err != nil {
		return a, err
	}
	if allowed() != nil || parent.assert() != nil || time.Now().After(proof.ExpiresAt) {
		return mark(errPeerWorkScope)
	}
	reply, err = rpc("admit")
	if err != nil {
		return mark(err)
	}
	return s.sessionCoord.service.RecordPeerWorkReply(a.Authority, a.Owner, a.ID, a.PeerExecution.Route, reply)
}
