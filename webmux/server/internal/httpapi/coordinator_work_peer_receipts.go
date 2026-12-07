package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// Status readback never depends on model tokens or an active original goal.
// It sends no work, resumes no thread, and never replaces a retained route.
func (s *Server) maintainPeerWorkReceipts(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	rows, err := s.sessionCoord.service.PendingPeerWork(node)
	if err != nil || len(rows) == 0 {
		return
	}
	for scanned := 0; scanned < min(4, len(rows)) && ctx.Err() == nil; scanned++ {
		i := s.sessionCoord.workPeerCursor % len(rows)
		s.sessionCoord.workPeerCursor = (i + 1) % len(rows)
		a := rows[i]
		if a.PeerExecution.Transport == "history-changed" || !s.workOwnerAuthorized(a.Owner) {
			continue
		}
		s.reconcilePeerWorkReceipt(ctx, a)
	}
}

func (s *Server) reconcilePeerWorkReceipt(parent context.Context, a plane.WorkAssignment) {
	if a.PeerExecution == nil {
		return
	}
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	ctx, stop, err := s.coordinatorContext(parent)
	if err != nil || !s.workOwnerAuthorized(a.Owner) {
		if stop != nil {
			stop()
		}
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	peer, credential, ok := s.peerWorkConnection(a)
	var updated plane.WorkAssignment
	if !ok {
		updated, err = s.sessionCoord.service.MarkPeerWorkTransport(a.Authority, a.Owner, a.ID, a.PeerExecution.Route, "authorization-unavailable")
	} else {
		var reply plane.PeerWorkReceipt
		reply, err = s.fetchPeerWorkReply(ctx, peer, credential, "status", a.PeerExecution.Envelope)
		// A reply arriving after local grant withdrawal/credential rotation is
		// not applied under the old permission. The retained route stays fixed.
		currentPeer, currentCredential, current := s.peerWorkConnection(a)
		if !current || currentCredential != credential || currentPeer.Identity != peer.Identity || !s.workOwnerAuthorized(a.Owner) {
			err = errPeerWorkScope
		}
		if err == nil {
			updated, err = s.sessionCoord.service.RecordPeerWorkReply(a.Authority, a.Owner, a.ID, a.PeerExecution.Route, reply)
		} else {
			state := "uncertain"
			if errors.Is(err, errPeerWorkScope) {
				state = "authorization-unavailable"
			}
			updated, err = s.sessionCoord.service.MarkPeerWorkTransport(a.Authority, a.Owner, a.ID, a.PeerExecution.Route, state)
		}
	}
	if err != nil || updated.PeerExecution == nil {
		return
	}
	// Audit only changes, with no worker-authored result in steering input.
	// Ordinary source result access/validation handles the reported bytes.
	view := struct {
		State              string `json:"state"`
		Transport          string `json:"transport"`
		Destination        string `json:"destination_assignment_id"`
		NativeStopped      bool   `json:"destination_stop_confirmed"`
		ExecutionAdmission bool   `json:"execution_admission"`
	}{updated.State, updated.PeerExecution.Transport, updated.PeerExecution.Envelope.DestinationID(), updated.StopEvidence != "", false}
	raw, _ := json.Marshal(view)
	engine, err := s.evaluatorFor(a.Owner)
	if err != nil {
		return
	}
	outcome := "deferred"
	if updated.PeerExecution.Transport == "current" {
		outcome = "acknowledged"
	} else if updated.PeerExecution.Transport == "uncertain" {
		outcome = "uncertain"
	}
	target := "work:peer:" + a.ID + ":" + updated.State + ":" + updated.PeerExecution.Transport
	_ = engine.RecordWorkNotification(target, "Read retained peer assignment status; no native steering input was sent.", string(raw), outcome)
}
