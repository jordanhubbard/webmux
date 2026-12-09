package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

const coordinationWorkPath = "/api/federation/coordination/work"

type peerWorkExchange struct {
	Operation string                 `json:"operation"`
	Envelope  plane.PeerWorkEnvelope `json:"envelope"`
}

// A dedicated server grant authorizes one source node/account. The request
// never supplies native IDs, invocation credentials, metrics or source paths.
func (s *Server) exchangePeerWork(w http.ResponseWriter, r *http.Request, owner string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.requireCoordinator(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !grant.Coordination || !grant.CoordinationWork || r.TLS == nil || !plane.ValidSenderScope(grant.SourceNode, grant.SourceOwner) {
		writeError(w, 403, "This HTTPS server grant does not permit assignment coordination from the selected source")
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected assignment query")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var input peerWorkExchange
	// Keep the dedicated envelope bound: the settings decoder's 8 KiB limit
	// would reject a valid 8 KiB scope plus its immutable routing metadata.
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		jsonError(w, err)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, 400, "Invalid JSON request body")
		return
	}
	if input.Operation != "status" && input.Operation != "admit" && input.Operation != "cancel" || !input.Envelope.Valid() || input.Operation == "admit" && !workScopeDeliverable(input.Envelope.Spec.Scope) {
		writeError(w, 400, "Expected a bounded assignment status, admission or cancellation envelope")
		return
	}
	node, err := s.coordinationNode()
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	scope := plane.SenderScope{Node: grant.SourceNode, Owner: grant.SourceOwner, ReceiverOwner: owner}
	if !input.Envelope.Authorized(node, scope) {
		writeError(w, 403, "Assignment source or destination does not match this grant")
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	current := func() error {
		g, valid := s.federationGrant(r)
		if !valid || g != grant || ctx.Err() != nil {
			return plane.ErrUnauthorized
		}
		return nil
	}
	if err = current(); err != nil {
		s.peerWorkError(w, err)
		return
	}
	if input.Operation == "cancel" {
		if err = current(); err != nil {
			s.peerWorkError(w, err)
			return
		}
		reply, err := s.sessionCoord.service.ExchangePeerWork(node, scope, nil, "cancel", input.Envelope, nil, nil)
		if err == nil {
			err = current()
		}
		if err != nil {
			s.peerWorkError(w, err)
			return
		}
		writeJSON(w, 200, reply)
		return
	}
	// Read retained state before probing the worker. Lost admissions reconcile
	// even after the worker has disconnected, changed goal or finished its work.
	reply, err := s.sessionCoord.service.ExchangePeerWork(node, scope, nil, "status", input.Envelope, nil, nil)
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	if input.Operation == "status" || reply.State != "absent" {
		if err = current(); err != nil {
			s.peerWorkError(w, err)
			return
		}
		writeJSON(w, 200, reply)
		return
	}
	offer, err := s.sessionCoord.service.PeerWorkOfferRecord(node, scope, input.Envelope)
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	proof, native, err := s.workSourceProof(ctx, owner, offer.Worker, offer.Invocation, offer.Native.Session)
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	hardware := s.hardwareObservation()
	if hardware == nil {
		s.peerWorkError(w, plane.ErrCapacity)
		return
	}
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		if err := current(); err != nil {
			return err
		}
		if native.assert() == nil {
			var e error
			reply, e = s.sessionCoord.service.ExchangePeerWork(node, scope, inputs, "admit", input.Envelope, &proof, hardware)
			return e
		}
		return plane.ErrAssignmentConflict
	})
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	writeJSON(w, 200, reply)
}

func (s *Server) peerWorkError(w http.ResponseWriter, err error) {
	if writeMigrationPrerequisite(w, err) {
		return
	}
	switch {
	case errors.Is(err, handoffpolicy.ErrDenied):
		writeError(w, 403, "The owner migration policy does not permit this operation")
	case errors.Is(err, plane.ErrTaskAuthority):
		writeError(w, 409, "The destination project must be explicitly pinned to the authenticated source authority; no pin was changed")
	case errors.Is(err, plane.ErrUnauthorized):
		writeError(w, 401, "The peer assignment grant changed or is no longer authorized")
	default:
		s.workAssignmentError(w, err)
	}
}
