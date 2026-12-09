package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func savedCatalogFixture(t *testing.T, s *Server) {
	t.Helper()
	if err := s.store.WriteConfig("hosts.yaml", hostsConfig{Hosts: []catalogRecord{{"id": "ssh-host", "hostname": "owned.example", "port": 2222, "username": "worker", "transport": "ssh", "key_id": "shared-key", "password": "fixture-private-password", "private_notes": "fixture-private-notes"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.store.WriteConfig("keys.yaml", keysConfig{Keys: []catalogRecord{{"id": "shared-key", "type": "ed25519", "description": "Shared key label", "encrypted": true, "private_key_path": "/do/not/open/fixture-private-key", "passphrase": "fixture-private-passphrase"}}}); err != nil {
		t.Fatal(err)
	}
}
func enableSavedCatalog(t *testing.T, a, b *Server) {
	t.Helper()
	d, err := a.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Servers[0].SavedConnections = true
	federationConfig(t, a, d)
	d, err = b.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Grants[0].SavedConnections = true
	federationConfig(t, b, d)
}
func TestSavedConnectionsRedactSecretsAndPreserveOwningAccount(t *testing.T) {
	a, b, handler, _, _ := federationPair(t)
	savedCatalogFixture(t, b)
	enableSavedCatalog(t, a, b)
	response := request(handler, "GET", "/api/servers/remote/saved-connections", "", ""+token(t, a, "owner"))
	requireStatus(t, response, 200)
	body := response.Body.String()
	for _, forbidden := range []string{"fixture-private", "private_key_path", "passphrase", "password", "token_env"} {
		if strings.Contains(body, forbidden) {
			t.Fatal("private credential data escaped", forbidden)
		}
	}
	var v savedConnectionCatalog
	if err := json.Unmarshal(response.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Owner != "owner" || v.Contract != "webmux-saved-connections/v1" || v.CredentialsExported || len(v.Revision) != 64 || len(v.Hosts) != 1 || len(v.Keys) != 1 || v.Hosts[0].KeyID != "shared-key" {
		t.Fatal("incomplete owner-bound metadata", body)
	}
}
func TestSavedConnectionsRequireBothExplicitPermissions(t *testing.T) {
	a, b, handler, remote, secret := federationPair(t)
	savedCatalogFixture(t, b)
	owner := token(t, a, "owner")
	requireStatus(t, request(handler, "GET", "/api/servers/remote/saved-connections", "", ""), 401)
	requireStatus(t, request(handler, "GET", "/api/servers/remote/saved-connections", "", token(t, a, "other")), 403)
	requireStatus(t, request(handler, "GET", "/api/servers/remote/saved-connections", "", owner), 403)
	q, _ := http.NewRequest("GET", remote+"/api/federation/saved-connections", nil)
	q.Header.Set("Authorization", "Bearer "+secret)
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatal("legacy incoming grant acquired credential scope", r.StatusCode)
	}
	d, _ := a.serverDirectory()
	d.Servers[0].SavedConnections = true
	federationConfig(t, a, d)
	requireStatus(t, request(handler, "GET", "/api/servers/remote/saved-connections", "", owner), 403)
	d, _ = b.serverDirectory()
	d.Grants[0].SavedConnections = true
	federationConfig(t, b, d)
	requireStatus(t, request(handler, "GET", "/api/servers/remote/saved-connections", "", owner), 200)
	d.Grants[0].SavedConnections = false
	federationConfig(t, b, d)
	requireStatus(t, request(handler, "GET", "/api/servers/remote/saved-connections", "", owner), 403)
}
func TestSavedConnectionsRevisionBindsOwnerConfigurationAndServerBoot(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	savedCatalogFixture(t, s)
	before, err := s.savedConnectionCatalog("owner")
	if err != nil {
		t.Fatal(err)
	}
	same, _ := s.savedConnectionCatalog("owner")
	other, _ := s.savedConnectionCatalog("other")
	if before.Revision != same.Revision || before.Revision == other.Revision {
		t.Fatal("owner/revision binding")
	}
	var hosts hostsConfig
	if err = s.store.ReadConfig("hosts.yaml", &hosts); err != nil {
		t.Fatal(err)
	}
	hosts.Hosts[0]["username"] = "changed"
	if err = s.store.WriteConfig("hosts.yaml", hosts); err != nil {
		t.Fatal(err)
	}
	changed, err := s.savedConnectionCatalog("owner")
	if err != nil || changed.Revision == before.Revision {
		t.Fatal("changed saved credential selection retained revision", err)
	}
	s.nativeBridgeSecret[0] ^= 1
	restarted, _ := s.savedConnectionCatalog("owner")
	if restarted.Revision == changed.Revision {
		t.Fatal("server generation was not fenced")
	}
}
func TestSavedConnectionsUnavailableMetadataNeverLooksEmpty(t *testing.T) {
	s, handler := fixture(t, "local")
	federationAccounts(t, s)
	savedCatalogFixture(t, s)
	if err := s.store.WriteConfig("hosts.yaml", hostsConfig{Hosts: []catalogRecord{{"id": "duplicate", "hostname": "one"}, {"id": "duplicate", "hostname": "two"}}}); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, request(handler, "GET", "/api/saved-connections", "", token(t, s, "owner")), 503)
}
func TestSavedConnectionsProxyRefusesRedirectAndArbitraryPeerFields(t *testing.T) {
	for _, kind := range []string{"redirect", "secret-field", "too-large"} {
		t.Run(kind, func(t *testing.T) {
			a, handler := fixture(t, "local")
			federationAccounts(t, a)
			var requests atomic.Int32
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.Path != "/api/federation/saved-connections" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("peer-fixture-", 4) || r.Header.Get("Cookie") != "" {
					t.Error("proxy credential/path boundary changed")
				}
				if kind == "redirect" {
					w.Header().Set("Location", "/private-keys")
					w.WriteHeader(302)
					return
				}
				if kind == "too-large" {
					_, _ = w.Write([]byte(strings.Repeat("x", savedConnectionsLimit+1)))
					return
				}
				writeJSON(w, 200, map[string]any{"contract": "webmux-saved-connections/v1", "owner": "owner", "revision": strings.Repeat("a", 64), "hosts": []any{}, "keys": []any{}, "credentials_exported": false, "private_key": "fixture-private"})
			}))
			defer peer.Close()
			federationConfig(t, a, serverDirectory{Version: 1, Servers: []serverPeer{{ID: "remote", Name: "Remote", URL: peer.URL, Credential: strings.Repeat("peer-fixture-", 4), AllowHTTP: true, SavedConnections: true}}})
			r := request(handler, "GET", "/api/servers/remote/saved-connections?url=ignored", "", ""+token(t, a, "owner"))
			requireStatus(t, r, 502)
			if requests.Load() != 1 || strings.Contains(r.Body.String(), "fixture-private") {
				t.Fatal("redirect followed or peer secret reflected")
			}
		})
	}
}

func TestSavedConnectionsManagementPreservesOnlyExplicitUnchangedScope(t *testing.T) {
	a, b, handler, remote, _ := federationPair(t)
	enableSavedCatalog(t, a, b)
	admin := token(t, a, "owner")
	edit := map[string]any{"name": "Renamed", "url": remote, "allow_http": true, "token_env": "WEBMUX_TEST_PEER_TOKEN"}
	requireStatus(t, request(handler, "PUT", "/api/servers/remote", directoryJSON(edit), admin), 204)
	d, _ := a.serverDirectory()
	if !d.Servers[0].SavedConnections {
		t.Fatal("ordinary edit discarded explicit saved scope")
	}
	edit["credential"] = strings.Repeat("different-peer-", 4)
	requireStatus(t, request(handler, "PUT", "/api/servers/remote", directoryJSON(edit), admin), 204)
	d, _ = a.serverDirectory()
	if d.Servers[0].SavedConnections {
		t.Fatal("replacement credential silently inherited saved scope")
	}
	edit["saved_connections"] = true
	requireStatus(t, request(handler, "PUT", "/api/servers/remote", directoryJSON(edit), admin), 204)
	d, _ = a.serverDirectory()
	if !d.Servers[0].SavedConnections {
		t.Fatal("explicit scope was not stored")
	}
	grant := map[string]any{"owner": "owner", "credential": strings.Repeat("bridge-owner-", 4), "saved_connections": true}
	requireStatus(t, request(handler, "PUT", "/api/server-grants/native", directoryJSON(grant), admin), 204)
	delete(grant, "saved_connections")
	grant["owner"] = "other"
	requireStatus(t, request(handler, "PUT", "/api/server-grants/native", directoryJSON(grant), admin), 204)
	d, _ = a.serverDirectory()
	for _, g := range d.Grants {
		if g.ID == "native" && g.SavedConnections {
			t.Fatal("changed receiving owner inherited saved scope")
		}
	}
	response := request(handler, "GET", "/api/server-directory", "", admin)
	requireStatus(t, response, 200)
	if !strings.Contains(response.Body.String(), "saved_connections") || strings.Contains(response.Body.String(), strings.Repeat("bridge-owner-", 4)) {
		t.Fatal("scope metadata missing or credential leaked")
	}
}
