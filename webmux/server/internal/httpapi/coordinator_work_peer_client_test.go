package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestPeerWorkClientPinsChannelBoundsPayloadAndRefusesRedirect(t *testing.T) {
	var mode atomic.Value
	mode.Store("valid")
	var calls atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationWorkPath {
			next.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		if r.TLS == nil || r.Method != "POST" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("isolated-snapshot-grant-", 3) || r.Header.Get("X-WebMux-Owner") != "owner" {
			t.Error("application request lost authenticated TLS/account binding")
			w.WriteHeader(403)
			return
		}
		var input peerWorkExchange
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&input) != nil || !input.Envelope.Valid() {
			t.Error("valid scope exceeded the incoming request bound")
			w.WriteHeader(400)
			return
		}
		e := input.Envelope
		reply := plane.PeerWorkReceipt{Contract: plane.PeerWorkContract, Assignment: e.Assignment, Destination: e.DestinationID(), Hash: e.Hash(), Epoch: e.DestinationEpoch, State: "absent"}
		switch mode.Load().(string) {
		case "redirect":
			w.Header().Set("Location", "https://example.invalid/credential-target")
			w.WriteHeader(307)
			return
		case "forbidden":
			w.WriteHeader(403)
			return
		case "malformed":
			_, _ = w.Write([]byte("not json"))
			return
		case "oversized":
			_, _ = w.Write([]byte(strings.Repeat(" ", (64<<10)+1)))
			return
		case "wrong-envelope":
			reply.Hash = strings.Repeat("f", 64)
		case "start-permit":
			reply.ExecutionAdmission = true
		case "large-result":
			reply.State, reply.Fence, reply.Outcome, reply.Result = "reported", 1, "result", strings.Repeat("<", 8192)
		}
		_ = json.NewEncoder(w).Encode(reply)
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_work": true}), token(t, p.a, "owner")), 204)
	peer := pinnedPeer(t, p.a)
	node, _ := p.a.coordinationNode()
	view := p.view(t, 0)
	project := view.Self.Project.ID
	spec := plane.WorkSpec{Key: "pinned-peer-test", Parent: strings.Repeat("c", 64), Scope: strings.Repeat("<", 8192), ContextDigest: strings.Repeat("e", 64), Needs: plane.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1, MemoryBytes: 1}}
	hash := sha256.Sum256([]byte("owner\n" + project + "\n" + spec.Parent + "\n" + spec.Key))
	e := plane.PeerWorkEnvelope{Contract: plane.PeerWorkContract, SourceNode: node, SourceOwner: "owner", SourceEpoch: strings.Repeat("d", 32), Assignment: hex.EncodeToString(hash[:]), DestinationEpoch: strings.Repeat("f", 32), Worker: p.remote[1].Subject, OfferRevision: 1, Project: project, Spec: spec}
	if !e.Valid() {
		t.Fatal("invalid fixture envelope")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, m := range []string{"valid", "large-result", "redirect", "forbidden", "malformed", "oversized", "wrong-envelope", "start-permit"} {
		mode.Store(m)
		reply, err := p.a.fetchPeerWorkReply(ctx, peer, p.secret, "status", e)
		if m == "valid" || m == "large-result" {
			if err != nil || !reply.Valid(e) || m == "large-result" && len(reply.Result) != 8192 {
				t.Fatal(m, reply, err)
			}
		} else if err == nil {
			t.Fatal("unsafe peer reply accepted", m)
		}
	}
	mode.Store("valid")
	baseline := calls.Load()
	for _, reason := range []string{"plaintext", "pin", "owner", "node", "disabled", "operation", "credential"} {
		other, credential, operation := peer, p.secret, "status"
		switch reason {
		case "plaintext":
			other.URL = "http://127.0.0.1:1"
		case "pin":
			other.Identity.TLSKey = strings.Repeat("f", 64)
		case "owner":
			other.CoordinationOwner = "foreign"
		case "node":
			other.Identity.NodeID = strings.Repeat("f", 32)
		case "disabled":
			other.CoordinationWork = false
		case "operation":
			operation = "running"
		case "credential":
			credential = ""
		}
		if _, err := p.a.fetchPeerWorkReply(ctx, other, credential, operation, e); err == nil {
			t.Fatal("invalid channel scope accepted", reason)
		}
	}
	if calls.Load() != baseline {
		t.Fatal("unverified connection received application credential")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	proven := map[string]bool{}
	for _, path := range p.paths {
		if path.path == nodeIdentityPath && !path.bearer {
			proven[path.address] = true
		}
		if path.path == coordinationWorkPath && path.bearer && !proven[path.address] {
			t.Fatal("assignment token preceded same-channel identity proof")
		}
	}
}

func TestPeerWorkConnectionUsesRetainedRouteAndCurrentPermission(t *testing.T) {
	p := peerPair(t)
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_work": true}), token(t, p.a, "owner")), 204)
	peer := pinnedPeer(t, p.a)
	node, _ := p.a.coordinationNode()
	project := p.view(t, 0).Self.Project.ID
	spec := plane.WorkSpec{Key: "connection-scope", Parent: strings.Repeat("c", 64), Scope: "Independent immutable work scope.", ContextDigest: strings.Repeat("e", 64), Needs: plane.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1, MemoryBytes: 1}}
	hash := sha256.Sum256([]byte("owner\n" + project + "\n" + spec.Parent + "\n" + spec.Key))
	e := plane.PeerWorkEnvelope{Contract: plane.PeerWorkContract, SourceNode: node, SourceOwner: "owner", SourceEpoch: strings.Repeat("d", 32), Assignment: hex.EncodeToString(hash[:]), DestinationEpoch: strings.Repeat("f", 32), Worker: p.remote[1].Subject, OfferRevision: 1, Project: project, Spec: spec}
	route := plane.RemoteRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey, Epoch: e.DestinationEpoch, Project: project}
	a := plane.WorkAssignment{ID: e.Assignment, Owner: "owner", Authority: node, Project: project, Spec: spec, PeerExecution: &plane.PeerWorkSelection{Route: route, Envelope: e}}
	if got, credential, ok := p.a.peerWorkConnection(a); !ok || got.ID != peer.ID || credential != p.secret {
		t.Fatal("current retained route not resolved")
	}
	for _, reason := range []string{"peer", "tls", "destination-owner", "source-owner", "epoch", "source-node"} {
		changed := a
		selection := *a.PeerExecution
		changed.PeerExecution = &selection
		switch reason {
		case "peer":
			selection.Route.Peer = "other-peer"
		case "tls":
			selection.Route.TLSKey = strings.Repeat("f", 64)
		case "destination-owner":
			selection.Route.Owner = "foreign"
		case "source-owner":
			changed.Owner = "other"
		case "epoch":
			selection.Route.Epoch = strings.Repeat("a", 32)
		case "source-node":
			selection.Envelope.SourceNode = strings.Repeat("f", 32)
		}
		if _, _, ok := p.a.peerWorkConnection(changed); ok {
			t.Fatal("changed selection borrowed a current route", reason)
		}
	}
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_work": false}), token(t, p.a, "owner")), 204)
	if _, _, ok := p.a.peerWorkConnection(a); ok {
		t.Fatal("revoked work permission reused retained credential")
	}
}
