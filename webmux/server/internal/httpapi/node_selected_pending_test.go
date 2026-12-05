package httpapi

import (
	"github.com/jordanhubbard/webmux/server/internal/discovery"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSelectedNodePendingRequiresVerificationBeforeSessionCredentials(t *testing.T) {
	var calls, bearers atomic.Int64
	a, b, h, _, _ := nodePair(t, func(r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "" {
			bearers.Add(1)
		}
	})
	policy, err := discovery.LoadNodePolicy(b.store)
	if err != nil {
		t.Fatal(err)
	}
	peer := pinnedPeer(t, a)
	peer.ExpectedNodeID = policy.ID
	federationConfig(t, a, serverDirectory{Version: 1, Servers: []serverPeer{peer}})
	admin := token(t, a, "owner")
	for _, path := range []string{"/api/servers/remote/sessions", "/api/servers/remote/term/fixture?token=" + url.QueryEscape(admin)} {
		response := request(h, "GET", path, "", admin)
		if response.Code != 503 || !strings.Contains(response.Body.String(), "Verify the selected node identity before accessing its sessions") {
			t.Errorf("pending selected peer was not gated: status%d %s", response.Code, response.Body.String())
		}
	}
	if calls.Load() != 0 || bearers.Load() != 0 {
		t.Fatal("unverified selection contacted the receiver or sent credentials")
	}
	if pinnedPeer(t, a).Identity != (nodeIdentity{}) {
		t.Fatal("session access implicitly enrolled selected peer")
	}
	requireStatus(t, request(h, "POST", "/api/servers/remote/verify-identity", "{}", admin), 204)
	requireStatus(t, request(h, "GET", "/api/servers/remote/sessions", "", admin), 200)
	if bearers.Load() != 1 {
		t.Fatal("verified sessions did not retain normal access")
	}
}
