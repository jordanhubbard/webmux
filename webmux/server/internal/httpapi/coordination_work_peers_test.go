package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func seedPeerWorkerOffer(t *testing.T, p *coordinationPair) string {
	t.Helper()
	node, err := p.b.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := p.b.coordinationSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	p.b.refreshCoordinationBindings(context.Background(), rows)
	inputs := p.b.coordinationInputs(node, rows)
	for _, input := range inputs {
		if input.Ref != p.remote[1].Subject {
			continue
		}
		now := time.Now().UTC()
		proof := plane.WorkerContext{Invocation: strings.Repeat("a", 32), Native: &plane.WorkNativeIdentity{Runtime: "codex", Session: "private-peer-native-id", Task: "goal:100", Revision: strings.Repeat("e", 64), Instance: strings.Repeat("f", 64)}, Instance: strings.Repeat("d", 64), BrokerRun: input.BrokerRun, ObservedAt: now, ExpiresAt: now.Add(10 * time.Second), Local: true, ExecutionHost: node, Ref: input.Ref, Project: input.Project.ID, Worktree: input.Project.Worktree, ContextDigest: strings.Repeat("e", 64)}
		if _, err = p.b.sessionCoord.service.OfferWork(node, p.remote[1].Capability, inputs, proof, true, 120); err != nil {
			t.Fatal(err)
		}
		return input.Project.ID
	}
	t.Fatal("live worker missing")
	return ""
}

func TestPeerWorkOffersRequireDistinctBilateralPermissionAndPinnedScope(t *testing.T) {
	p := peerPair(t)
	p.mapOwner(t, "owner")
	project := seedPeerWorkerOffer(t, p)
	source, _ := p.a.coordinationNode()
	adminA, adminB := token(t, p.a, "owner"), token(t, p.b, "owner")
	setPeer := func(enabled bool) {
		t.Helper()
		requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_work": enabled}), adminA), 204)
	}
	setGrant := func(enabled bool, sourceOwner string) {
		t.Helper()
		requireStatus(t, request(p.bh, "PUT", "/api/server-grants/controller", directoryJSON(map[string]any{"owner": "owner", "coordination": true, "coordination_messages": true, "coordination_reservations": true, "coordination_work": enabled, "source_node_id": source, "source_owner": sourceOwner}), adminB), 204)
	}
	for _, flags := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		setPeer(flags[0])
		setGrant(flags[1], "owner")
		p.refresh(t)
		view := p.view(t, 0)
		if len(view.Peers) != 1 || view.Peers[0].State != "current" || view.Peers[0].Snapshot == nil {
			t.Fatal(view.Peers)
		}
		snapshot := view.Peers[0].Snapshot
		if (snapshot.Work != nil) != (flags[0] && flags[1]) {
			t.Fatal("existing message/reservation grants conferred work permission", flags, snapshot.Work)
		}
		if snapshot.Work != nil {
			if len(snapshot.Work.Offers) != 1 || snapshot.Work.Offers[0].Worker != p.remote[1].Subject || snapshot.Work.ExecutionAdmission || snapshot.Project != project {
				t.Fatal(snapshot.Work)
			}
			raw, _ := json.Marshal(snapshot.Work)
			if strings.Contains(string(raw), "private-peer-native-id") || strings.Contains(string(raw), "invocation") || strings.Contains(string(raw), "worktree") {
				t.Fatal("worker internals leaked", string(raw))
			}
		}
	}
	// Credentials and HTTPS identity remain required; a grant for another source
	// account must not become this account's usable peer offer observation.
	setGrant(true, "other")
	p.refresh(t)
	view := p.view(t, 0)
	if view.Peers[0].State != "invalid" || view.Peers[0].Snapshot != nil {
		t.Fatal("mismatched source scope accepted", view.Peers)
	}
	setGrant(true, "owner")
	p.refresh(t)
	requireStatus(t, request(p.bh, "PUT", "/api/server-grants/controller", `{"owner":"owner","coordination":false}`, adminB), 204)
	d, err := p.b.serverDirectory()
	if err != nil || d.Grants[0].CoordinationWork {
		t.Fatal("summary withdrawal retained work authority", d, err)
	}
	p.refresh(t)
	if got := p.view(t, 0); got.Peers[0].Snapshot != nil {
		t.Fatal("revocation retained work data", got.Peers)
	}
	// The private worker capability cannot change federation or select an owner.
	requireStatus(t, request(p.bh, "PUT", "/api/server-grants/controller", `{"owner":"owner","coordination_work":true}`, p.remote[1].Capability), 401)
}

func TestWorkGrantPurposeAndMappingCannotBroadenImplicitly(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	admin := token(t, s, "owner")
	secret := strings.Repeat("work-grant-fixture-", 3)
	body := map[string]any{"owner": "owner", "credential": secret, "coordination_work": true}
	requireStatus(t, request(h, "PUT", "/api/server-grants/work", directoryJSON(body), admin), 400)
	body["coordination"] = true
	requireStatus(t, request(h, "PUT", "/api/server-grants/work", directoryJSON(body), admin), 400)
	body["source_node_id"] = strings.Repeat("c", 32)
	body["source_owner"] = "source"
	requireStatus(t, request(h, "PUT", "/api/server-grants/work", directoryJSON(body), admin), 204)
	// Unrelated edits preserve this explicit permission; retargeting clears it.
	requireStatus(t, request(h, "PUT", "/api/server-grants/work", `{"owner":"owner"}`, admin), 204)
	d, err := s.serverDirectory()
	if err != nil || !d.Grants[0].CoordinationWork {
		t.Fatal(d, err)
	}
	requireStatus(t, request(h, "PUT", "/api/server-grants/work", `{"owner":"other"}`, admin), 204)
	d, err = s.serverDirectory()
	if err != nil || d.Grants[0].CoordinationWork {
		t.Fatal("owner retarget carried work authority", d, err)
	}
	for _, kind := range []string{nativeBridgeGrantKind, sessionClientGrantKind} {
		g := serverGrant{ID: "invalid-client", Owner: "owner", Credential: secret, Kind: kind, NativeBridge: kind == nativeBridgeGrantKind, ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339)}
		if kind == sessionClientGrantKind {
			g.Scopes = fixtureSessionSet(t, "session.read")
			g.Runtimes = fixtureSessionSet(t, "codex")
		}
		if !validServerGrantPurpose(g) {
			t.Fatal("ordinary client fixture is invalid", kind)
		}
		g.CoordinationWork = true
		if validServerGrantPurpose(g) {
			t.Fatal("client credential gained assignment authority", kind)
		}
	}
}
