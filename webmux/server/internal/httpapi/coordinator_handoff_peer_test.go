package httpapi

import (
	"context"
	"encoding/json"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeerHandoffPinsSourceIdentityAndRefusesChangedSnapshots(t *testing.T) {
	var mode atomic.Value
	mode.Store("valid")
	var value atomic.Value
	var calls atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationHandoffPath {
			next.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		if r.TLS == nil || r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("isolated-snapshot-grant-", 3) || r.Header.Get("X-WebMux-Owner") != "owner" {
			w.WriteHeader(403)
			return
		}
		var q handoffSourceRequest
		if json.NewDecoder(r.Body).Decode(&q) != nil || !q.valid() {
			w.WriteHeader(400)
			return
		}
		snap := value.Load().(plane.HandoffSnapshot)
		// Copy the pointed-to record before altering a failure response.
		h := *snap.Task.Handoff
		snap.Task.Handoff = &h
		switch mode.Load().(string) {
		case "redirect":
			w.Header().Set("Location", "https://example.invalid/credential-target")
			w.WriteHeader(307)
			return
		case "forbidden":
			w.WriteHeader(403)
			return
		case "malformed":
			w.Write([]byte("not JSON"))
			return
		case "oversized":
			w.Write([]byte(strings.Repeat(" ", (128<<10)+1)))
			return
		case "owner":
			snap.Task.Owner = "other"
		case "destination":
			h.Destination.Node = strings.Repeat("f", 32)
		case "task":
			snap.Task.ID = strings.Repeat("e", 64)
		case "fence":
			snap.Task.Fence++
		case "stop":
			h.Stop = nil
		case "checkpoint":
			snap.Checkpoint.SHA256 = strings.Repeat("e", 64)
		}
		json.NewEncoder(w).Encode(snap)
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": true}), token(t, p.a, "owner")), 204)
	peer := pinnedPeer(t, p.a)
	local, _ := p.a.coordinationNode()
	fixture := plane.New(t.TempDir())
	t.Cleanup(func() { fixture.Close() })
	rec := reserveRoutingDestination(t, fixture, "source-thread")
	task, cp := rec.Source, rec.Checkpoint
	task.Authority = peer.Identity.NodeID
	task.Spec.Original.Node = task.Authority
	task.Custodian = task.Spec.Original
	task.Handoff.Source = task.Spec.Original
	task.Handoff.Destination.Node = local
	cp.Binding.SourceNode = task.Authority
	snap := plane.HandoffSnapshot{Contract: plane.HandoffSnapshotContract, Task: task, Checkpoint: cp}
	if !snap.Valid(peer.Identity.NodeID, "owner", local, "owner") {
		t.Fatal("invalid handoff source fixture")
	}
	value.Store(snap)
	route := plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}
	q := handoffSourceRequest{Operation: "status", Task: task.ID, Handoff: task.Handoff.ID, Fence: task.Fence, Checkpoint: cp.SHA256}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, m := range []string{"valid", "redirect", "forbidden", "malformed", "oversized", "owner", "destination", "task", "fence", "stop", "checkpoint"} {
		mode.Store(m)
		_, err := p.a.fetchHandoffSource(ctx, "owner", route, q)
		if (err == nil) != (m == "valid") {
			t.Fatal("source channel/authority boundary", m, err)
		}
	}
	baseline := calls.Load()
	for _, m := range []string{"peer", "key", "node", "owner"} {
		changed := route
		switch m {
		case "peer":
			changed.Peer = "different"
		case "key":
			changed.TLSKey = strings.Repeat("f", 64)
		case "node":
			changed.Node = strings.Repeat("f", 32)
		case "owner":
			changed.Owner = "foreign"
		}
		if _, err := p.a.fetchHandoffSource(ctx, "owner", changed, q); err == nil {
			t.Fatal("changed retained route accepted", m)
		}
	}
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": false}), token(t, p.a, "owner")), 204)
	if _, err := p.a.fetchHandoffSource(ctx, "owner", route, q); err == nil {
		t.Fatal("revoked migration flag borrowed work grant")
	}
	if calls.Load() != baseline {
		t.Fatal("unverified route received application credential")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	proven := map[string]bool{}
	for _, v := range p.paths {
		if v.path == nodeIdentityPath && !v.bearer {
			proven[v.address] = true
		}
		if v.path == coordinationHandoffPath && v.bearer && !proven[v.address] {
			t.Fatal("migration credential preceded same-channel node proof")
		}
	}
}

func TestPeerHandoffPermissionIsSeparateAndScoped(t *testing.T) {
	p := peerPair(t)
	p.mapOwner(t, "owner")
	node, _ := p.a.coordinationNode()
	grant := map[string]any{"owner": "owner", "coordination": true, "coordination_work": true, "source_node_id": node, "source_owner": "owner"}
	admin := token(t, p.b, "owner")
	requireStatus(t, request(p.bh, "PUT", "/api/server-grants/controller", directoryJSON(grant), admin), 204)
	// Even broad assignment/message permissions do not disclose checkpoints.
	body := `{"operation":"status","task_id":"` + strings.Repeat("a", 64) + `","handoff_id":"test-handoff","fence":1,"checkpoint_sha256":"` + strings.Repeat("b", 64) + `"}`
	requireStatus(t, request(p.bh, "POST", coordinationHandoffPath, body, p.secret), 403)
	grant["coordination_handoff"] = true
	requireStatus(t, request(p.bh, "PUT", "/api/server-grants/controller", directoryJSON(grant), admin), 204)
	for _, bad := range []string{
		strings.Replace(body, `"status"`, `"stop"`, 1),
		strings.TrimSuffix(body, "}") + `,"path":"/private/unrelated-secret"}`,
		strings.TrimSuffix(body, "}") + `,"stop_proof":{}}`,
		body + strings.Repeat(" ", 2048),
	} {
		req := httptest.NewRequest("POST", "https://source.test"+coordinationHandoffPath, strings.NewReader(bad))
		req.Header.Set("Authorization", "Bearer "+p.secret)
		recorder := httptest.NewRecorder()
		p.bh.ServeHTTP(recorder, req)
		requireStatus(t, recorder, 400)
	}
	d, err := p.b.serverDirectory()
	if err != nil || !d.Grants[0].CoordinationHandoff {
		t.Fatal("migration permission not saved", err)
	}
	requireStatus(t, request(p.bh, "PUT", "/api/server-grants/controller", `{"owner":"owner","coordination":false}`, admin), 204)
	d, err = p.b.serverDirectory()
	if err != nil || d.Grants[0].CoordinationHandoff {
		t.Fatal("summary revocation kept migration permission", err)
	}
	for _, kind := range []string{nativeBridgeGrantKind, sessionClientGrantKind} {
		g := serverGrant{Kind: kind, CoordinationHandoff: true, ExpiresAt: time.Now().Add(time.Hour).Format(time.RFC3339)}
		if validServerGrantPurpose(g) {
			t.Fatal("client grant inherited migration power", kind)
		}
	}
}
