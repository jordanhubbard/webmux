package httpapi

import (
	"net/http"
	"strconv"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

type coordinatorWorkProposal struct {
	Session string          `json:"session_id"`
	Key     string          `json:"work_key"`
	Scope   string          `json:"scope"`
	Needs   plane.WorkNeeds `json:"needs"`
}

func (s *Server) registerCoordinatorWork(mux *router) {
	mux.Handle("GET /api/coordinator/assignments", s.protected(false, s.coordinatorHandler(s.getCoordinatorWork)))
	mux.Handle("POST /api/coordinator/assignments", s.protected(false, s.coordinatorHandler(s.proposeCoordinatorWork)))
}

func (s *Server) getCoordinatorWork(w http.ResponseWriter, r *http.Request, owner string) {
	for key := range r.URL.Query() {
		if key != "project" && key != "cursor" && key != "limit" {
			writeError(w, 400, "Unexpected assignment query")
			return
		}
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, 400, "limit must be between 1 and 100")
			return
		}
		limit = value
	}
	node, err := s.coordinationNode()
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	view, err := s.sessionCoord.service.WorkInventory(node, owner, r.URL.Query().Get("project"), r.URL.Query().Get("cursor"), limit)
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, view)
}

// This owner request authorizes a proposed independent work unit. Only the
// execution-host adapter supplies the current native parent and source digest;
// the request cannot select a worker, impersonate a parent, or start execution.
func (s *Server) proposeCoordinatorWork(w http.ResponseWriter, r *http.Request, owner string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected assignment query")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var input coordinatorWorkProposal
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	if err := plane.ValidateWorkRequest(input.Key, input.Scope, input.Needs); err != nil {
		s.workAssignmentError(w, err)
		return
	}
	if !workScopeDeliverable(input.Scope) {
		writeError(w, 400, "The complete work scope exceeds the native delivery bound.")
		return
	}
	ctx, cancel, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	defer cancel()
	source, ok, err := s.coordinatorNativeReference(ctx, owner, input.Session)
	if !ok || err != nil || source.spec.ScopeKind != "" || source.spec.Runtime != "codex" {
		writeError(w, 409, "Select an enrolled local native task with verified execution scope.")
		return
	}
	contextProof, err := plane.InspectWorkContext(ctx, source.input.MemberInput, s.store.Home, source.input.ExecutionHost == source.node)
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	if source.assert() != nil || !s.coordinatorEnabled() {
		writeError(w, 409, "Native task access changed before proposal")
		return
	}
	// An interrupted proposal can leave a truthful adopted parent, never a
	// dispatched worker. The same work key reuses that registration on retry.
	requestID := "work-proposal-" + evaluatorDigest(input.Session+"\x00"+input.Key)
	parent, err := s.registerNativeCoordinatorTask(owner, requestID, "", source)
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	if source.assert() != nil || ctx.Err() != nil || time.Now().After(contextProof.ExpiresAt) {
		writeError(w, 409, "Native task or committed inputs changed before proposal")
		return
	}
	assignment, err := s.sessionCoord.service.ProposeNativeWork(source.node, owner, plane.WorkSpec{Key: input.Key, Parent: parent.Task.ID, Scope: input.Scope, ContextDigest: contextProof.ContextDigest, Needs: input.Needs}, source.input, contextProof)
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.wakeWorkReviewer(owner)
	writeJSON(w, 200, assignment)
}
