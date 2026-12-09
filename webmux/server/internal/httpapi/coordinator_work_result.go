package httpapi

import (
	"context"
	"net/http"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// Result access verifies the live native parent but deliberately does not apply
// worker execution's clean-input requirement to a parent doing its own edits.
func (s *Server) coordinationWorkResult(w http.ResponseWriter, r *http.Request, node string, ref plane.Ref, capability string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.requireCoordinator(w) {
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected source result query")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var query plane.WorkResultQuery
	var decision plane.WorkResultDecision
	deciding := r.URL.Path == "/work/decision"
	if deciding {
		if !decodeEvaluatorJSON(w, r, &decision) {
			return
		}
		if err := decision.Validate(); err != nil {
			s.workAssignmentError(w, err)
			return
		}
		query.Key = decision.Key
	} else {
		if !decodeEvaluatorJSON(w, r, &query) {
			return
		}
		if query.Validate() != nil {
			writeError(w, 400, "work_key is required and limited to 128 bytes")
			return
		}
	}
	ctx, cancel, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	defer cancel()
	ctx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		_, e := s.sessionCoord.service.LocalWork(node, capability, inputs, 0)
		return e
	})
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	live, bound, err := s.observeWorkerSource(ctx, ref.Owner, ref, r.Header.Get(coordinationclient.WorkerInstanceHeader), r.Header.Get(coordinationclient.NativeCandidateHeader))
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	native, err := s.boundWorkerNativeSource(ctx, ref.Owner, live, bound)
	if err != nil || native.input.Project == nil || !coordinationLocal(live.Session) {
		s.workAssignmentError(w, plane.ErrAssignmentConflict)
		return
	}
	s.refreshCoordinationBindings(ctx, []session.Session{live.Session})
	proof := plane.WorkerContext{Invocation: live.Invocation, Native: workNativeIdentity(native), Instance: live.Instance, BrokerRun: live.BrokerRun, ObservedAt: live.ObservedAt, ExpiresAt: live.ObservedAt.Add(10 * time.Second), Worktree: native.input.Project.Worktree, Local: true, ExecutionHost: node, Ref: ref, Project: native.input.Project.ID}
	var result plane.WorkSourceResult
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		if ctx.Err() != nil || native.assert == nil || native.assert() != nil {
			return plane.ErrUnauthorized
		}
		if _, e := s.sessionCoord.service.LocalWork(node, capability, inputs, 0); e != nil {
			return e
		}
		parent, e := s.sessionCoord.service.RefreshNativeTaskRecord(node, ref.Owner, native.input, native.spec)
		if e != nil {
			return e
		}
		if parent.ID == "" {
			return plane.ErrAssignmentConflict
		}
		if deciding {
			result, e = s.sessionCoord.service.DecideWorkResult(node, capability, inputs, proof, native.input, parent.ID, decision)
		} else {
			result, e = s.sessionCoord.service.SourceWorkResult(node, capability, inputs, proof, native.input, parent.ID, query.Key)
		}
		return e
	})
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	writeJSON(w, 200, result)
}
