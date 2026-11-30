package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
	"github.com/jordanhubbard/webmux/server/internal/macbridge"
)

func TestMacBridgeAbsentDisablesMacWithoutDialing(t *testing.T) {
	server, handler := fixture(t, "none")
	response := request(handler, http.MethodGet, "/api/mac/bridge", "", "")
	requireStatus(t, response, http.StatusOK)
	var status macbridge.Status
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Discovered || status.Enabled || len(status.Personalities) != 0 || status.Contract != macbridge.Contract {
		t.Fatalf("status %+v", status)
	}
	server.startMacBridge(func(context.Context) (*discovery.MacBrowser, error) {
		return nil, errors.New("no multicast")
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && server.macBridgeStatus().Detail != "mac discovery unavailable" {
		time.Sleep(10 * time.Millisecond)
	}
	if server.macBridgeStatus().Enabled || server.macBridgeStatus().Detail != "mac discovery unavailable" {
		t.Fatalf("browse failure changed the bridge: %+v", server.macBridgeStatus())
	}
}

func TestPeerMacBridgeIsDirectWebMux(t *testing.T) {
	controller, peer, handler, _, _ := federationPair(t)
	peer.replaceMacBridge(macbridge.Status{
		Contract: macbridge.Contract, Discovered: true, Enabled: true, Host: "sparky.local",
		Personalities: []macbridge.Personality{{ID: "h-natasha", Name: "natasha", Host: "sparky.local"}},
	})
	response := request(handler, http.MethodGet, "/api/servers/remote/mac/bridge", "", token(t, controller, "owner"))
	requireStatus(t, response, http.StatusOK)
	var status macbridge.Status
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Enabled || len(status.Personalities) != 1 || status.Personalities[0].Name != "natasha" {
		t.Fatalf("status %+v body %s", status, response.Body.String())
	}
	// The controller must not have queried a mac API for the peer's personality.
	if strings.Contains(response.Body.String(), "/persona-instances") {
		t.Fatal("peer bridge response included a mac API path")
	}
	inbound := httptest.NewRequest(http.MethodGet, "http://peer.example/api/federation/mac/bridge", nil)
	inbound.Header.Set("Authorization", "Bearer "+strings.Repeat("test-credential-", 3))
	recorder := httptest.NewRecorder()
	peer.Handler().ServeHTTP(recorder, inbound)
	if recorder.Code != http.StatusOK {
		t.Fatalf("inbound %d %s", recorder.Code, recorder.Body.String())
	}
	if inbound.URL.Path != "/api/federation/mac/bridge" {
		t.Fatalf("peer window source path %s", inbound.URL.Path)
	}
	body, _ := io.ReadAll(recorder.Result().Body)
	if !strings.Contains(string(body), "natasha") || strings.Contains(string(body), "rocky") {
		t.Fatalf("inbound body %s", body)
	}
}

func TestConfiguredWorkerDoesNotDependOnMulticastOrFallbackToIt(t *testing.T) {
	// Even a configuration error must remain visible and must not fall back to
	// another LAN service or let unavailable multicast hide the worker setup.
	t.Setenv("WEBMUX_MAC_WORKER_CONFIG", filepath.Join(t.TempDir(), "missing.json"))
	server, handler := fixture(t, "none")
	server.startMacBridge(func(context.Context) (*discovery.MacBrowser, error) {
		t.Error("configured worker browsed multicast")
		return nil, errors.New("no multicast")
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && server.macBridgeStatus().Connection == "" {
		time.Sleep(10 * time.Millisecond)
	}
	response := request(handler, http.MethodGet, "/api/mac/bridge", "", "")
	requireStatus(t, response, http.StatusOK)
	var status macbridge.Status
	if json.Unmarshal(response.Body.Bytes(), &status) != nil || status.Connection != "configuration_invalid" || status.Enabled {
		t.Fatal(response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("worker observation is cacheable")
	}
}
