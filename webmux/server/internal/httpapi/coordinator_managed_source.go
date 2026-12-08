package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

type managedSourceRequest struct {
	Goal      string `json:"goal"`
	Budget    *int64 `json:"token_budget,omitempty"`
	Request   string `json:"request_id"`
	Directory string `json:"source_directory"`
}
type managedSourceContext struct {
	Contract   string               `json:"contract"`
	ID         string               `json:"id"`
	Owner      string               `json:"owner"`
	Node       string               `json:"node"`
	Request    managedSourceRequest `json:"request"`
	Worker     handoffpolicy.Worker `json:"worker"`
	Profile    string               `json:"profile_revision"`
	Policy     string               `json:"worker_configuration_revision"`
	Commit     string               `json:"commit"`
	Origin     string               `json:"origin"`
	Repository string               `json:"repository"`
}
type managedSourceView struct {
	Request     string   `json:"request_id"`
	Disposition string   `json:"disposition"`
	State       string   `json:"state"`
	Session     string   `json:"session_id,omitempty"`
	Directory   string   `json:"working_directory,omitempty"`
	Binary      string   `json:"binary,omitempty"`
	Arguments   []string `json:"arguments,omitempty"`
}

func (s *Server) managedSourceScope(owner string) (string, error) {
	node, e := s.coordinationNode()
	if e != nil {
		return "", e
	}
	return evaluatorDigest("webmux-managed-source/v1\n" + node + "\n" + owner), nil
}
func (s *Server) registerManagedSources(mux *router) {
	s.registerManagedAttachments(mux)
	mux.Handle("POST /api/coordinator/managed-sessions", s.protected(true, s.coordinatorHandler(s.createManagedSource)))
	mux.Handle("GET /api/coordinator/managed-sessions/{request}", s.protected(true, s.getManagedSource))
}
func validManagedSourceRequest(q managedSourceRequest) bool {
	return strings.TrimSpace(q.Goal) != "" && len(q.Goal) <= 4000 && (q.Budget == nil || *q.Budget > 0) && len(q.Request) >= 8 && len(q.Request) <= 128 && filepath.IsAbs(q.Directory) && filepath.Clean(q.Directory) == q.Directory && len(q.Directory) <= 4096
}
func (s *Server) createManagedSource(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected managed session query")
		return
	}
	var q managedSourceRequest
	if !decodeEvaluatorJSON(w, r, &q) {
		return
	}
	if !validManagedSourceRequest(q) {
		writeError(w, 400, "A request ID, original goal and canonical source repository directory are required")
		return
	}
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	ctx, stop, e := s.coordinatorContext(r.Context())
	if e != nil {
		s.migrationError(w, e)
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	scope, e := s.managedSourceScope(owner)
	if e != nil {
		s.migrationError(w, e)
		return
	}
	if prior, err := s.store.ReadOriginal(ctx, scope, q.Request); err == nil {
		if prior.Digest != migrationConfiguration(q) {
			writeError(w, 409, "This request ID already selects a different managed session")
			return
		}
		view, e := s.observeManagedSource(ctx, owner, prior)
		if e != nil {
			s.migrationError(w, e)
			return
		}
		writeJSON(w, 202, view)
		return
	} else if !errors.Is(err, storage.ErrOriginalNotFound) {
		s.migrationError(w, err)
		return
	}
	record, e := s.launchManagedSource(ctx, owner, scope, q)
	if e != nil {
		s.migrationError(w, e)
		return
	}
	view, e := s.observeManagedSource(ctx, owner, record)
	if e != nil {
		s.migrationError(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 202, view)
}
func (s *Server) getManagedSource(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected managed session query")
		return
	}
	scope, e := s.managedSourceScope(owner)
	if e != nil {
		s.migrationError(w, e)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	record, e := s.store.ReadOriginal(ctx, scope, r.PathValue("request"))
	if errors.Is(e, storage.ErrOriginalNotFound) {
		writeError(w, 404, "Managed session request not found")
		return
	}
	if e != nil {
		s.migrationError(w, e)
		return
	}
	view, e := s.observeManagedSource(ctx, owner, record)
	if e != nil {
		s.migrationError(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, view)
}
func decodeManagedSource(owner, scope string, record storage.OriginalAdmission) (managedSourceContext, error) {
	var c managedSourceContext
	if json.Unmarshal([]byte(record.Context), &c) != nil || c.Contract != "webmux-managed-source/v1" || c.Owner != owner || c.ID != evaluatorDigest(scope+"\n"+record.RequestID) || c.Request.Request != record.RequestID || !validManagedSourceRequest(c.Request) || record.Digest != migrationConfiguration(c.Request) || record.Scope != scope || len(c.Commit) != 40 && len(c.Commit) != 64 {
		return c, storage.ErrOriginalConflict
	}
	return c, nil
}
