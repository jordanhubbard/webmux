package httpapi

import (
	"context"
	"os"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// managedSourceReview keeps completed source panes useful without opening a
// replacement worker or reading provider state on the destination host.
func (s *Server) managedSourceReview(ctx context.Context, owner string, view *session.RecoveryView, includeHistory bool) {
	if view.Live || view.LifecycleOwner != "managed-native" || !s.migrationOwnerAuthorized(owner) || !s.coordinatorEnabled() {
		return
	}
	profile, revision, err := s.codexRuntimeProfile(owner)
	if err != nil || profile.Version != 3 || !profile.ManagedExecutions ||
		profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) {
		return
	}
	pane, err := s.sessions.Get(owner, view.SessionID)
	if err != nil || pane.ManagedThread == "" {
		return
	}
	claim, err := s.sessionCoord.service.CompletedManagedSource(owner, pane.ManagedThread)
	if err != nil || pane.ManagedBinding != migrationConfiguration(claim) {
		return
	}
	var history string
	if includeHistory {
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		history, _ = handoffcheckpoint.ReviewRollout(readCtx, claim.NativeHome, claim.Thread, claim.Directory, claim.ThreadCreated)
		cancel()
	}
	current, currentRevision, err := s.codexRuntimeProfile(owner)
	if err != nil || currentRevision != revision || current.Version != 3 ||
		!s.migrationOwnerAuthorized(owner) || !s.coordinatorEnabled() || ctx.Err() != nil {
		return
	}
	fresh, err := s.sessions.Get(owner, view.SessionID)
	if err != nil || fresh.ManagedThread != pane.ManagedThread || fresh.ManagedBinding != pane.ManagedBinding ||
		fresh.State != "disconnected" {
		return
	}
	if latest, err := s.sessionCoord.service.CompletedManagedSource(owner, pane.ManagedThread); err != nil || latest != claim {
		return
	}
	view.ManagedReview = true
	view.Message = "The destination finished this task."
	view.History = history
	view.HistoryAvailable = history != ""
}
