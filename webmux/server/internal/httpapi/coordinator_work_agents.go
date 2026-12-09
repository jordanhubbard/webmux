package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (s *Server) workAssignmentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrWorkSourceUnavailable):
		writeJSON(w, 409, map[string]string{"error": "worker_source_unavailable", "detail": err.Error()})
	case errors.Is(err, plane.ErrCapacity), errors.Is(err, plane.ErrAssignmentConflict), errors.Is(err, plane.ErrRepository):
		writeError(w, 409, err.Error())
	default:
		s.coordinatorTaskError(w, err)
	}
}

// These metadata operations do not create work or dispatch terminal/native
// input. Fresh provider/Git reads happen outside broker/ledger admission locks.
func (s *Server) coordinationWorkAgent(w http.ResponseWriter, r *http.Request, node string, ref plane.Ref, token string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.requireCoordinator(w) {
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected assignment query")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var offer struct {
		Available *bool `json:"available"`
		Seconds   int   `json:"seconds"`
	}
	var report plane.WorkReport
	switch r.URL.Path {
	case "/availability":
		if !decodeEvaluatorJSON(w, r, &offer) {
			return
		}
		if offer.Available == nil {
			writeError(w, 400, "available is required")
			return
		}
		if offer.Seconds == 0 {
			offer.Seconds = 120
		}
		if offer.Seconds < 15 || offer.Seconds > 120 {
			writeError(w, 400, "seconds must be from 15 to 120")
			return
		}
	case "/assignments/report":
		if !decodeEvaluatorJSON(w, r, &report) {
			return
		}
		if err := report.Validate(); err != nil {
			s.workAssignmentError(w, err)
			return
		}
	default:
		writeError(w, 404, "Assignment operation unavailable")
		return
	}
	ctx, cancel, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	defer cancel()
	bounded, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	ctx = bounded
	// Authorize against the current broker before probing even an owned path.
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		_, e := s.sessionCoord.service.LocalWork(node, token, inputs, 0)
		return e
	})
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	source, bound, e := s.observeWorkerSource(ctx, ref.Owner, ref, r.Header.Get(coordinationclient.WorkerInstanceHeader), r.Header.Get(coordinationclient.NativeCandidateHeader))
	if e != nil {
		s.workAssignmentError(w, e)
		return
	}
	observed := source.Session
	nativeProof := plane.WorkerContext{Instance: source.Instance, BrokerRun: source.BrokerRun, Ref: ref, Local: coordinationLocal(observed), ObservedAt: source.ObservedAt, ExpiresAt: source.ObservedAt.Add(10 * time.Second)}
	proof := &nativeProof
	if r.URL.Path == "/availability" || report.Action == "acknowledge" || report.Action == "running" {
		s.refreshCoordinationBindings(ctx, []session.Session{observed})
		inputs := s.coordinationInputs(node, []session.Session{observed})
		if len(inputs) != 1 || inputs[0].Ref != ref {
			s.workAssignmentError(w, plane.ErrUnauthorized)
			return
		}
		contextProof, e := plane.InspectWorkContext(ctx, inputs[0], s.store.Home, coordinationLocal(observed))
		if e != nil {
			s.workAssignmentError(w, e)
			return
		}
		contextProof.Instance = source.Instance
		contextProof.BrokerRun = source.BrokerRun
		contextProof.ObservedAt = source.ObservedAt
		contextProof.ExpiresAt = source.ObservedAt.Add(10 * time.Second)
		proof = &contextProof
	}
	proof.Invocation = source.Invocation
	// A metadata-only offer remains useful when enrollment is unavailable, but
	// it cannot pass execution admission. Worker reports require an exact bound
	// native goal in addition to their session capability and live invocation.
	nativeSource, nativeErr := s.boundWorkerNativeSource(ctx, ref.Owner, source, bound)
	if bound != nil && nativeErr != nil {
		s.workAssignmentError(w, nativeErr)
		return
	}
	if nativeErr == nil && (r.URL.Path != "/availability" || nativeSource.canMessage && nativeSource.task.canSteerWork()) {
		proof.Native = workNativeIdentity(nativeSource)
	}
	var response any
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		if proof.Native != nil && nativeSource.assert() != nil {
			return plane.ErrAssignmentConflict
		}
		if r.URL.Path == "/availability" {
			value, e := s.sessionCoord.service.OfferWork(node, token, inputs, *proof, *offer.Available, offer.Seconds)
			response = value
			return e
		}
		value, e := s.sessionCoord.service.ReportWork(node, token, inputs, proof, report)
		response = value
		return e
	})
	if err != nil {
		s.workAssignmentError(w, err)
		return
	}
	if ctx.Err() != nil {
		return
	}
	if r.URL.Path == "/availability" && *offer.Available && proof.Native != nil {
		s.wakeWorkReviewer(ref.Owner)
	}
	writeJSON(w, 200, response)
}
