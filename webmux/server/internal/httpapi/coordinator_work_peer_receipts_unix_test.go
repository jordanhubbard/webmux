//go:build unix

package httpapi

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// Two HTTP servers perform the real pinned TLS/account handshake. The peer
// receipt is a controlled protocol response, not a real-agent execution claim.
func peerReceiptFixture(t *testing.T) (*nativeCodexHTTPFixture, plane.WorkAssignment, *atomic.Value, *atomic.Int64) {
	t.Helper()
	f := nativePermitFixture(t)
	source, err := f.s.nativeSourceForRuntime(context.Background(), "owner", "codex", "public-one", false)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := f.s.registerNativeCoordinatorTask("owner", "peer-result-original-parent", "", source)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := plane.InspectWorkContext(context.Background(), source.input.MemberInput, f.s.store.Home, true)
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.s.sessionCoord.service.ProposeNativeWork(source.node, "owner", plane.WorkSpec{Key: "peer-result-unit", Parent: parent.Task.ID, Scope: "Inspect one committed independent unit; preserve original validation.", ContextDigest: proof.ContextDigest, Needs: plane.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1, MemoryBytes: 1}}, source.input, proof)
	if err != nil {
		t.Fatal(err)
	}
	b, bh := fixture(t, "local")
	federationAccounts(t, b)
	node, _ := b.coordinationNode()
	secret := strings.Repeat("peer-receipt-private-", 3)
	federationConfig(t, b, serverDirectory{Version: 1, Grants: []serverGrant{{ID: "source", Owner: "owner", Credential: secret, Coordination: true, CoordinationWork: true, SourceNode: source.node, SourceOwner: "owner"}}})
	mode, calls := &atomic.Value{}, &atomic.Int64{}
	mode.Store("absent")
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationWorkPath {
			bh.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		var input peerWorkExchange
		if json.NewDecoder(r.Body).Decode(&input) != nil || input.Operation != "status" || r.Header.Get("Authorization") != "Bearer "+secret {
			t.Error("receipt maintenance sent work or lost its scoped credential")
			w.WriteHeader(400)
			return
		}
		e := input.Envelope
		state := mode.Load().(string)
		if state == "revoke" {
			d, err := f.s.serverDirectory()
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			for i := range d.Servers {
				if d.Servers[i].ID == "result-peer" {
					d.Servers[i].CoordinationWork = false
				}
			}
			if err = f.s.store.WriteConfig("servers.yaml", d); err != nil {
				t.Error(err)
			}
			state = "completed"
		}
		reply := plane.PeerWorkReceipt{Contract: plane.PeerWorkContract, Assignment: e.Assignment, Destination: e.DestinationID(), Hash: e.Hash(), Epoch: e.DestinationEpoch, State: state}
		if state == "reported" || state == "completed" {
			reply.Fence, reply.Outcome, reply.Result = 1, "result", "Untrusted peer result; source validation remains required."
		}
		if state == "completed" {
			reply.StopEvidence = strings.Repeat("e", 64)
		}
		if state == "history-changed" {
			reply.Epoch = strings.Repeat("f", 32)
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Cleanup(tls.Close)
	f.s.peerRoots = x509.NewCertPool()
	f.s.peerRoots.AddCert(tls.Certificate())
	d, err := f.s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Servers = append(d.Servers, serverPeer{ID: "result-peer", Name: "Result peer", URL: tls.URL, Credential: secret})
	federationConfig(t, f.s, d)
	requireStatus(t, request(f.handler, "POST", "/api/servers/result-peer/verify-identity", "{}", token(t, f.s, "owner")), 204)
	requireStatus(t, request(f.handler, "PUT", "/api/servers/result-peer", directoryJSON(map[string]any{"name": "Result peer", "url": tls.URL, "coordination_owner": "owner", "coordination_work": true}), token(t, f.s, "owner")), 204)
	d, _ = f.s.serverDirectory()
	var peer serverPeer
	for _, p := range d.Servers {
		if p.ID == "result-peer" {
			peer = p
		}
	}
	route := plane.RemoteRoute{Peer: peer.ID, Node: node, Owner: "owner", TLSKey: peer.Identity.TLSKey, Epoch: strings.Repeat("d", 32), Project: a.Project}
	offer := plane.PeerWorkOffer{Worker: plane.Ref{Node: node, Owner: "owner", Session: "independent-peer-worker", Incarnation: strings.Repeat("b", 32)}, Project: a.Project, Context: a.Spec.ContextDigest, Revision: 1, Expires: time.Now().Add(120 * time.Second)}
	a, err = f.s.sessionCoord.service.PreparePeerWork(source.node, "owner", a.ID, route, offer, source.input, proof)
	if err != nil {
		t.Fatal(err)
	}
	return f, a, mode, calls
}

func TestPeerReceiptMaintenanceReturnsResultsWithoutModelAndNotifiesOriginal(t *testing.T) {
	f, a, mode, calls := peerReceiptFixture(t)
	engine, err := f.s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	before := engine.View().Calls
	f.taskGoalStatus.Store("blocked")
	f.statusType.Store("idle")
	for _, state := range []string{"absent", "absent", "reported", "reported", "completed"} {
		mode.Store(state)
		f.s.maintainPeerWorkReceipts(context.Background())
		current, err := f.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
		if err != nil || state == "absent" && current.State != "peer-pending" || state != "absent" && current.State != state {
			t.Fatal(state, current, err)
		}
		if state == "reported" && current.StopEvidence != "" || current.Acceptance != nil || current.PeerExecution.Attempted {
			t.Fatal("status read admitted work, accepted its result or trusted a report as stop", current)
		}
	}
	for _, method := range f.methods() {
		if method == "turn/steer" || method == "turn/start" || method == "thread/goal/set" {
			t.Fatal("receipt readback resumed or steered a blocked goal", method)
		}
	}
	if calls.Load() != 5 || engine.View().Calls != before {
		t.Fatal("receipt reconciliation depended on model calls")
	}
	audited := 0
	for _, entry := range engine.View().Entries {
		if strings.HasPrefix(entry.Target, "work:peer:") {
			audited++
		}
	}
	if audited != 3 {
		t.Fatal("unchanged readback flooded the reviewer audit", audited)
	}
	f.s.maintainPeerWorkReceipts(context.Background())
	if calls.Load() != 5 {
		t.Fatal("completed peer kept polling")
	}
	f.taskGoalStatus.Store("active")
	f.statusType.Store("active")
	f.s.maintainWorkResultNotices(context.Background())
	current, err := f.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
	if err != nil || current.SourceNotice == nil || current.SourceNotice.State != "acknowledged" || current.Acceptance != nil || strings.Contains(current.SourceNotice.Input, current.Result) {
		t.Fatal(current, err)
	}
	f.s.maintainWorkResultNotices(context.Background())
	steers := 0
	for _, method := range f.methods() {
		if method == "turn/steer" {
			steers++
		}
	}
	if steers != 1 {
		t.Fatal("source result notice replayed", steers)
	}
}

func TestPeerReceiptMaintenanceRefusesRevokedReplyAndFreezesHistoryReset(t *testing.T) {
	for _, reason := range []string{"revoke", "history-changed", "terminal"} {
		t.Run(reason, func(t *testing.T) {
			f, a, mode, calls := peerReceiptFixture(t)
			mode.Store(reason)
			if reason == "terminal" {
				requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, token(t, f.s, "owner")), 200)
			}
			f.s.maintainPeerWorkReceipts(context.Background())
			current, err := f.s.sessionCoord.service.WorkAssignment(a.Authority, a.Owner, a.ID)
			if reason == "terminal" {
				// The policy gate also refuses direct ledger access in Terminal mode.
				if calls.Load() != 0 || err == nil {
					t.Fatal("Terminal mode ran peer receipt maintenance", calls.Load(), err)
				}
				return
			}
			if err != nil || current.State != "peer-pending" || current.StopEvidence != "" || current.Result != "" {
				t.Fatal("unusable reply released work", current, err)
			}
			expected := "history-changed"
			if reason == "revoke" {
				expected = "authorization-unavailable"
			}
			if current.PeerExecution.Transport != expected {
				t.Fatal(current.PeerExecution)
			}
			f.s.maintainPeerWorkReceipts(context.Background())
			if calls.Load() != 1 {
				t.Fatal("frozen or revoked peer kept receiving requests", calls.Load())
			}
		})
	}
}
