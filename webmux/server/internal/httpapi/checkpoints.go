package httpapi

import (
	"net/http"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (s *Server) listCheckpoints(w http.ResponseWriter, r *http.Request, owner string) {
	value, err := s.sessions.Checkpoints(owner, r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err, "Could not read checkpoints")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, value)
}

func (s *Server) editCheckpoint(w http.ResponseWriter, r *http.Request, owner string) {
	var input struct {
		Name string `json:"name"`
	}
	deletePoint := r.Method == http.MethodDelete
	if !deletePoint && !decodeJSON(w, r, &input) {
		return
	}
	if err := s.sessions.EditCheckpoint(owner, r.PathValue("id"), r.PathValue("checkpoint"), input.Name, deletePoint); err != nil {
		s.sessionError(w, err, "Could not update checkpoint")
		return
	}
	s.listCheckpoints(w, r, owner)
}

func (s *Server) restoreCheckpoint(w http.ResponseWriter, r *http.Request, owner string) {
	var input session.RecoveryRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	result, err := s.sessions.RestoreCheckpoint(owner, r.PathValue("id"), r.PathValue("checkpoint"), input)
	if err != nil {
		s.sessionError(w, err, "Could not restore checkpoint")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}
