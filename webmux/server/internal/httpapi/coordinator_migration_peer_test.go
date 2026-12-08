package httpapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func migrationProposalForPeer(t *testing.T, s *Server, peer serverPeer) plane.MigrationProposal {
	t.Helper()
	fixture := plane.New(t.TempDir())
	defer fixture.Close()
	original := reserveRoutingDestination(t, fixture, "intake-original").Source
	node, err := s.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	original.Spec.Original.Node = node
	p := plane.MigrationProposal{Contract: plane.MigrationProposalContract, Task: original.ID, Project: original.Project, Owner: "owner", Source: original.Spec.Original, Spec: original.Spec, Route: plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}, Policy: strings.Repeat("a", 64)}
	raw, _ := json.Marshal([]any{p.Task, p.Project, p.Owner, p.Source, p.Spec, p.Route, p.Policy, p.Automatic})
	p.ID = evaluatorDigest(string(raw))
	p.Destination = plane.Ref{Node: p.Route.Node, Owner: p.Owner, Session: "handoff:" + p.ID, Incarnation: p.ID[:32]}
	if !p.Valid() {
		t.Fatal("invalid proposal fixture")
	}
	return p
}
func TestMigrationPeerBindsPreflightWithoutAcceptingLifecycleAssertions(t *testing.T) {
	var mode atomic.Value
	mode.Store("valid")
	var calls atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationMigrationPath {
			next.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		var q migrationPeerRequest
		if r.TLS == nil || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("isolated-snapshot-grant-", 3) || json.NewDecoder(r.Body).Decode(&q) != nil || !q.Proposal.Valid() {
			w.WriteHeader(403)
			return
		}
		reply := migrationPeerView{Contract: "webmux-migration-intake/v1", ID: q.Proposal.ID, Task: q.Proposal.Task, Node: q.Proposal.Route.Node, Owner: q.Proposal.Owner, State: "receiver-configured", Context: strings.Repeat("b", 64)}
		switch mode.Load().(string) {
		case "owner":
			reply.Owner = "foreign"
		case "task":
			reply.Task = strings.Repeat("c", 64)
		case "node":
			reply.Node = strings.Repeat("d", 32)
		case "context":
			reply.Context = "unverified"
		case "state":
			reply.State = "native-stop-asserted"
		case "redirect":
			w.Header().Set("Location", "https://example.invalid/steal-grant")
			w.WriteHeader(307)
			return
		case "oversized":
			w.Write([]byte(strings.Repeat(" ", (16<<10)+1)))
			return
		}
		json.NewEncoder(w).Encode(reply)
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": true}), token(t, p.a, "owner")), 204)
	proposal := migrationProposalForPeer(t, p.a, pinnedPeer(t, p.a))
	allow := func() error { return nil }
	for _, m := range []string{"owner", "task", "node", "context", "state", "redirect", "oversized", "valid"} {
		mode.Store(m)
		_, err := p.a.requestMigrationIntake(context.Background(), "owner", proposal, "preflight", allow)
		if (err == nil) != (m == "valid") {
			t.Fatal("intake scope/transport check", m, err)
		}
	}
	before := calls.Load()
	if _, err := p.a.requestMigrationIntake(context.Background(), "owner", proposal, "preflight", func() error { return plane.ErrUnauthorized }); err == nil || calls.Load() != before {
		t.Fatal("revoked source contacted receiver")
	}
	changed := proposal
	changed.Route.TLSKey = strings.Repeat("e", 64)
	if _, err := p.a.requestMigrationIntake(context.Background(), "owner", changed, "preflight", allow); err == nil || calls.Load() != before {
		t.Fatal("changed route reached receiver")
	}
	for _, body := range []string{`{"operation":"preflight","source_stop":{},"proposal":{}}`, `{"operation":"preflight","launch":{"binary":"/bin/sh"},"proposal":{}}`} {
		req := httptest.NewRequest("POST", "https://receiver.test"+coordinationMigrationPath, strings.NewReader(body))
		req.TLS = &tls.ConnectionState{}
		grant := serverGrant{Coordination: true, CoordinationHandoff: true, SourceNode: proposal.Source.Node, SourceOwner: "owner"}
		req = req.WithContext(context.WithValue(req.Context(), federationContextKey{}, grant))
		w := httptest.NewRecorder()
		p.b.receiveMigration(w, req, "owner")
		requireStatus(t, w, 400)
	}
	// Identity must precede each bearer-bearing intake on the same connection.
	p.mu.Lock()
	defer p.mu.Unlock()
	proven := map[string]bool{}
	for _, v := range p.paths {
		if v.path == nodeIdentityPath && !v.bearer {
			proven[v.address] = true
		}
		if v.path == coordinationMigrationPath && v.bearer && !proven[v.address] {
			t.Fatal("intake credential preceded node proof")
		}
	}
}
func TestMigrationSourceIntakeStatusCannotUploadFenceOrCheckpoint(t *testing.T) {
	q := handoffSourceRequest{Operation: "intake-status", Task: strings.Repeat("a", 64), Handoff: strings.Repeat("b", 64)}
	if !q.valid() {
		t.Fatal("identifier-only intake read rejected")
	}
	q.Fence = 1
	if q.valid() {
		t.Fatal("intake status accepted fence assertion")
	}
	q.Fence = 0
	q.Checkpoint = strings.Repeat("c", 64)
	if q.valid() {
		t.Fatal("intake status accepted checkpoint assertion")
	}
	_, h := fixture(t, "local")
	requireStatus(t, request(h, "POST", "/api/coordinator/migrations", `{"request_id":"untrusted","session_id":"codex:fake","peer_id":"fake"}`, ""), 401)
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"intake-fixture-password"}`, ""))
	requireStatus(t, request(h, "POST", "/api/coordinator/migrations", `{"request_id":"forged-lifecycle","source_stop":{},"session_id":"codex:fake","peer_id":"fake"}`, admin), 400)
}
