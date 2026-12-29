package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/agent"
	"github.com/jordanhubbard/webmux/server/internal/config"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (s *Server) sessionError(w http.ResponseWriter, err error, message string) {
	var validation *config.ValidationError
	var access *agent.AccessError
	switch {
	case errors.As(err, &access):
		writeError(w, access.Status, access.Message)
	case errors.Is(err, session.ErrNotFound):
		writeError(w, 404, "Session not found")
	case errors.Is(err, session.ErrRecoveryConflict), errors.Is(err, session.ErrLocalStopRequired), errors.Is(err, session.ErrExternalTmuxReview):
		writeError(w, 409, err.Error())
	case errors.As(err, &validation):
		writeError(w, 400, validation.Error())
	case errors.Is(err, session.ErrClosed):
		writeError(w, 503, "Server is shutting down")
	default:
		s.logger.Error(message, "error", err)
		writeError(w, 500, message)
	}
}

func (s *Server) stopLocalSession(w http.ResponseWriter, r *http.Request, owner string) {
	var input session.LocalStopRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result, err := s.sessions.StopLocal(ctx, owner, r.PathValue("id"), input)
	if err != nil {
		s.sessionError(w, err, "Could not confirm the original local stop")
		return
	}
	status := http.StatusOK
	if result.Outcome != "stopped" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, result)
}
func (s *Server) listSessions(w http.ResponseWriter, r *http.Request, owner string) {
	writeJSON(w, 200, s.sessions.List(owner))
}
func (s *Server) getSession(w http.ResponseWriter, r *http.Request, owner string) {
	value, err := s.sessions.Get(owner, r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err, "Failed to get session")
		return
	}
	if r.URL.Query().Get("review_local_stop") == "true" {
		value = s.sessions.ReviewLocalStop(r.Context(), value)
	}
	writeJSON(w, 200, value)
}

func (s *Server) getSessionRecovery(w http.ResponseWriter, r *http.Request, owner string) {
	read := s.sessions.Recovery
	summary := r.URL.Query().Get("view") == "summary"
	if summary {
		read = s.sessions.RecoverySummary
	}
	value, err := read(owner, r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err, "Failed to read session recovery")
		return
	}
	s.managedSourceReview(r.Context(), owner, &value, !summary)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, value)
}

func (s *Server) recoverSession(w http.ResponseWriter, r *http.Request, owner string) {
	if _, err := s.sessions.Get(owner, r.PathValue("id")); err != nil {
		s.sessionError(w, err, "Failed to recover session")
		return
	}
	var input session.RecoveryRequest
	if !decodeJSON(w, r, &input) {
		return
	}

	if input.Kind != "native" && input.Kind != "native-picker" && input.Kind != "shell" && input.Kind != "replay" && input.Kind != "restart" {
		writeError(w, http.StatusConflict, "Unsupported recovery action. Review this session and use an available WebMux recovery action.")
		return
	}
	value, err := s.sessions.Recover(owner, r.PathValue("id"), input)
	if err != nil {
		if errors.Is(err, session.ErrRecoveryPreviewStale) {
			writeJSON(w, http.StatusConflict, map[string]string{
				"error": "Recovery state changed. Click Recover to try again.",
				"code":  "recovery-preview-stale",
			})
			return
		}
		s.sessionError(w, err, "Failed to recover session")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	status := 200
	if value.Outcome == "uncertain" {
		status = 202
	}
	writeJSON(w, status, value)
}

func (s *Server) patchRecovery(w http.ResponseWriter, r *http.Request, owner string) {
	var input struct {
		AutoResume *bool `json:"auto_resume"`
	}
	if _, err := s.sessions.Get(owner, r.PathValue("id")); err != nil {
		s.sessionError(w, err, "Failed to update recovery")
		return
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.AutoResume == nil {
		writeError(w, 400, "auto_resume is required")
		return
	}
	if err := s.sessions.SetAutoRecovery(owner, r.PathValue("id"), *input.AutoResume); err != nil {
		s.sessionError(w, err, "Failed to update recovery")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]bool{"auto_resume": *input.AutoResume})
}
func (s *Server) createSession(w http.ResponseWriter, r *http.Request, owner string) {
	var input session.CreateRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	value, err := s.sessions.Create(owner, input)
	if err != nil {
		s.sessionError(w, err, "Failed to create session")
		return
	}
	writeJSON(w, 201, value)
}
func (s *Server) patchSession(w http.ResponseWriter, r *http.Request, owner string) {
	if _, err := s.sessions.Get(owner, r.PathValue("id")); err != nil {
		s.sessionError(w, err, "Failed to update session")
		return
	}
	var input session.Patch
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.HostID != nil {
		current, err := s.sessions.Get(owner, r.PathValue("id"))
		if err != nil {
			s.sessionError(w, err, "Failed to associate host")
			return
		}
		var hosts hostsConfig
		if err := s.store.ReadConfig("hosts.yaml", &hosts); err != nil {
			s.internalError(w, err)
			return
		}
		match := false
		for _, host := range hosts.Hosts {
			if host["id"] == *input.HostID && host["hostname"] == current.Hostname && host["username"] == current.Username && host["port"] == current.Port {
				match = true
				break
			}
		}
		if !match {
			writeError(w, 400, "Saved host must match this SSH session's hostname, account and port")
			return
		}
	}
	value, err := s.sessions.Patch(owner, r.PathValue("id"), input)
	if err != nil {
		s.sessionError(w, err, "Failed to update session")
		return
	}
	writeJSON(w, 200, value)
}
func (s *Server) reconnectSession(w http.ResponseWriter, r *http.Request, owner string) {
	value, err := s.sessions.Get(owner, r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err, "Failed to reconnect session")
		return
	}
	var input struct {
		Password          string `json:"password"`
		ExternalSelection string `json:"externalSelection"`
		OnlyIfInactive    bool   `json:"onlyIfInactive"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.OnlyIfInactive && (input.Password != "" || input.ExternalSelection != "") {
		writeError(w, http.StatusBadRequest, "Recovery does not accept a password or an external attachment selection")
		return
	}
	if value.ManagedThread != "" {
		if input.Password != "" || input.ExternalSelection != "" {
			writeError(w, 400, "Managed attachments do not accept SSH credentials or external selections")
			return
		}
		var recoverPane *session.Session
		if input.OnlyIfInactive {
			recoverPane = &value
		}
		s.attachManagedThreadResponse(w, r, owner, value.ManagedThread, recoverPane)
		return
	}

	if value.HasSavedFields() && !session.ExternalTmuxAttach(value.ExecArgv) {
		writeError(w, http.StatusConflict, "This saved attachment is not supported. Its current process and protocol have not been verified. Review its destination before attaching manually. Nothing was launched or stopped.")
		return
	}
	if len(input.ExternalSelection) > 64 || (input.ExternalSelection != "" && !value.HasSavedFields()) {
		writeError(w, http.StatusBadRequest, "Unexpected external attachment selection")
		return
	}
	if !value.HasSavedFields() && !input.OnlyIfInactive {
		s.handoffs.End(owner, value.ID)
	}
	if input.OnlyIfInactive {
		value, err = s.sessions.ReconnectInactive(owner, value.ID, func() { s.handoffs.End(owner, r.PathValue("id")) })
	} else {
		value, err = s.sessions.Reconnect(owner, value.ID, input.Password, input.ExternalSelection)
	}
	if err != nil {
		s.sessionError(w, err, "Failed to reconnect session")
		return
	}
	if value.HasSavedFields() && !input.OnlyIfInactive {
		s.handoffs.End(owner, value.ID)
	}
	writeJSON(w, 200, value)
}

func (s *Server) externalAttachmentPreview(w http.ResponseWriter, r *http.Request, owner string) {
	w.Header().Set("Cache-Control", "no-store")
	value, err := s.sessions.ExternalTmuxPreview(r.Context(), owner, r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err, "Could not inspect the external attachment")
		return
	}
	writeJSON(w, http.StatusOK, value)
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request, owner string) {
	started := time.Now()
	remove := s.sessions.Delete
	if r.URL.Query().Get("preserve_recovery") == "true" {
		remove = s.sessions.DeleteWindow
	}
	if err := remove(owner, r.PathValue("id")); err != nil {
		if errors.Is(err, session.ErrRecoveryWaiting) {
			writeJSON(w, http.StatusConflict, map[string]string{
				"code": "session-recovery-waiting", "error": err.Error(),
			})
			return
		}
		if errors.Is(err, session.ErrWindowKeepsSession) {
			writeJSON(w, http.StatusConflict, map[string]string{
				"code": "session-window-keeps-terminal", "error": err.Error(),
			})
			return
		}
		s.sessionError(w, err, "Failed to delete session")
		return
	}
	deleted := time.Now()
	s.handoffs.End(owner, r.PathValue("id"))
	handoffsEnded := time.Now()
	s.browsers.End(r.PathValue("id"))
	s.logger.DebugContext(r.Context(), "session deletion HTTP phases",
		"broker_ns", deleted.Sub(started).Nanoseconds(),
		"handoff_end_ns", handoffsEnded.Sub(deleted).Nanoseconds(),
		"browser_end_ns", time.Since(handoffsEnded).Nanoseconds())
	w.WriteHeader(204)
}
