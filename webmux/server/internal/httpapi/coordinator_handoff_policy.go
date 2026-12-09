package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"

	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

type handoffPolicyView struct {
	handoffpolicy.View
	Supported bool   `json:"managed_linux_supported"`
	Path      string `json:"path"`
}

func (s *Server) registerHandoffPolicy(mux *router) {
	// Validation argv executes as the service account: editing it requires the
	// same administrator authority as native profile/provider configuration.
	mux.Handle("GET /api/coordinator/migration-policy", s.protected(true, s.getHandoffPolicy))
	mux.Handle("PUT /api/coordinator/migration-policy", s.protected(true, s.putHandoffPolicy))
}
func policyView(v handoffpolicy.View) handoffPolicyView {
	return handoffPolicyView{View: v, Supported: runtime.GOOS == "linux", Path: "config/" + handoffpolicy.File}
}
func (s *Server) getHandoffPolicy(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected migration policy query")
		return
	}
	v, err := handoffpolicy.Load(s.store, owner)
	if err != nil {
		writeError(w, 503, "Migration policy cannot be read; repair config/handoff.yaml")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, policyView(v))
}
func (s *Server) putHandoffPolicy(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected migration policy query")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 160<<10)
	var input handoffpolicy.View
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		jsonError(w, err)
		return
	}
	if decoder.Decode(new(any)) != io.EOF {
		writeError(w, 400, "Invalid JSON request body")
		return
	}
	s.operation.effects.Lock()
	defer s.operation.effects.Unlock()
	v, err := handoffpolicy.Update(s.store, owner, input.Revision, input.Policy)
	if err != nil {
		if errors.Is(err, handoffpolicy.ErrChanged) {
			writeError(w, 409, err.Error())
		} else {
			writeError(w, 400, err.Error())
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, policyView(v))
}
