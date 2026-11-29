package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func enableCommonConnectionRead(t *testing.T, s *Server) {
	t.Helper()
	directory, err := s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for i := range directory.Grants {
		values := directory.Grants[i].Scopes.values()
		if !directory.Grants[i].Scopes.has("connection.list") {
			values = append(values, "connection.list")
		}
		directory.Grants[i].Scopes = fixtureSessionSet(t, values...)
	}
	federationConfig(t, s, directory)
}
func commonConnectionTestPage(t *testing.T, h http.Handler, key, path string) commonConnectionPage {
	t.Helper()
	response := request(h, "GET", path, "", key)
	requireStatus(t, response, 200)
	var page commonConnectionPage
	if json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Contract != protocol.Contract {
		t.Fatal("invalid connection page")
	}
	return page
}
func TestCommonConnectionsRequireExplicitScopeAndKeepNativeSecretsPrivate(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	savedCatalogFixture(t, s)
	path := "/session-access/v1/runtimes/webmux/connections"
	requireStatus(t, request(h, "GET", path, "", key), 403)
	enableCommonConnectionRead(t, s)
	response := request(h, "GET", path, "", key)
	requireStatus(t, response, 200)
	for _, secret := range []string{"fixture-private", "private_key_path", "password", "passphrase", "token_env"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("private connection field escaped", secret)
		}
	}
	var page commonConnectionPage
	if json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Connections) != 1 || len(page.Credentials) != 1 {
		t.Fatal("missing metadata")
	}
	row := page.Connections[0]
	credential := page.Credentials[0]
	if row.ID != "ssh-host" || row.Endpoint.Hostname != "owned.example" || row.Endpoint.Port != 2222 ||
		row.DefaultCredentialID != "shared-key" || row.Reachability != "unknown" || row.Selection.ResourceKind != "connection" ||
		credential.ID != "shared-key" || credential.Selection.ResourceKind != "credential" || credential.Selection.Owner != row.Selection.Owner || !credential.RequiresUnlock || credential.Availability != "unknown" {
		t.Fatal("incorrect safe projection")
	}
	if row.Selection.Owner.AuthorityID != row.Selection.AuthorityID || row.Selection.Validate() != nil {
		t.Fatal("unbound resource identity")
	}
	response = request(h, "GET", path+"/ssh-host", "", key)
	requireStatus(t, response, 200)
	var status commonConnectionResult
	if json.Unmarshal(response.Body.Bytes(), &status) != nil || protocol.MatchResourceSelection(row.Selection, status.Connection.Selection, time.Now().UnixMilli()) != nil {
		t.Fatal("status changed native identity")
	}
	if len(s.sessions.NativeSelections("owner")) != 0 {
		t.Fatal("metadata read created a session")
	}
	requireStatus(t, request(h, "POST", path+"/ssh-host/sessions", "{}", key), 404)
	for _, query := range []string{"?limit=10000", "?cursor=a&cursor=b", "?cursor=%zz"} {
		requireStatus(t, request(h, "GET", path+query, "", key), 400)
	}
	requireStatus(t, request(h, "GET", path+"/missing", "", key), 404)
}
func TestCommonConnectionsBoundPagesAndRejectABAContinuation(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := commonTerminalGrant(t, s)
	enableCommonConnectionRead(t, s)
	hosts, keys := hostsConfig{Hosts: []catalogRecord{}}, keysConfig{Keys: []catalogRecord{}}
	for i := 0; i < 205; i++ {
		id := fmt.Sprintf("item-%03d", i)
		if i < 201 {
			hosts.Hosts = append(hosts.Hosts, catalogRecord{"id": id, "hostname": "owned.example", "username": "owner", "key_id": id})
		}
		keys.Keys = append(keys.Keys, catalogRecord{"id": id, "type": "ed25519", "description": "Metadata only"})
	}
	if s.store.WriteConfig("hosts.yaml", hosts) != nil || s.store.WriteConfig("keys.yaml", keys) != nil {
		t.Fatal("fixture write failed")
	}
	path := "/session-access/v1/runtimes/webmux/connections"
	page := commonConnectionTestPage(t, h, key, path)
	if len(page.Connections) != 100 || len(page.Credentials) != 100 || page.NextCursor == nil {
		t.Fatal("unbounded or missing first page")
	}
	old := page.Connections[0].Selection
	cursor := *page.NextCursor
	second := commonConnectionTestPage(t, h, key, path+"?cursor="+cursor)
	if second.CatalogRevision != page.CatalogRevision {
		t.Fatal("unchanged page lost catalog identity")
	}
	if len(second.Connections) != 100 || len(second.Credentials) != 100 || second.NextCursor == nil {
		t.Fatal("incorrect second page")
	}
	third := commonConnectionTestPage(t, h, key, path+"?cursor="+*second.NextCursor)
	if len(third.Connections) != 1 || len(third.Credentials) != 5 || third.NextCursor != nil {
		t.Fatal("incorrect final page")
	}
	changed := hostsConfig{Hosts: []catalogRecord{{"id": "temporary", "hostname": "changed.example"}}}
	if s.store.WriteConfig("hosts.yaml", changed) != nil || s.store.WriteConfig("hosts.yaml", hosts) != nil {
		t.Fatal("ABA write failed")
	}
	requireStatus(t, request(h, "GET", path+"?cursor="+cursor, "", key), 409)
	fresh := commonConnectionTestPage(t, h, key, path)
	if protocol.MatchResourceSelection(old, fresh.Connections[0].Selection, time.Now().UnixMilli()) != protocol.ErrSelectionChanged {
		t.Fatal("ABA restored a resource binding")
	}
}

type connectionProviderFixture struct {
	base   *httpRuntimeFixture
	mode   atomic.Value
	onRead atomic.Value
	posts  atomic.Int32
}

func installConnectionProvider(t *testing.T, base *httpRuntimeFixture) *connectionProviderFixture {
	t.Helper()
	f := &connectionProviderFixture{base: base}
	f.mode.Store("")
	f.onRead.Store(func() {})
	profile := base.profile
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+base.nativeKey || r.Header.Get("Cookie") != "" {
			t.Error("wrong native credential")
			writeError(w, 401, "fixture")
			return
		}
		if r.Method != "GET" {
			f.posts.Add(1)
			writeError(w, 405, "fixture")
			return
		}
		runtime := commonRuntime{AuthorityID: profile.AuthorityID, HostID: profile.HostID, RuntimeID: profile.RuntimeID,
			RuntimeIncarnation: "native-connection-a", Owner: profile.NativeOwner, Kind: "native.connections", DisplayName: "Owned native",
			Capabilities: []string{"connection.list"}}
		if r.URL.Path == "/session-access/v1" {
			writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "authenticated_principal": profile.NativePrincipal,
				"runtimes": []commonRuntime{runtime}, "observed_at_ms": time.Now().UnixMilli()})
			return
		}
		f.onRead.Load().(func())()
		mode := f.mode.Load().(string)
		if mode == "unavailable" {
			writeError(w, 503, "fixture")
			return
		}
		if mode == "redirect" {
			w.Header().Set("Location", "https://never-contact.invalid/")
			w.WriteHeader(302)
			return
		}
		selected := protocol.ResourceSelection{Contract: protocol.ResourceContract, AuthorityID: runtime.AuthorityID, AuthorityEpoch: "native-epoch",
			HostID: runtime.HostID, RuntimeID: runtime.RuntimeID, RuntimeIncarnation: runtime.RuntimeIncarnation, Owner: runtime.Owner,
			ResourceKind: "connection", ResourceID: "host:remote", ResourceIncarnation: "native-config-version", Revision: "native-revision",
			ExpiresAtMS: time.Now().Add(30 * time.Second).UnixMilli()}
		switch mode {
		case "wrong-owner":
			selected.Owner.SubjectID = "foreign"
		case "wrong-host":
			selected.HostID = "foreign"
		case "replaced-runtime":
			selected.RuntimeIncarnation = "replaced"
		case "wrong-kind":
			selected.ResourceKind = "credential"
		case "expired":
			selected.ExpiresAtMS = time.Now().Add(-time.Second).UnixMilli()
		}
		row := map[string]any{"id": "host:remote", "kind": "saved-connection", "display_name": "Owned remote", "selection": selected,
			"endpoint":              map[string]any{"hostname": "owned.remote", "port": 22, "username": "owner", "transport": "ssh", "password": "fixture-private-password"},
			"default_credential_id": "key:remote", "reachability": "reachable", "private_key_path": "/fixture-private-key"}
		credentialSelected := selected
		credentialSelected.ResourceKind = "credential"
		credentialSelected.ResourceID = "key:remote"
		credentialSelected.ResourceIncarnation = "key-version"
		if mode == "wrong-credential-owner" {
			credentialSelected.Owner.SubjectID = "foreign"
		}
		if mode == "wrong-credential-kind" {
			credentialSelected.ResourceKind = "connection"
		}
		if mode == "expired-credential" {
			credentialSelected.ExpiresAtMS = time.Now().Add(-time.Second).UnixMilli()
		}
		credential := map[string]any{"selection": credentialSelected, "id": "key:remote", "kind": "ssh-key", "display_name": "Owned key", "algorithm": "ed25519",
			"requires_unlock": true, "availability": "available", "passphrase": "fixture-private-passphrase"}
		if mode == "null-unlock" {
			credential["requires_unlock"] = nil
		}
		observed := time.Now().UnixMilli()
		if mode == "stale" {
			observed -= 60000
		}
		if mode == "future" {
			observed += 60000
		}
		rows := []any{row}
		if mode == "duplicate" {
			rows = append(rows, row)
		}
		refs := []any{credential}
		if mode == "duplicate-credential" {
			refs = append(refs, credential)
		}
		var body any = map[string]any{"catalog_revision": "native-catalog-revision", "contract": protocol.Contract, "connections": rows, "credential_refs": refs,
			"next_cursor": nil, "observed_at_ms": observed, "password": "fixture-private-root"}
		if strings.HasSuffix(r.URL.Path, "/host:remote") {
			body = map[string]any{"catalog_revision": "native-catalog-revision", "contract": protocol.Contract, "connection": row, "observed_at_ms": observed}
		}
		raw, _ := json.Marshal(body)
		if mode == "duplicate-wire" {
			raw = []byte(strings.Replace(string(raw), "\"hostname\":\"owned.remote\"", "\"hostname\":\"wrong\",\"hostname\":\"owned.remote\"", 1))
		}
		if mode == "duplicate-root" {
			raw = []byte(strings.Replace(string(raw), "\"contract\":\""+protocol.Contract+"\"", "\"contract\":\"wrong\",\"contract\":\""+protocol.Contract+"\"", 1))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}))
	t.Cleanup(provider.Close)
	base.profile.URL = provider.URL
	if base.s.store.WriteConfig("session-access.yaml", sessionRuntimeProfiles{Version: 1, Providers: []sessionRuntimeProfile{base.profile}}) != nil {
		t.Fatal("provider enrollment failed")
	}
	enableCommonConnectionRead(t, base.s)
	return f
}
func TestCommonConnectionsGenericProviderProjectsMetadataAndRejectsStaleOrAmbiguousSources(t *testing.T) {
	base := newHTTPRuntimeFixture(t)
	f := installConnectionProvider(t, base)
	path := "/session-access/v1/runtimes/mac/connections"
	response := request(base.handler, "GET", path, "", base.key)
	requireStatus(t, response, 200)
	if strings.Contains(response.Body.String(), "fixture-private") || strings.Contains(response.Body.String(), "reachable") ||
		strings.Contains(response.Body.String(), "\"availability\":\"available\"") {
		t.Fatal("unverified metadata or secrets escaped")
	}
	page := commonConnectionTestPage(t, base.handler, base.key, path)
	if page.Connections[0].Selection.Owner != base.profile.NativeOwner || page.Connections[0].Selection.HostID != base.profile.HostID {
		t.Fatal("native identity was rewritten")
	}
	requireStatus(t, request(base.handler, "GET", path+"/host:remote", "", base.key), 200)
	for _, mode := range []string{"wrong-owner", "wrong-host", "replaced-runtime", "wrong-kind", "expired", "stale", "future", "duplicate", "null-unlock", "duplicate-wire", "duplicate-root", "wrong-credential-owner", "wrong-credential-kind", "expired-credential", "duplicate-credential", "unavailable", "redirect"} {
		f.mode.Store(mode)
		requireStatus(t, request(base.handler, "GET", path, "", base.key), 502)
	}
	if f.posts.Load() != 0 {
		t.Fatal("connection read sent a mutation")
	}
}
func TestCommonConnectionsProviderRevocationDuringReadWithholdsResult(t *testing.T) {
	base := newHTTPRuntimeFixture(t)
	f := installConnectionProvider(t, base)
	f.onRead.Store(func() {
		directory, _ := base.s.serverDirectory()
		directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
		federationConfig(t, base.s, directory)
	})
	requireStatus(t, request(base.handler, "GET", "/session-access/v1/runtimes/mac/connections", "", base.key), 409)
}
func TestCommonConnectionsPeerScopesNativeIdentityAndLateAuthorityCut(t *testing.T) {
	f := newCommonPeerFixture(t)
	provider := installConnectionProvider(t, f.target)
	enableCommonConnectionRead(t, f.source)
	savedCatalogFixture(t, f.target.s)
	path := "/session-access/v1/peers/remote/runtimes/webmux/connections"
	revision := peerSelection(t, f.handler, f.key, "remote")
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, path, ""), 428)
	local := commonPeerReadRequest(f.handler, f.key, path, revision)
	requireStatus(t, local, 200)
	var page commonConnectionPage
	if json.Unmarshal(local.Body.Bytes(), &page) != nil || page.Connections[0].Selection.Owner != f.sourcePeerPrincipal(t) {
		t.Fatal("peer native owner changed")
	}
	nativePath := "/session-access/v1/peers/remote/runtimes/mac/connections"
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, nativePath, revision), 200)
	provider.onRead.Store(func() {
		directory, _ := f.source.serverDirectory()
		directory.Servers[0].SessionOwner = "different"
		federationConfig(t, f.source, directory)
	})
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, nativePath, revision), 409)
}
func (f *commonPeerFixture) sourcePeerPrincipal(t *testing.T) protocol.Principal {
	t.Helper()
	directory, err := f.source.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	return directory.Servers[0].SessionPrincipal
}
func TestCommonConnectionsConcurrentPeersKeepSameNamedResourcesOnTheirNativeHosts(t *testing.T) {
	first, second := newCommonPeerFixture(t), newCommonPeerFixture(t)
	for _, f := range []*commonPeerFixture{first, second} {
		enableCommonConnectionRead(t, f.target.s)
		savedCatalogFixture(t, f.target.s)
	}
	enableCommonConnectionRead(t, first.source)
	d, _ := first.source.serverDirectory()
	other, _ := second.source.serverDirectory()
	peer := other.Servers[0]
	peer.ID = "second"
	d.Servers = append(d.Servers, peer)
	federationConfig(t, first.source, d)
	revisions := map[string]string{"remote": peerSelection(t, first.handler, first.key, "remote"), "second": peerSelection(t, first.handler, first.key, "second")}
	type observed struct{ id, host, resource string }
	results := make(chan observed, 2)
	var wg sync.WaitGroup
	for _, id := range []string{"remote", "second"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			response := commonPeerReadRequest(first.handler, first.key, "/session-access/v1/peers/"+id+"/runtimes/webmux/connections", revisions[id])
			if response.Code != 200 {
				t.Error("peer read failed", response.Code)
				return
			}
			var page commonConnectionPage
			if json.Unmarshal(response.Body.Bytes(), &page) != nil || len(page.Connections) != 1 {
				t.Error("peer resource missing")
				return
			}
			results <- observed{id, page.Connections[0].Selection.HostID, page.Connections[0].ID}
		}(id)
	}
	wg.Wait()
	close(results)
	seen := map[string]observed{}
	for result := range results {
		seen[result.id] = result
	}
	if len(seen) != 2 || seen["remote"].host == seen["second"].host || seen["remote"].resource != seen["second"].resource {
		t.Fatal("peer resource identity was collapsed")
	}
}

func TestCommonConnectionsRequireReadScopeAtBothPeerHops(t *testing.T) {
	f := newCommonPeerFixture(t)
	savedCatalogFixture(t, f.target.s)
	path := "/session-access/v1/peers/remote/runtimes/webmux/connections"
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, path, peerSelection(t, f.handler, f.key, "remote")), 403)
	enableCommonConnectionRead(t, f.source)
	revision := peerSelection(t, f.handler, f.key, "remote")
	requireStatus(t, request(f.target.handler, "GET", "/session-access/v1/runtimes/webmux/connections", "", f.peerKey), 403)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, path, revision), 501)
	enableCommonConnectionRead(t, f.target.s)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, path, revision), 200)
}
func TestCommonConnectionsProviderProfileReplacementDuringReadWithholdsResult(t *testing.T) {
	base := newHTTPRuntimeFixture(t)
	f := installConnectionProvider(t, base)
	f.onRead.Store(func() {
		changed := base.profile
		changed.URL = "http://127.0.0.1:1"
		if base.s.store.WriteConfig("session-access.yaml", sessionRuntimeProfiles{Version: 1, Providers: []sessionRuntimeProfile{changed}}) != nil {
			t.Error("profile replacement failed")
		}
	})
	requireStatus(t, request(base.handler, "GET", "/session-access/v1/runtimes/mac/connections", "", base.key), 409)
	if f.posts.Load() != 0 {
		t.Fatal("profile replacement caused a mutation")
	}
}
