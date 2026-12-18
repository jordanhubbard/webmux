package httpapi

import (
	"context"
	"errors"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"net/http"
	"time"
)

var errManagedReviewNotIdle = errors.New("managed conversation still has work")

func (s *Server) registerManagedAttachments(mux *router) {
	mux.Handle("POST /api/coordinator/managed-threads/{id}/attach", s.protected(true, s.coordinatorHandler(s.attachManagedThread)))
}
func (s *Server) attachManagedThread(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected attachment query")
		return
	}
	var input struct{}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	s.attachManagedThreadResponse(w, r, owner, r.PathValue("id"), nil)
}
func (s *Server) attachManagedThreadResponse(w http.ResponseWriter, r *http.Request, owner, thread string, recoverPane *session.Session) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.migrationError(w, err)
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	pane, err := s.openManagedThreadPane(ctx, owner, thread, recoverPane)
	if err != nil {
		if errors.Is(err, errManagedReviewNotIdle) {
			writeError(w, http.StatusConflict, "The saved Codex task still has active or queued work. Its state was preserved.")
			return
		}
		if errors.Is(err, plane.ErrManagedExecutionConflict) || errors.Is(err, plane.ErrTaskConflict) || errors.Is(err, session.ErrManagedAttachment) {
			writeError(w, 409, "Input is fenced on this host. Check the job's migration status or reconnect on its current execution host.")
			return
		}
		s.migrationError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, pane)
}
