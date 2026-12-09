package httpapi

import (
	"net/http"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

// This callback is deliberately before directory inspection/provider RPC. The
// requesting native wrapper is already inside a provider call. Re-entering it
// here would deadlock, as would nesting the coordinator effect lock while an
// operating-mode writer waits for the original dispatch to finish.
func (s *Server) coordinationOpenCodePermit(w http.ResponseWriter, r *http.Request, node string, subject plane.Ref) {
	var permit plane.OpenCodeDispatchPermit
	if !decodeEvaluatorJSON(w, r, &permit) {
		return
	}
	if permit.Binding.Provider != subject || r.Header.Get(coordinationclient.WorkerInstanceHeader) != permit.Binding.Invocation {
		s.coordinationError(w, plane.ErrUnauthorized)
		return
	}
	current, err := s.sessions.Get(subject.Owner, subject.Session)
	if err != nil || current.State != "connected" || !coordinationLocal(current) || coordinationRef(node, current) != subject {
		s.coordinationError(w, plane.ErrUnauthorized)
		return
	}
	if err := s.sessionCoord.service.CheckOpenCodeDispatchPermit(node, subject.Owner, permit); err != nil {
		s.coordinationError(w, err)
		return
	}
	if !s.requireCoordinator(w) {
		return
	}
	writeJSON(w, 200, map[string]bool{"permitted": true})
}
