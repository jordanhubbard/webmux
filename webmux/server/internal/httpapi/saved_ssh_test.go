package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSavedSSHSelectionBindsCatalogAndCapturesHostAndPrivateKeyWithoutExport(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	savedCatalogFixture(t, s)
	catalog, err := s.savedConnectionCatalog("owner")
	if err != nil {
		t.Fatal(err)
	}
	req := savedSSHRequest{CatalogRevision: catalog.Revision, HostID: "ssh-host", Cols: 80, Rows: 24}
	selected, err := s.selectSavedSSH("owner", req)
	if err != nil {
		t.Fatal(err)
	}
	if selected.HostID != "" || selected.Hostname != "owned.example" || selected.Port != 2222 || selected.Username != "worker" || selected.Transport != "ssh" || selected.KeyID != "shared-key" || selected.ResolvedKeyPath == nil || *selected.ResolvedKeyPath != "/do/not/open/fixture-private-key" || selected.Password != "" || selected.ExecCommand != "" || selected.InitialCommand != "" {
		t.Fatal("saved SSH selection was not captured precisely")
	}
	encoded, _ := json.Marshal(selected)
	if strings.Contains(string(encoded), "fixture-private") {
		t.Fatal("server-only selection serialized")
	}
	var hosts hostsConfig
	_ = s.store.ReadConfig("hosts.yaml", &hosts)
	hosts.Hosts[0]["hostname"] = "replacement.example"
	_ = s.store.WriteConfig("hosts.yaml", hosts)
	if _, err = s.selectSavedSSH("owner", req); err == nil {
		t.Fatal("changed saved host was silently retargeted")
	}
	if selected.Hostname != "owned.example" || *selected.ResolvedKeyPath != "/do/not/open/fixture-private-key" {
		t.Fatal("captured selection changed")
	}
}
func TestSavedSSHRejectsForeignCatalogMissingKeyAndNonSSHTransport(t *testing.T) {
	for _, mode := range []string{"foreign-owner", "missing-key", "non-ssh", "missing-user"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := fixture(t, "local")
			savedCatalogFixture(t, s)
			var hosts hostsConfig
			_ = s.store.ReadConfig("hosts.yaml", &hosts)
			if mode == "non-ssh" {
				hosts.Hosts[0]["transport"] = "exec"
			}
			if mode == "missing-user" {
				hosts.Hosts[0]["username"] = ""
			}
			_ = s.store.WriteConfig("hosts.yaml", hosts)
			catalog, _ := s.savedConnectionCatalog("owner")
			req := savedSSHRequest{CatalogRevision: catalog.Revision, HostID: "ssh-host", Cols: 80, Rows: 24}
			owner := "owner"
			if mode == "foreign-owner" {
				owner = "other"
			}
			if mode == "missing-key" {
				v := "missing-key"
				req.KeyID = &v
			}
			if _, err := s.selectSavedSSH(owner, req); err == nil {
				t.Fatal("unsupported saved SSH selection admitted")
			}
		})
	}
}
func TestSavedSSHStrictRequestRejectsAddressPasswordCommandAndDimensionOverrides(t *testing.T) {
	for _, field := range []string{`"hostname":"attacker.example"`, `"password":"private"`, `"exec_command":"command"`, `"initial_cmd":"command"`, `"ResolvedKeyPath":"/tmp/key"`, `"cols":501`} {
		body := `{"catalog_revision":"` + strings.Repeat("a", 64) + `","host_id":"ssh-host","cols":80,"rows":24,` + field + `}`
		response := httptest.NewRecorder()
		_, ok := decodeSavedSSH(response, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if ok || response.Code != 400 {
			t.Fatal("saved SSH override admitted", field)
		}
	}
}
func TestSavedSSHCreationProxyHasOneFixedDestinationAndNoPrivateOverrides(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	peerKey := strings.Repeat("peer-create-fixture-", 3)
	var calls atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/api/federation/saved-sessions" || r.Header.Get("Authorization") != "Bearer "+peerKey || r.Header.Get("Cookie") != "" {
			t.Error("saved SSH proxy authority/path changed")
		}
		input, ok := decodeSavedSSH(w, r)
		if !ok {
			return
		}
		if input.HostID != "ssh-host" {
			t.Error("wrong saved selection")
		}
		writeJSON(w, 201, savedSSHReceipt{Revision: strings.Repeat("d", 64), Contract: "webmux-saved-ssh/v1", ID: "owned-session", State: "connecting", Created: true})
	}))
	defer peer.Close()
	federationConfig(t, s, serverDirectory{Version: 1, Servers: []serverPeer{{ID: "remote", Name: "Remote", URL: peer.URL, Credential: peerKey, AllowHTTP: true, SavedConnections: true}}})
	key := nativeBridgeGrantFixture(t, s, "owner")
	var revision string
	for _, row := range nativeDirectory(t, h, key) {
		if row.ID == "remote" {
			revision = row.TargetRevision
		}
	}
	body := `{"catalog_revision":"` + strings.Repeat("a", 64) + `","host_id":"ssh-host","cols":80,"rows":24}`
	req := httptest.NewRequest("POST", "/api/native-bridge/servers/remote/saved-sessions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-WebMux-Target-Revision", revision)
	result := httptest.NewRecorder()
	h.ServeHTTP(result, req)
	requireStatus(t, result, 201)
	if calls.Load() != 1 || !strings.Contains(result.Body.String(), `"state":"connecting"`) {
		t.Fatal("creation receipt or mutation count changed")
	}
	d, _ := s.serverDirectory()
	d.Servers[0].SavedConnections = false
	federationConfig(t, s, d)
	req = httptest.NewRequest("POST", "/api/native-bridge/servers/remote/saved-sessions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-WebMux-Target-Revision", revision)
	result = httptest.NewRecorder()
	h.ServeHTTP(result, req)
	requireStatus(t, result, 409)
	if calls.Load() != 1 {
		t.Fatal("stale saved SSH selection reached peer")
	}
}
func TestSavedSSHIncomingLegacyGrantMustExplicitlyAllowSavedConnections(t *testing.T) {
	_, _, _, remote, key := federationPair(t)
	q, _ := http.NewRequest("POST", remote+"/api/federation/saved-sessions", strings.NewReader("{}"))
	q.Header.Set("Authorization", "Bearer "+key)
	r, err := http.DefaultClient.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != 403 {
		t.Fatal("ordinary peer credential acquired saved SSH use", r.StatusCode)
	}
}

func TestSavedSSHFirstLaunchRefusesChangedOrRestoredConnectionConfiguration(t *testing.T) {
	for _, mode := range []string{"host", "key", "host-restored", "key-restored"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := fixture(t, "local")
			federationAccounts(t, s)
			savedCatalogFixture(t, s)
			key := nativeBridgeGrantFixture(t, s, "owner")
			r := httptest.NewRequest("POST", "/api/native-bridge/servers/local/saved-sessions", nil)
			r.Header.Set("Authorization", "Bearer "+key)
			grant, valid := s.federationGrant(r)
			if !valid {
				t.Fatal("fixture grant unavailable")
			}
			catalog, err := s.savedConnectionCatalog("owner")
			if err != nil {
				t.Fatal(err)
			}
			input := savedSSHRequest{CatalogRevision: catalog.Revision, HostID: "ssh-host", Cols: 80, Rows: 24}
			captured, err := s.selectSavedSSH("owner", input)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.authorizeSavedSSHFirstLaunch(r, grant, "owner", input, captured); err != nil {
				t.Fatal("unchanged selection refused", err)
			}
			if strings.HasPrefix(mode, "host") {
				var config hostsConfig
				if err = s.store.ReadConfig("hosts.yaml", &config); err != nil {
					t.Fatal(err)
				}
				before := config.Hosts[0]["hostname"]
				config.Hosts[0]["hostname"] = "changed.invalid"
				if err = s.store.WriteConfig("hosts.yaml", config); err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(mode, "restored") {
					config.Hosts[0]["hostname"] = before
					if err = s.store.WriteConfig("hosts.yaml", config); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				var config keysConfig
				if err = s.store.ReadConfig("keys.yaml", &config); err != nil {
					t.Fatal(err)
				}
				before := config.Keys[0]["private_key_path"]
				config.Keys[0]["private_key_path"] = "/do/not/open/changed-fixture-key"
				if err = s.store.WriteConfig("keys.yaml", config); err != nil {
					t.Fatal(err)
				}
				if strings.HasSuffix(mode, "restored") {
					config.Keys[0]["private_key_path"] = before
					if err = s.store.WriteConfig("keys.yaml", config); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err = s.authorizeSavedSSHFirstLaunch(r, grant, "owner", input, captured); err == nil {
				t.Fatal("stale saved SSH selection authorized at first launch")
			}
			if captured.Hostname != "owned.example" || captured.ResolvedKeyPath == nil || *captured.ResolvedKeyPath != "/do/not/open/fixture-private-key" {
				t.Fatal("captured selection was retargeted")
			}
		})
	}
}

func TestSavedSSHFirstLaunchRefusesRevokedIncomingGrant(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	savedCatalogFixture(t, s)
	key := nativeBridgeGrantFixture(t, s, "owner")
	r := httptest.NewRequest("POST", "/api/native-bridge/servers/local/saved-sessions", nil)
	r.Header.Set("Authorization", "Bearer "+key)
	grant, valid := s.federationGrant(r)
	if !valid {
		t.Fatal("fixture grant unavailable")
	}
	catalog, err := s.savedConnectionCatalog("owner")
	if err != nil {
		t.Fatal(err)
	}
	input := savedSSHRequest{CatalogRevision: catalog.Revision, HostID: "ssh-host", Cols: 80, Rows: 24}
	captured, err := s.selectSavedSSH("owner", input)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.authorizeSavedSSHFirstLaunch(r, grant, "owner", input, captured); err != nil {
		t.Fatal(err)
	}
	directory, err := s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for i := range directory.Grants {
		if directory.Grants[i].ID == grant.ID {
			directory.Grants[i].NativeBridge = false
		}
	}
	federationConfig(t, s, directory)
	if err = s.authorizeSavedSSHFirstLaunch(r, grant, "owner", input, captured); err == nil {
		t.Fatal("revoked grant authorized a saved SSH launch")
	}
}
