package httpapi

import (
	"context"
	"encoding/json"
	"time"

	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

func TestNodeDiscoveryAdministratorBoundary(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	requireStatus(t, request(h, "GET", "/api/discovered-nodes", "", ""), 401)
	requireStatus(t, request(h, "GET", "/api/discovered-nodes", "", token(t, s, "other")), 403)
	response := request(h, "GET", "/api/discovered-nodes", "", token(t, s, "owner"))
	requireStatus(t, response, 200)
	if !strings.Contains(response.Body.String(), `"candidates":[]`) || !strings.Contains(response.Body.String(), `"started":false`) || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(response.Body.String())
	}
	// Federation grants cannot enumerate this network or configure discovery.
	secret := strings.Repeat("discovery-grant-", 4)
	requireStatus(t, request(h, "PUT", "/api/server-grants/peer", directoryJSON(map[string]any{"owner": "owner", "credential": secret}), token(t, s, "owner")), 204)
	requireStatus(t, request(h, "GET", "/api/discovered-nodes", "", secret), 401)
}

func TestPendingNodeDiscoveryLeavesSessionsAndManualPeersAvailable(t *testing.T) {
	s, _, h, _, _ := federationPair(t)
	admin := token(t, s, "owner")

	entered, release, canceled := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	ready := s.startNodeDiscovery(discovery.NodeOptions{Host: "webmux", Port: 6150}, func(ctx context.Context, _ discovery.NodeOptions) (*discovery.NodeBrowser, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release // Simulate a native registration that has not yet returned.
		return discovery.StartNodes(context.Background(), discovery.NodeOptions{})
	})
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("discovery did not start")
	}

	requireStatus(t, request(h, "GET", "/api/health", "", ""), 200)
	requireStatus(t, request(h, "GET", "/api/sessions", "", admin), 200)
	peers := request(h, "GET", "/api/servers", "", admin)
	requireStatus(t, peers, 200)
	var directory serverDirectory
	if err := json.Unmarshal(peers.Body.Bytes(), &directory); err != nil {
		t.Fatal(err)
	}
	if len(directory.Servers) != 2 || directory.Servers[1].ID != "remote" {
		t.Fatal("saved peer unavailable during discovery")
	}
	requireStatus(t, request(h, "GET", "/api/servers/remote/sessions", "", admin), 200)
	pending := request(h, "GET", "/api/discovered-nodes", "", admin)
	requireStatus(t, pending, 200)
	var status struct {
		Started bool                 `json:"started"`
		Policy  discovery.NodePolicy `json:"policy"`
		Message string               `json:"error"`
	}
	if err := json.Unmarshal(pending.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Started || status.Message != nodeDiscoveryStarting || !discovery.ValidNodeID(status.Policy.ID) {
		t.Fatal("unexpected pending discovery state", status)
	}

	stopped := make(chan struct{})
	go func() {
		_ = s.stopNodeDiscovery(true)
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("shutdown waited for stalled discovery")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not cancel discovery")
	}
	t.Cleanup(func() {
		select {
		case <-ready:
		case <-time.After(time.Second):
			t.Fatal("late discovery result did not settle")
		}
		if s.nodeDirectorySnapshot().browser != nil {
			t.Fatal("discovery published a late result after shutdown")
		}
	})
}
