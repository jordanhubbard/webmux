package httpapi

import (
	"context"
	"github.com/jordanhubbard/webmux/server/internal/discovery"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestSelectedNodePendingIsUnavailableToSharedPeerConsumers(t *testing.T) {
	var calls atomic.Int64
	a, b, h, _, secret := nodePair(t, func(*http.Request) { calls.Add(1) })
	policy, err := discovery.LoadNodePolicy(b.store)
	if err != nil {
		t.Fatal(err)
	}
	peer := pinnedPeer(t, a)
	peer.ExpectedNodeID = policy.ID
	peer.SavedConnections = true
	federationConfig(t, a, serverDirectory{Version: 1, Servers: []serverPeer{peer}})
	if _, key, err := a.peer("remote"); err == nil || key != "" {
		t.Error("shared lookup released a pending selected credential")
	}
	if nodeScopeHeaders(peer, secret).Get("Authorization") != "" {
		t.Error("pending selected credential was placed in outgoing headers")
	}
	req := httptest.NewRequest("GET", "/", nil)
	req = req.WithContext(context.WithValue(req.Context(), nativeBridgeSelectionKey{}, nativeBridgeSelection{serverID: "remote", peer: peer, token: secret}))
	if _, key, err := a.nativeAwarePeer(req, "remote"); err == nil || key != "" {
		t.Error("native selection released a pending selected credential")
	}
	admin := token(t, a, "owner")
	response := request(h, "GET", "/api/servers/remote/saved-connections", "", admin)
	if response.Code != 503 {
		t.Errorf("saved connection lookup did not gate pending peer: %d", response.Code)
	}
	if calls.Load() != 0 {
		t.Fatal("shared peer operation contacted the receiver before enrollment")
	}
	requireStatus(t, request(h, "POST", "/api/servers/remote/verify-identity", "{}", admin), 204)
	ready, key, err := a.peer("remote")
	if err != nil || key != secret || ready.Identity.NodeID != policy.ID {
		t.Fatal("explicit enrollment did not restore shared access", err)
	}
	if nodeScopeHeaders(ready, key).Get("Authorization") != "Bearer "+secret {
		t.Fatal("enrolled peer credential not restored")
	}
}
