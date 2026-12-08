package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

// No process adoption, workspace mutation, lease or model call occurs here.
// Only an already-owned original source may be proposed for migration.
func (s *Server) eligibleMigrationSource(owner string, source coordinatorNativeSource) error {
	if _, err := s.migrationProfileGuard(owner); err != nil {
		return err
	}
	claims, err := s.sessionCoord.service.ManagedExecutions(owner)
	if err != nil {
		return err
	}
	destinations, err := s.sessionCoord.service.DestinationHandoffs(owner)
	if err != nil {
		return err
	}
	for _, destination := range destinations {
		if destination.Thread == source.spec.NativeSession {
			return plane.ErrTaskConflict
		}
	} // Generation two is not qualified.
	for _, claim := range claims {
		if claim.Owner == owner && claim.Thread == source.spec.NativeSession && claim.NativeInstance == source.spec.NativeIncarnation && claim.SupervisorID != "" {
			return checkpoint.CheckSelfContainedGit(claim.Directory)
		}
	}
	return plane.ErrManagedExecutionConflict
}

func (s *Server) preflightMigrationWorkspace(ctx context.Context, owner string, source coordinatorNativeSource) error {
	if err := s.eligibleMigrationSource(owner, source); err != nil {
		return err
	}
	claims, err := s.sessionCoord.service.ManagedExecutions(owner)
	if err != nil {
		return err
	}
	for _, claim := range claims {
		if claim.Thread == source.spec.NativeSession && claim.NativeInstance == source.spec.NativeIncarnation {
			return checkpoint.PreflightWorkspace(ctx, claim.Directory, checkpoint.Limits{})
		}
	}
	return plane.ErrManagedExecutionConflict
}
