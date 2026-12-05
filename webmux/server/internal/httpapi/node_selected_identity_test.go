package httpapi

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

func TestSelectedNodeEnrollmentDirectProofAndManualPeer(t *testing.T) {
	for _, mode := range []string{"matching-selection", "changed-selection", "manual-unselected-claim"} {
		t.Run(mode, func(t *testing.T) {
			a, b, h, _, secret := nodePair(t, nil)
			policy, err := discovery.LoadNodePolicy(b.store)
			if err != nil {
				t.Fatal(err)
			}
			peer := pinnedPeer(t, a)
			switch mode {
			case "matching-selection":
				peer.ExpectedNodeID = policy.ID
			case "changed-selection":
				peer.ExpectedNodeID = strings.Repeat("e", 32)
				if peer.ExpectedNodeID == policy.ID {
					t.Fatal("fixture identity collision")
				}
			}
			federationConfig(t, a, serverDirectory{Version: 1, Servers: []serverPeer{peer}})
			if mode == "manual-unselected-claim" {
				// Unselected advertisements must not impose an expectation on a manual URL.
				next, err := a.proveEnrollmentPeer(context.Background(), peer, secret, []discovery.Candidate{{ClaimedID: strings.Repeat("f", 32)}})
				if err != nil || next.Identity.NodeID != policy.ID {
					t.Fatal("network claim constrained manual direct enrollment", err)
				}
			}
			status := 204
			if mode == "changed-selection" {
				status = 502
			}
			admin := token(t, a, "owner")
			requireStatus(t, request(h, "POST", "/api/servers/remote/verify-identity", "{}", admin), status)
			after := pinnedPeer(t, a)
			if mode == "changed-selection" {
				if after != peer {
					t.Fatal("failed selection proof changed saved peer")
				}
				return
			}
			if after.Identity.NodeID != policy.ID || after.ExpectedNodeID != peer.ExpectedNodeID {
				t.Fatal("selection or authenticated pin changed")
			}
			public := request(h, "GET", "/api/server-directory", "", admin)
			requireStatus(t, public, 200)
			var directory struct {
				Servers []managedPeer `json:"servers"`
			}
			if err := json.Unmarshal(public.Body.Bytes(), &directory); err != nil || len(directory.Servers) != 1 || directory.Servers[0].ExpectedNodeID != peer.ExpectedNodeID {
				t.Fatal("read API lost selection", err)
			}
		})
	}
}

func TestSelectedNodeAddressHintStillRequiresExpectedProof(t *testing.T) {
	a, b, _, remote, secret := nodePair(t, nil)
	policy, err := discovery.LoadNodePolicy(b.store)
	if err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(remote.URL)
	if err != nil {
		t.Fatal(err)
	}
	peer := pinnedPeer(t, a)
	peer.DiscoveredAddress = target.Hostname()
	peer.URL = "https://" + net.JoinHostPort(remote.Certificate().DNSNames[0], target.Port())
	for _, expected := range []string{policy.ID, strings.Repeat("e", 32)} {
		peer.ExpectedNodeID = expected
		conn, identity, err := dialNodePeer(context.Background(), peer, secret, a.peerRoots)
		if expected == policy.ID {
			if err != nil {
				t.Fatal(err)
			}
			conn.Close()
			if identity.NodeID != expected {
				t.Fatal("hint selected wrong node")
			}
		} else if err == nil {
			conn.Close()
			t.Fatal("address hint bypassed selected identity")
		}
	}
	now := time.Now()
	peer.DiscoveredAddress = ""
	peer.URL = "https://builder.local:9443"
	peer.ExpectedNodeID = policy.ID
	c := discovery.Candidate{ClaimedID: policy.ID, Host: "builder.local", Address: "192.0.2.45", Port: 9443, TLS: true, Expires: now.Add(time.Minute)}
	if next, ok := enrollmentCandidatePeer(peer, c, now); !ok || next.ExpectedNodeID != policy.ID {
		t.Fatal("fallback lost selected expectation")
	}
	c.ClaimedID = strings.Repeat("f", 32)
	if _, ok := enrollmentCandidatePeer(peer, c, now); ok {
		t.Fatal("unselected conflicting fallback claim accepted")
	}
	peer.ExpectedNodeID = ""
	if _, ok := enrollmentCandidatePeer(peer, c, now); !ok {
		t.Fatal("unselected claim imposed identity on manual peer")
	}
}

func TestSelectedNodeSaveEditAndExistingPinBoundaries(t *testing.T) {
	a, b, h, remote, secret := nodePair(t, nil)
	policy, err := discovery.LoadNodePolicy(b.store)
	if err != nil {
		t.Fatal(err)
	}
	admin := token(t, a, "owner")
	body := map[string]any{"name": "Selected", "url": remote.URL, "credential": secret, "expected_node_id": policy.ID}
	save := func(status int) {
		t.Helper()
		requireStatus(t, request(h, "PUT", "/api/servers/remote", directoryJSON(body), admin), status)
	}
	save(204)
	if pinnedPeer(t, a).ExpectedNodeID != policy.ID {
		t.Fatal("save lost selection")
	}
	delete(body, "expected_node_id")
	body["name"] = "Renamed"
	body["credential"] = ""
	save(204)
	if pinnedPeer(t, a).ExpectedNodeID != policy.ID {
		t.Fatal("name edit cleared selection")
	}
	originalURL := body["url"]
	body["url"] = "https://manual.invalid"
	save(204)
	if pinnedPeer(t, a).ExpectedNodeID != "" {
		t.Fatal("URL edit retained another endpoint's selection")
	}
	body["url"] = originalURL
	body["expected_node_id"] = policy.ID
	save(204)
	requireStatus(t, request(h, "POST", "/api/servers/remote/verify-identity", "{}", admin), 204)
	original := pinnedPeer(t, a)
	for _, bad := range []string{"bad", strings.Repeat("f", 32)} {
		body["expected_node_id"] = bad
		save(400)
		if pinnedPeer(t, a) != original {
			t.Fatal("invalid selection changed pinned peer")
		}
	}
	body["expected_node_id"] = ""
	save(204)
	if pinnedPeer(t, a).Identity != original.Identity {
		t.Fatal("clearing selection cleared verified pin")
	}
	// A stale concurrent selection edit must defeat the existing exact-config CAS.
	previous := pinnedPeer(t, a)
	changed := previous
	changed.ExpectedNodeID = policy.ID
	federationConfig(t, a, serverDirectory{Version: 1, Servers: []serverPeer{changed}})
	if err := a.commitNodePeer(previous, previous, secret); err == nil {
		t.Fatal("concurrent selection edit bypassed compare-and-swap")
	}
}

// A peer that ignores the requested identity can still produce a valid channel
// HMAC. The client must compare the authenticated answer to the selected ID.
func TestSelectedNodeRefusesValidChannelProofForDifferentIdentity(t *testing.T) {
	secret := strings.Repeat("selected-proof-grant-", 3)
	expected := strings.Repeat("a", 32)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input nodeIdentityRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if input.NodeID != expected {
			t.Error("selected identity missing from challenge")
		}
		binding, err := r.TLS.ExportKeyingMaterial(nodeExporterLabel, nil, 32)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		proof := nodeIdentityResponse{Version: 1, Challenge: input.Challenge, NodeID: strings.Repeat("b", 32), Owner: "owner"}
		proof.Proof = nodeResponseMAC(secret, proof, binding)
		writeJSON(w, 200, proof)
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	conn, _, err := dialNodePeer(context.Background(), serverPeer{URL: server.URL, ExpectedNodeID: expected}, secret, roots)
	if err == nil {
		conn.Close()
		t.Fatal("valid channel proof changed the selected identity")
	}
	if !strings.Contains(err.Error(), "selected discovered node identity changed") {
		t.Fatal("did not reach selected response comparison", err)
	}
}
