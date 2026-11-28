package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func nativeBridgeGrantFixture(t *testing.T, s *Server, owner string) string {
	t.Helper()
	secret := strings.Repeat("native-owner-fixture-", 3)
	d, err := s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Version = 1
	d.Grants = append(d.Grants, serverGrant{ID: "phone-bridge", Owner: owner, Credential: secret, Kind: nativeBridgeGrantKind, NativeBridge: true, SavedConnections: true, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)})
	federationConfig(t, s, d)
	return secret
}
func nativeBridgeRequest(handler http.Handler, method, path, secret, revision string) *httptest.ResponseRecorder {
	q := httptest.NewRequest(method, path, nil)
	if secret != "" {
		q.Header.Set("Authorization", "Bearer "+secret)
	}
	if revision != "" {
		q.Header.Set("X-WebMux-Target-Revision", revision)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, q)
	return response
}
func nativeDirectory(t *testing.T, handler http.Handler, secret string) []nativeBridgeServerView {
	t.Helper()
	r := nativeBridgeRequest(handler, "GET", "/api/native-bridge/servers", secret, "")
	requireStatus(t, r, 200)
	var value struct {
		Servers []nativeBridgeServerView `json:"servers"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value.Servers
}
func TestNativeBridgeGrantCannotBorrowAccountOrLegacyFederationRoutes(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := nativeBridgeGrantFixture(t, s, "owner")
	for _, path := range []string{"/api/auth/me", "/api/servers", "/api/keys", "/api/config"} {
		r := nativeBridgeRequest(h, "GET", path, key, "")
		if r.Code == 200 {
			t.Fatal("native credential borrowed an account API", path)
		}
	}
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/federation/sessions", key, ""), 403)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge", token(t, s, "owner"), ""), 401)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge", key, ""), 200)
}
func TestNativeBridgeGrantExpiryDisableAndAccountRemovalRevokeAccess(t *testing.T) {
	for _, mode := range []string{"expired", "disabled", "missing-owner"} {
		t.Run(mode, func(t *testing.T) {
			s, h := fixture(t, "local")
			federationAccounts(t, s)
			key := nativeBridgeGrantFixture(t, s, "owner")
			d, _ := s.serverDirectory()
			switch mode {
			case "expired":
				d.Grants[0].ExpiresAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
			case "disabled":
				d.Grants[0].NativeBridge = false
			case "missing-owner":
				d.Grants[0].Owner = "missing"
			}
			federationConfig(t, s, d)
			requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge", key, ""), 401)
		})
	}
}
func TestNativeBridgeDirectoryRetainsUnavailablePeersAndExportsNoCredentials(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := nativeBridgeGrantFixture(t, s, "owner")
	d, _ := s.serverDirectory()
	d.Servers = []serverPeer{{ID: "offline", Name: "Offline", URL: "http://127.0.0.1:1", TokenEnv: "WEBMUX_NO_NATIVE_TEST_TOKEN", AllowHTTP: true}}
	federationConfig(t, s, d)
	rows := nativeDirectory(t, h, key)
	if len(rows) != 2 || rows[0].ID != "local" || !rows[0].CredentialReady || rows[1].ID != "offline" || rows[1].CredentialReady || len(rows[1].TargetRevision) != 64 {
		t.Fatal("unavailable peer omitted or reported ready", rows)
	}
	response := nativeBridgeRequest(h, "GET", "/api/native-bridge/servers", key, "")
	for _, secret := range []string{key, "http://", "token_env", "credential\""} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("credential or endpoint escaped directory")
		}
	}
}
func TestNativeBridgeFreshPeerSelectionIsRequiredAndChangesInvalidateIt(t *testing.T) {
	a, b, h, _, _ := federationPair(t)
	key := nativeBridgeGrantFixture(t, a, "owner")
	rows := nativeDirectory(t, h, key)
	var rev string
	for _, v := range rows {
		if v.ID == "remote" {
			rev = v.TargetRevision
		}
	}
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/remote/sessions", key, ""), 428)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/remote/sessions", key, rev), 200)
	d, _ := a.serverDirectory()
	d.Servers[0].Name = "Changed selection"
	federationConfig(t, a, d)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/remote/sessions", key, rev), 409)
	_ = b
}
func TestNativeBridgeSavedScopeRemainsSeparateAndOrdinaryPeerKeysCannotUseIt(t *testing.T) {
	a, b, h, _, peerKey := federationPair(t)
	savedCatalogFixture(t, b)
	enableSavedCatalog(t, a, b)
	key := nativeBridgeGrantFixture(t, a, "owner")
	rows := nativeDirectory(t, h, key)
	var rev string
	for _, v := range rows {
		if v.ID == "remote" {
			rev = v.TargetRevision
		}
	}
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/remote/saved-connections", key, rev), 200)
	d, _ := a.serverDirectory()
	for i, g := range d.Grants {
		if g.ID == "phone-bridge" {
			d.Grants[i].SavedConnections = false
		}
	}
	federationConfig(t, a, d)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/remote/saved-connections", key, rev), 403)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/federation/sessions", peerKey, ""), 401) // Receiving grant belongs to b, not a.
}
func TestNativeBridgePurposeValidationAndManagementCannotRetargetAnExistingGrant(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	_ = nativeBridgeGrantFixture(t, s, "owner")
	d, _ := s.serverDirectory()
	original := d.Grants[0]
	for _, bad := range []serverGrant{
		{ID: "bad", Owner: "owner", Credential: strings.Repeat("x", 40), Kind: nativeBridgeGrantKind, NativeBridge: true},
		{ID: "bad", Owner: "owner", Credential: strings.Repeat("x", 40), NativeBridge: true},
		{ID: "bad", Owner: "owner", Credential: strings.Repeat("x", 40), Kind: nativeBridgeGrantKind, NativeBridge: true, ExpiresAt: "invalid"},
	} {
		if validateServerDirectory(serverDirectory{Version: 1, Grants: []serverGrant{bad}}) == nil {
			t.Fatal("invalid purpose/expiry admitted")
		}
	}
	admin := token(t, s, "owner")
	body := directoryJSON(map[string]any{"owner": "other", "token_env": "", "credential": "", "native_bridge": true})
	requireStatus(t, request(h, "PUT", "/api/server-grants/phone-bridge", body, admin), 400)
	d, _ = s.serverDirectory()
	if d.Grants[0] != original {
		t.Fatal("rejected owner change mutated grant")
	}
}

func TestNativeBridgePurposeCannotEnableCredentialHubSharing(t *testing.T) {
	g := serverGrant{ID: "phone", Owner: "owner", Kind: nativeBridgeGrantKind, NativeBridge: true, Credential: strings.Repeat("n", 40), ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}
	if !validServerGrantPurpose(g) {
		t.Fatal("ordinary native bridge purpose rejected")
	}
	g.CredentialSharing = true
	if validServerGrantPurpose(g) {
		t.Fatal("native terminal grant acquired credential hub authority")
	}
}
