package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

const coordinationMigrationPath = "/api/federation/coordination/migration"

type migrationPeerRequest struct {
	Operation string                  `json:"operation"`
	Proposal  plane.MigrationProposal `json:"proposal"`
}
type migrationPeerView struct {
	Contract string `json:"contract"`
	ID       string `json:"id"`
	Task     string `json:"original_task_id"`
	Node     string `json:"node"`
	Owner    string `json:"owner"`
	State    string `json:"state"`
	Context  string `json:"prepared_context_sha256"`
}

func (v migrationPeerView) valid(p plane.MigrationProposal) bool {
	if !p.Valid() || v.Contract != "webmux-migration-intake/v1" || v.ID != p.ID || v.Task != p.Task || v.Node != p.Route.Node || v.Owner != p.Owner || !validNodeHex(v.Context, 32) {
		return false
	}
	switch v.State {
	case "receiver-configured", "reserved", "prepare-pending", "prepared", "start-pending", "active", "finalize-pending", "finalize-capture-pending", "result-sealed", "closed":
		return true
	}
	return false
}
func (s *Server) migrationIncomingRoute(owner string, grant serverGrant) (plane.HandoffSourceRoute, error) {
	d, err := s.serverDirectory()
	if err != nil {
		return plane.HandoffSourceRoute{}, err
	}
	for _, peer := range d.Servers {
		if peer.CoordinationHandoff && peer.CoordinationOwner == owner && validNodePin(peer.Identity) && peer.Identity.NodeID == grant.SourceNode && peer.Identity.Owner == grant.SourceOwner {
			route := plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}
			if _, _, ok := s.handoffSourceConnection(owner, route); ok {
				return route, nil
			}
		}
	}
	return plane.HandoffSourceRoute{}, errPeerHandoffScope
}
func (s *Server) receiveMigration(w http.ResponseWriter, r *http.Request, owner string) {
	// No effect lock spans reciprocal peer requests. Epoch/profile/policy guards
	// recheck effects, so a pending config writer cannot deadlock reverse readback.
	if !s.requireCoordinator(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !grant.Coordination || !grant.CoordinationHandoff || r.TLS == nil || !plane.ValidSenderScope(grant.SourceNode, grant.SourceOwner) {
		writeError(w, 403, "This HTTPS grant does not permit migration intake")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var q migrationPeerRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if r.URL.RawQuery != "" || d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || !q.Proposal.Valid() || (q.Operation != "preflight" && q.Operation != "advance") {
		writeError(w, 400, "Expected a bounded migration proposal")
		return
	}
	p := q.Proposal
	node, err := s.coordinationNode()
	if err != nil || p.Owner != owner || p.Source.Owner != grant.SourceOwner || p.Source.Node != grant.SourceNode || p.Route.Node != node {
		s.peerWorkError(w, plane.ErrUnauthorized)
		return
	}
	route, err := s.migrationIncomingRoute(owner, grant)
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	policy, err := handoffpolicy.Load(s.store, owner)
	if err != nil || !policy.Allows(route.Peer, true) {
		s.peerWorkError(w, handoffpolicy.ErrDenied)
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	current := func() error {
		g, ok := s.federationGrant(r)
		if !ok || g != grant || ctx.Err() != nil {
			return plane.ErrUnauthorized
		}
		fresh, err := handoffpolicy.Load(s.store, owner)
		if err != nil || fresh.Revision != policy.Revision || !fresh.Allows(route.Peer, true) {
			return handoffpolicy.ErrDenied
		}
		latest, err := s.migrationIncomingRoute(owner, grant)
		if err != nil || latest != route {
			return errPeerHandoffScope
		}
		return nil
	}
	reply, err := s.advanceIncomingMigration(ctx, owner, q, route, current)
	if err != nil {
		if current() != nil {
			s.peerWorkError(w, plane.ErrUnauthorized)
			return
		}
		s.peerWorkError(w, err)
		return
	}
	if current() != nil {
		s.peerWorkError(w, plane.ErrUnauthorized)
		return
	}
	writeJSON(w, 200, reply)
}
func (s *Server) requestMigrationIntake(ctx context.Context, owner string, p plane.MigrationProposal, operation string, current func() error) (migrationPeerView, error) {
	var out migrationPeerView
	if !p.Valid() || current == nil || current() != nil {
		return out, errPeerHandoffScope
	}
	raw, err := json.Marshal(migrationPeerRequest{Operation: operation, Proposal: p})
	if err != nil {
		return out, err
	}
	limit := 8 * time.Second
	if operation == "advance" {
		limit = 2 * time.Minute
	}
	response, close, err := s.requestMigrationPeerBody(ctx, owner, p.Route, coordinationMigrationPath, raw, limit)
	if err != nil {
		return out, err
	}
	defer close()
	defer response.Body.Close()
	raw, err = io.ReadAll(io.LimitReader(response.Body, (16<<10)+1))
	if err != nil || len(raw) > 16<<10 || current() != nil {
		return out, errPeerHandoffScope
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil || decoder.Decode(new(any)) != io.EOF || !out.valid(p) {
		return migrationPeerView{}, errPeerHandoffScope
	}
	return out, nil
}

// Read the actual stopped original task after preflight; no caller-supplied
// fence/checkpoint/stop assertions are needed or accepted by intake-status.
func (s *Server) fetchMigrationSource(ctx context.Context, owner string, p plane.MigrationProposal, route plane.HandoffSourceRoute) (plane.HandoffSnapshot, error) {
	var out plane.HandoffSnapshot
	q := handoffSourceRequest{Operation: "intake-status", Task: p.Task, Handoff: p.ID}
	response, close, err := s.requestHandoffSource(ctx, owner, route, q)
	if err != nil {
		return out, err
	}
	defer close()
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (128<<10)+1))
	if err != nil || len(raw) > 128<<10 {
		return out, errPeerHandoffScope
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || !q.matches(out) || !out.Valid(route.Node, route.Owner, p.Route.Node, owner) || !p.Matches(out.Task) || out.Task.Handoff.Destination != p.Destination || out.Task.Handoff.DestinationRoute != p.Route || out.Task.Handoff.AcceptancePolicy != p.Policy {
		return plane.HandoffSnapshot{}, errPeerHandoffScope
	}
	return out, nil
}
