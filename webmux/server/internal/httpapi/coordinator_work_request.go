package httpapi

import (
	"context"
	"net/http"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

// Scoped intake cannot name a parent or worker. It derives its own native goal
// from the live invocation, independently verifies committed inputs, then checks
// the current capability/broker again when retaining the proposal. No model or
// native/terminal dispatch is performed here.
func (s *Server) coordinationWorkRequest(w http.ResponseWriter, r *http.Request, node string, ref plane.Ref, capability string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.requireCoordinator(w) {
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected work request query")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var input plane.WorkRequest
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
	ctx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	// Refuse stale/revoked capabilities before any provider or repository probe.
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		_, e := s.sessionCoord.service.LocalWork(node, capability, inputs, 0)
		return e
	})
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	caller, source, err := s.workSourceProof(ctx, ref.Owner, ref, r.Header.Get(coordinationclient.WorkerInstanceHeader), r.Header.Get(coordinationclient.NativeCandidateHeader))
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	nativeContext, err := plane.InspectWorkContext(ctx, source.input.MemberInput, s.store.Home, source.input.ExecutionHost == node)
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	var assignment plane.WorkAssignment
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		if ctx.Err() != nil || source.assert() != nil {
			return plane.ErrAssignmentConflict
		}
		if _, e := s.sessionCoord.service.LocalWork(node, capability, inputs, 0); e != nil {
			return e
		}
		parent, e := s.registerNativeCoordinatorTask(ref.Owner, "work-proposal-"+evaluatorDigest("codex:"+source.spec.NativeSession+"\x00"+input.Key), "", source)
		if e != nil {
			return e
		}
		assignment, e = s.sessionCoord.service.RequestNativeWork(node, capability, inputs, caller, plane.WorkSpec{Key: input.Key, Parent: parent.Task.ID, Scope: input.Scope, Needs: input.Needs, ContextDigest: nativeContext.ContextDigest}, source.input, nativeContext)
		return e
	})
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	s.wakeWorkReviewer(ref.Owner)
	writeJSON(w, 200, plane.RequestReceipt(assignment))
}
