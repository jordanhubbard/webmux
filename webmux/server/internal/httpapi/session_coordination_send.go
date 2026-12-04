package httpapi

import (
	"context"
	"time"

	"net/http"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// sendSessionCoordinationMessage serves POST /api/session-coordination/messages.
// An authenticated owner (an external agent, script or the CLI) leaves a durable
// message in the inbox of one of that owner's own sessions. It never writes to
// the terminal; the session reads it with `webmux coordinate view`.
func (s *Server) sendSessionCoordinationMessage(w http.ResponseWriter, r *http.Request, owner string) {
	var request plane.Request
	if !decodeJSONLimit(w, r, &request, 16<<10) {
		return
	}
	if request.Action != "" && request.Action != "message" {
		s.coordinationError(w, plane.ErrInvalid)
		return
	}
	request.Action = "message"
	if request.Kind == "" {
		request.Kind = "message"
	}
	node, err := s.coordinationNode()
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	// A target on another host is delivered through that peer's federation grant.
	if request.Target != nil && request.Target.Node != node {
		result, status, message := s.sendRemoteOwnerMessage(r.Context(), owner, request)
		if status != 200 {
			writeError(w, status, message)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, result)
		return
	}
	snapshots, err := s.coordinationSnapshots()
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	own := []session.Session{}
	for _, snapshot := range snapshots {
		if snapshot.Owner == owner {
			own = append(own, snapshot)
		}
	}
	inspect, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	s.refreshCoordinationBindings(inspect, own)
	cancel()
	var result plane.Result
	var sent plane.Message
	err = s.sessions.WithCoordinationSnapshot(func(all []session.Session) error {
		var e error
		result, sent, e = s.sessionCoord.service.SendFromOwner(node, owner, s.coordinationInputs(node, all), request)
		return e
	})
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	if result.Status == "admitted" {
		s.publishCoordinationMessage(owner, sent.To.Session, "coordination.message", sent.ID, sent.State, sent.Kind)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}

// publishCoordinationMessage emits a content-free notice on the owner's event
// feed. Message text is never published.
func (s *Server) publishCoordinationMessage(owner, sessionID, typ, record, state, kind string) {
	data := map[string]any{"record_id": record, "state": state}
	if kind != "" {
		data["kind"] = kind
	}
	s.sessions.PublishOwnerEvent(owner, typ, sessionID, data)
}
