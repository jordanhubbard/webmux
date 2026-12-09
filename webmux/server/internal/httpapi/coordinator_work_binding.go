package httpapi

import (
	"context"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// An incoming thread is only a hint. The callback authorizes that exact enrolled
// native goal and original directory before routing a fixed signing challenge.
// The broker verifies the signature against its authenticated invocation key and
// repeats the live wrapper challenge before publishing the worker source.
func (s *Server) observeWorkerSource(ctx context.Context, owner string, worker plane.Ref, invocation, candidate string) (session.WorkSource, *plane.WorkNativeIdentity, error) {
	node, err := s.coordinationNode()
	if err != nil || worker.Node != node || worker.Owner != owner || !s.coordinatorEnabled() {
		return session.WorkSource{}, nil, plane.ErrUnauthorized
	}
	var bound *plane.WorkNativeIdentity
	source, err := s.sessions.ObserveBoundWorkSource(ctx, owner, worker.Session, invocation, candidate, func(ctx context.Context, observed recovery.WorkSourceSnapshot, nonce string) (workerbinding.Proof, error) {
		native, err := s.nativeSourceForRuntime(ctx, owner, observed.CLI, candidate, false)
		if err != nil || !native.task.Goal || native.task.WorkerBinding == nil || native.input.ExecutionHost != node || native.input.Project == nil {
			return workerbinding.Proof{}, session.ErrWorkSourceUnavailable
		}
		project, err := plane.InspectRepository(ctx, observed.Directory)
		if err != nil || project == nil || project.ID != native.input.Project.ID || project.Worktree != native.input.Project.Worktree || native.assert() != nil {
			return workerbinding.Proof{}, session.ErrWorkSourceUnavailable
		}
		server := observed.MCPServer
		if server == "" { // Existing wrappers retain their original registration.
			server = coordinationclient.NativeMCPServerName(worker, invocation)
		}
		proof, err := native.task.WorkerBinding(ctx, server, observed.MCPPublicKey, invocation, nonce)
		if err != nil || native.assert() != nil {
			return workerbinding.Proof{}, session.ErrWorkSourceUnavailable
		}
		bound = workNativeIdentity(native)
		return proof, nil
	})
	return source, bound, err
}

func (s *Server) boundWorkerNativeSource(ctx context.Context, owner string, live session.WorkSource, bound *plane.WorkNativeIdentity) (coordinatorNativeSource, error) {
	native, err := s.workerNativeSource(ctx, owner, live)
	if bound != nil && (err != nil || *workNativeIdentity(native) != *bound) {
		return coordinatorNativeSource{}, plane.ErrAssignmentConflict
	}
	return native, err
}
