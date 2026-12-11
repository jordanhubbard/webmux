package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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

func TestStoppingMacBridgeDoesNotWaitForPendingBrowse(t *testing.T) {
	t.Setenv("WEBMUX_MAC_DISCOVERY_DISABLED", "")
	server, _ := fixture(t, "none")
	entered, release := make(chan struct{}), make(chan struct{})
	server.startMacBridge(func(context.Context) (*discovery.MacBrowser, error) {
		close(entered)
		<-release
		return nil, errors.New("late multicast result")
	})
	done, cancel := server.macDone, server.macCancel
	stopped := make(chan struct{})
	go func() {
		<-entered
		server.stopMacBridge()
		close(stopped)
	}()
	defer func() {
		cancel()
		close(release)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("pending MAC browse did not settle")
		}
		select {
		case <-stopped:
		case <-time.After(time.Second):
			t.Error("MAC bridge shutdown did not finish")
		}
		if status := server.macBridgeStatus(); status.Detail == "mac discovery unavailable" {
			t.Error("late MAC browse changed bridge status after shutdown")
		}
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("MAC browse did not begin")
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("shutdown waited for pending MAC browse")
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

func TestDisabledLocalMacDiscoveryDoesNotDialOrBrowse(t *testing.T) {
	t.Setenv("WEBMUX_MAC_DISCOVERY_DISABLED", "1")
	server, handler := fixture(t, "none")
	server.startMacBridge(func(context.Context) (*discovery.MacBrowser, error) {
		t.Error("disabled local MAC discovery browsed multicast")
		return nil, errors.New("no multicast")
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && server.macBridgeStatus().Connection == "" {
		time.Sleep(10 * time.Millisecond)
	}
	response := request(handler, http.MethodGet, "/api/mac/bridge", "", "")
	requireStatus(t, response, http.StatusOK)
	var status macbridge.Status
	if json.Unmarshal(response.Body.Bytes(), &status) != nil || status.Connection != "disabled" || status.Enabled {
		t.Fatal(response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("local bridge state is cacheable")
	}
}
