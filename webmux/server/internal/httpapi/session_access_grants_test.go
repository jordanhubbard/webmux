package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func fixtureSessionSet(t *testing.T, values ...string) sessionGrantSet {
	t.Helper()
	var s sessionGrantSet
	if err := s.assign(values); err != nil {
		t.Fatal(err)
	}
	return s
}
func sessionClientGrantFixture(t *testing.T, s *Server, owner string) string {
	t.Helper()
	secret := strings.Repeat("session-owner-fixture-", 3)
	grant := serverGrant{ID: "session-client", Owner: owner, Credential: secret, Kind: sessionClientGrantKind,
		Scopes: fixtureSessionSet(t, "session.read", "session.message"), Runtimes: fixtureSessionSet(t, "mac"),
		ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}
	d, err := s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Version = 1
	d.Grants = append(d.Grants, grant)
	federationConfig(t, s, d)
	return secret
}
func TestSessionGrantSetsAreCanonicalComparableAndBounded(t *testing.T) {
	var a, b sessionGrantSet
	if json.Unmarshal([]byte(`["session.message","session.read"]`), &a) != nil ||
		json.Unmarshal([]byte(`["session.read","session.message"]`), &b) != nil || a != b {
		t.Fatal("set order changed authority")
	}
	raw, _ := json.Marshal(a)
	if string(raw) != `["session.message","session.read"]` {
		t.Fatal(string(raw))
	}
	for _, bad := range []string{`null`, `{}`, `[""]`, `["session.read","session.read"]`, `["session.read
"]`} {
		var value sessionGrantSet
		if json.Unmarshal([]byte(bad), &value) == nil {
			t.Fatal("accepted ambiguous set", bad)
		}
	}
	var tooMany []string
	for i := 0; i < 33; i++ {
		tooMany = append(tooMany, string(rune('a'+i)))
	}
	var value sessionGrantSet
	if value.assign(tooMany) == nil {
		t.Fatal("unbounded set")
	}
	yamlRaw, err := yaml.Marshal(struct {
		Scopes sessionGrantSet `yaml:"scopes"`
	}{a})
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Scopes sessionGrantSet `yaml:"scopes"`
	}
	if yaml.Unmarshal(yamlRaw, &back) != nil || back.Scopes != a {
		t.Fatal("YAML altered authority")
	}
}
func TestSessionClientPurposeRequiresScopesAudienceAndNoAdministrativeFlags(t *testing.T) {
	base := serverGrant{Kind: sessionClientGrantKind, Scopes: fixtureSessionSet(t, "session.read"),
		Runtimes: fixtureSessionSet(t, "mac"), ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}
	if !validServerGrantPurpose(base) {
		t.Fatal("valid session client refused")
	}
	tests := map[string]func(*serverGrant){
		"missing-scopes":       func(g *serverGrant) { g.Scopes = "" },
		"missing-audience":     func(g *serverGrant) { g.Runtimes = "" },
		"malformed-expiry":     func(g *serverGrant) { g.ExpiresAt = "not-a-date" },
		"unknown-scope":        func(g *serverGrant) { g.Scopes = fixtureSessionSet(t, "admin") },
		"wildcard-runtime":     func(g *serverGrant) { g.Runtimes = fixtureSessionSet(t, "all") },
		"native-route":         func(g *serverGrant) { g.NativeBridge = true },
		"credential-export":    func(g *serverGrant) { g.CredentialSharing = true },
		"coordination":         func(g *serverGrant) { g.Coordination = true },
		"sender-impersonation": func(g *serverGrant) { g.SourceNode = "foreign" },
		"legacy-saved-access":  func(g *serverGrant) { g.SavedConnections = true },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			g := base
			change(&g)
			if validServerGrantPurpose(g) {
				t.Fatal("purpose expanded")
			}
		})
	}
	legacy := serverGrant{Kind: nativeBridgeGrantKind, NativeBridge: true, ExpiresAt: base.ExpiresAt}
	if !validServerGrantPurpose(legacy) {
		t.Fatal("legacy purpose changed")
	}
	legacy.Scopes = base.Scopes
	legacy.Runtimes = base.Runtimes
	if validServerGrantPurpose(legacy) {
		t.Fatal("legacy purpose silently gained runtime scopes")
	}
}
func TestSessionClientCannotBorrowLegacyRoutesOrForgeItsPurpose(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := sessionClientGrantFixture(t, s, "owner")
	for _, path := range []string{"/api/federation/sessions", "/api/federation/mac/bridge", "/api/native-bridge", "/api/auth/me", "/api/servers"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Authorization", "Bearer "+key)
		request.Header.Set("X-WebMux-Session-Client", "true")
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code == 200 {
			t.Fatal("session client borrowed legacy authority", path)
		}
	}
}
func TestSessionRouterBindsRuntimeScopeAndFreshGrant(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	key := sessionClientGrantFixture(t, s, "owner")
	called := 0
	router := http.NewServeMux()
	router.Handle("GET /session-access/v1/runtimes/{runtime}/sessions",
		s.sessionAccessInbound(func(w http.ResponseWriter, r *http.Request, owner string) {
			called++
			expected := r.Context().Value(federationContextKey{}).(serverGrant)
			d, _ := s.serverDirectory()
			d.Grants[0].Scopes = fixtureSessionSet(t, "session.message")
			federationConfig(t, s, d)
			if s.sessionAccessCurrent(r, expected) {
				t.Fatal("scope revocation did not change authority")
			}
			w.WriteHeader(204)
		}, "session.read", true))
	requireStatus(t, nativeBridgeRequest(router, "GET", "/session-access/v1/runtimes/codex/sessions", key, ""), 403)
	requireStatus(t, nativeBridgeRequest(router, "GET", "/session-access/v1/runtimes/mac/sessions", key, ""), 204)
	requireStatus(t, nativeBridgeRequest(router, "GET", "/session-access/v1/runtimes/mac/sessions", key, ""), 403)
	if called != 1 {
		t.Fatal("ungranted calls reached handler")
	}
}
func TestManagedSessionGrantReadIsMetadataOnly(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := sessionClientGrantFixture(t, s, "owner")
	response := request(h, "GET", "/api/server-directory", "", token(t, s, "owner"))
	requireStatus(t, response, 200)
	if strings.Contains(response.Body.String(), key) || strings.Contains(response.Body.String(), `"credential":`) {
		t.Fatal("session credential escaped")
	}
	var value struct {
		Grants []managedGrant `json:"grants"`
	}
	if json.Unmarshal(response.Body.Bytes(), &value) != nil || len(value.Grants) != 1 ||
		!value.Grants[0].Scopes.has("session.read") || !value.Grants[0].Runtimes.has("mac") {
		t.Fatal("grant metadata missing")
	}
}

func TestManagedSessionGrantPreservesScopesAndRejectsOwnerOrPurposeChanges(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := sessionClientGrantFixture(t, s, "owner")
	admin := token(t, s, "owner")
	before, _ := s.serverDirectory()
	original := before.Grants[0]
	requireStatus(t, request(h, "PUT", "/api/server-grants/session-client",
		directoryJSON(map[string]any{"owner": "owner", "credential": key}), admin), 204)
	after, _ := s.serverDirectory()
	if after.Grants[0].Scopes != original.Scopes || after.Grants[0].Runtimes != original.Runtimes {
		t.Fatal("omitted capabilities changed authority")
	}
	for _, change := range []map[string]any{
		{"owner": "other", "credential": key},
		{"owner": "owner", "credential": key, "kind": "server"},
		{"owner": "owner", "credential": key, "scopes": []string{}},
		{"owner": "owner", "credential": key, "runtimes": []string{"all"}},
	} {
		stable, _ := s.serverDirectory()
		requireStatus(t, request(h, "PUT", "/api/server-grants/session-client", directoryJSON(change), admin), 400)
		current, _ := s.serverDirectory()
		if current.Grants[0] != stable.Grants[0] {
			t.Fatal("rejected update changed authority")
		}
	}
	requireStatus(t, request(h, "PUT", "/api/server-grants/session-client",
		directoryJSON(map[string]any{"owner": "owner", "credential": key, "scopes": []string{"session.read"}, "runtimes": []string{"codex"}}), admin), 204)
	updated, _ := s.serverDirectory()
	if updated.Grants[0].Scopes.has("session.message") || !updated.Grants[0].Runtimes.has("codex") {
		t.Fatal("explicit capability edit was not applied")
	}
}

func TestCommonSessionMetadataRemainsAvailableAtTerminalCapacity(t *testing.T) {
	for _, global := range []bool{false, true} {
		t.Run(map[bool]string{false: "client", true: "global"}[global], func(t *testing.T) {
			s, h := fixture(t, "local")
			federationAccounts(t, s)
			key := commonTerminalGrant(t, s)
			count := 4
			if global {
				count = 32
			}
			for i := 0; i < count; i++ {
				grant := "session-client"
				if global {
					grant = string(rune('a' + i/4))
				}
				release, ok := s.reserveNativeTerminalStream(grant)
				if !ok {
					t.Fatal("terminal capacity unavailable before its limit")
				}
				defer release()
			}
			for _, path := range []string{"/session-access/v1", "/session-access/v1/peers", "/session-access/v1/runtimes/webmux/sessions"} {
				requireStatus(t, request(h, "GET", path, "", key), 200)
			}
			if release, ok := s.reserveNativeTerminalStream("session-client"); ok {
				release()
				t.Fatal("metadata access weakened the terminal limit")
			}
		})
	}
}

func TestCommonSessionRequestCapacityIsBoundedBeforeNativeDispatch(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	key := sessionClientGrantFixture(t, s, "owner")
	entered := make(chan struct{}, 4)
	released := make(chan struct{})
	done := make(chan int, 4)
	var once sync.Once
	cleanup := func() { once.Do(func() { close(released) }) }
	defer cleanup()
	router := http.NewServeMux()
	router.Handle("GET /status", s.sessionAccessInbound(func(w http.ResponseWriter, r *http.Request, owner string) {
		entered <- struct{}{}
		<-released
		w.WriteHeader(204)
	}, "session.read", false))
	for i := 0; i < 4; i++ {
		go func() { done <- request(router, "GET", "/status", "", key).Code }()
	}
	for i := 0; i < 4; i++ {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("requests did not reach native admission")
		}
	}
	requireStatus(t, request(router, "GET", "/status", "", key), 503)
	streamRelease, ok := s.reserveNativeTerminalStream("session-client")
	if !ok {
		t.Fatal("short requests consumed long-lived terminal capacity")
	}
	streamRelease()
	cleanup()
	for i := 0; i < 4; i++ {
		select {
		case code := <-done:
			if code != 204 {
				t.Fatal(code)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("admitted request did not drain")
		}
	}
}

func TestCommonSessionResponsesBindReceivingAccount(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	for _, path := range []string{"/session-access/v1", "/session-access/v1/peers", "/session-access/v1/runtimes/webmux/sessions"} {
		response := request(h, "GET", path, "", key)
		requireStatus(t, response, 200)
		if response.Header().Get("X-WebMux-Native-Account") != "b3duZXI" {
			t.Fatal("missing authenticated receiving account binding")
		}
	}
}

func TestNonExpiringSessionClientRetainsScopeAudiencePurposeAndRevocation(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := sessionClientGrantFixture(t, s, "owner")
	d, _ := s.serverDirectory()
	d.Grants[0].ExpiresAt = ""
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux")
	federationConfig(t, s, d)
	if !activeServerGrant(d.Grants[0], time.Now().AddDate(100, 0, 0)) {
		t.Fatal("explicit non-expiring session client refused")
	}
	requireStatus(t, request(h, "GET", "/session-access/v1", "", key), 200)
	requireStatus(t, request(h, "GET", "/session-access/v1/peers", "", key), 200)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/codex/sessions", "", key), 403)
	requireStatus(t, request(h, "POST", "/session-access/v1/runtimes/webmux/sessions/exact/messages", `{}`, key), 403)
	for _, path := range []string{"/api/federation/sessions", "/api/native-bridge", "/api/servers"} {
		if response := request(h, "GET", path, "", key); response.Code == 200 {
			t.Fatal("non-expiring session client gained unrelated routes", path)
		}
	}
	d.Grants[0].ExpiresAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	federationConfig(t, s, d)
	requireStatus(t, request(h, "GET", "/session-access/v1/peers", "", key), 401)
	d.Grants[0].ExpiresAt = ""
	federationConfig(t, s, d)
	requireStatus(t, request(h, "GET", "/session-access/v1/peers", "", key), 200)
	d.Grants = nil
	federationConfig(t, s, d)
	requireStatus(t, request(h, "GET", "/session-access/v1/peers", "", key), 401)
	legacy := serverGrant{Kind: nativeBridgeGrantKind, NativeBridge: true}
	if validServerGrantPurpose(legacy) || activeServerGrant(legacy, time.Now()) {
		t.Fatal("native bridge expiry boundary changed")
	}
}
