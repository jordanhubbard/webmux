//go:build !linux

package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func (*Server) advanceIncomingMigration(context.Context, string, migrationPeerRequest, plane.HandoffSourceRoute, func() error) (migrationPeerView, error) {
	return migrationPeerView{}, errCodexUnavailable
}

func (*Server) proposeManagedMigration(context.Context, string, string, string, string, bool, ...migrationProposalGuard) (plane.MigrationPlan, error) {
	return plane.MigrationPlan{}, errCodexUnavailable
}
func (*Server) advanceSourceMigration(context.Context, string, string) (plane.CoordinatorTask, error) {
	return plane.CoordinatorTask{}, errCodexUnavailable
}

func (*Server) migrationProfileGuard(string) (func() error, error) { return nil, errCodexUnavailable }
