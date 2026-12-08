package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

type commonPeerFixture struct {
	source   *Server
	handler  http.Handler
	key      string
	target   *httpRuntimeFixture
	receiver *httptest.Server
	peerKey  string
}

func newCommonPeerFixture(t *testing.T) *commonPeerFixture {
	t.Helper()
	target := newHTTPRuntimeFixture(t)
	peerKey := strings.Repeat("receiving-peer-fixture-", 3)
	grant, _ := target.s.serverDirectory()
	grant.Grants[0].Credential = peerKey
	federationConfig(t, target.s, grant)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+peerKey || r.Header.Get("Cookie") != "" {
			t.Error("peer routing forwarded the wrong credential or cookie")
			writeError(w, 401, "fixture")
			return
		}
		target.handler.ServeHTTP(w, r)
	}))
	t.Cleanup(receiver.Close)
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	directory, _ := source.serverDirectory()
	directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "terminal.observe", "terminal.input")
	directory.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "mac")
	federationConfig(t, source, directory)
	runtime, err := target.s.commonTerminalRuntime("owner", grant.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	directory, _ = source.serverDirectory()
	directory.Servers = []serverPeer{
		{ID: "remote", Name: "Configured fixture", URL: receiver.URL, AllowHTTP: true, Credential: peerKey,
			SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "webmux", "mac")},
		{ID: "legacy", Name: "Unenrolled fixture", URL: receiver.URL, AllowHTTP: true, Credential: peerKey},
	}
	federationConfig(t, source, directory)
	return &commonPeerFixture{source: source, handler: h, key: key, target: target, receiver: receiver, peerKey: peerKey}
}
func commonPeerDirectory(t *testing.T, h http.Handler, key string) []commonPeerView {
	t.Helper()
	response := request(h, "GET", "/session-access/v1/peers", "", key)
	requireStatus(t, response, 200)
	var body struct {
		Contract string           `json:"contract"`
		Peers    []commonPeerView `json:"peers"`
	}
	if json.Unmarshal(response.Body.Bytes(), &body) != nil || body.Contract != protocol.Contract {
		t.Fatal("invalid common peer directory")
	}
	return body.Peers
}
func peerSelection(t *testing.T, h http.Handler, key, id string) string {
	t.Helper()
	for _, p := range commonPeerDirectory(t, h, key) {
		if p.ID == id {
			return p.PeerSelection
		}
	}
	t.Fatal("peer absent from owned directory")
	return ""
}
func commonPeerReadRequest(h http.Handler, key, path, selection string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Authorization", "Bearer "+key)
	if selection != "" {
		r.Header.Set("X-Peer-Selection", selection)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestCommonPeerDirectorySeparatesEnrollmentFromReachabilityAndHidesCredentials(t *testing.T) {
	f := newCommonPeerFixture(t)
	response := request(f.handler, "GET", "/session-access/v1/peers", "", f.key)
	requireStatus(t, response, 200)
	if strings.Contains(response.Body.String(), f.peerKey) || strings.Contains(response.Body.String(), f.target.nativeKey) || strings.Contains(response.Body.String(), f.receiver.URL) {
		t.Fatal("peer metadata exposed private connection data")
	}
	peers := commonPeerDirectory(t, f.handler, f.key)
	if len(peers) != 3 {
		t.Fatal("configured peer omitted")
	}
	for _, p := range peers {
		if p.Reachability != "unknown" || len(p.PeerSelection) != 64 {
			t.Fatal("directory claimed live reachability or omitted its selection")
		}
		if (p.ID == "legacy") == p.Enrolled {
			t.Fatal("unenrolled peer gained session access")
		}
	}
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/legacy", peerSelection(t, f.handler, f.key, "legacy")), 503)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", ""), 428)
}
func TestCommonPeerReadsNativeRuntimeAndSessionMetadataThroughOnePinnedHop(t *testing.T) {
	f := newCommonPeerFixture(t)
	revision := peerSelection(t, f.handler, f.key, "remote")
	root := commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision)
	requireStatus(t, root, 200)
	var description commonPeerDescription
	if json.Unmarshal(root.Body.Bytes(), &description) != nil || len(description.Runtimes) != 2 {
		t.Fatal("native runtime inventory missing")
	}
	for _, runtime := range description.Runtimes {
		if runtime.RuntimeID == "webmux" && runtime.AuthorityID == "" {
			t.Fatal("native authority omitted")
		}
	}
	path := "/session-access/v1/peers/remote/runtimes/mac/sessions"
	listing := commonPeerReadRequest(f.handler, f.key, path, revision)
	requireStatus(t, listing, 200)
	var page struct {
		Sessions     []commonSession `json:"sessions"`
		ReceivedAtMS int64           `json:"received_at_ms"`
	}
	if json.Unmarshal(listing.Body.Bytes(), &page) != nil || len(page.Sessions) != 1 || page.ReceivedAtMS <= 0 {
		t.Fatal("peer native metadata unavailable")
	}
	if page.Sessions[0].Selection != f.target.selection || page.Sessions[0].Reachability != "unknown" {
		t.Fatal("peer replaced native session identity or invented reachability")
	}
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, path+"/agent-fixture", revision), 200)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, path+"?limit=10000", revision), 400)
	// No recursive peer path or arbitrary native endpoint is exposed.
	denied := request(f.handler, "POST", path+"/agent-fixture/messages", "{}", f.key)
	if denied.Code < 400 {
		t.Fatal("peer read surface admitted a write")
	}
}
func TestCommonPeerOwnerAudienceAndNativePrincipalStayExplicit(t *testing.T) {
	f := newCommonPeerFixture(t)
	directory, _ := f.source.serverDirectory()
	directory.Servers[0].SessionRuntimes = fixtureSessionSet(t, "webmux")
	federationConfig(t, f.source, directory)
	revision := peerSelection(t, f.handler, f.key, "remote")
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote/runtimes/mac/sessions", revision), 403)
	directory.Servers[0].SessionRuntimes = fixtureSessionSet(t, "webmux", "mac")
	directory.Servers[0].SessionPrincipal.SubjectID = "account:wrong"
	federationConfig(t, f.source, directory)
	revision = peerSelection(t, f.handler, f.key, "remote")
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision), 502)
	directory.Servers[0].SessionOwner = "other"
	federationConfig(t, f.source, directory)
	for _, peer := range commonPeerDirectory(t, f.handler, f.key) {
		if peer.ID == "remote" {
			t.Fatal("foreign owner mapping exposed")
		}
	}
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision), 404)
}
func TestCommonPeerSelectionCannotSurviveAChangedCredentialOrProfile(t *testing.T) {
	f := newCommonPeerFixture(t)
	revision := peerSelection(t, f.handler, f.key, "remote")
	directory, _ := f.source.serverDirectory()
	directory.Servers[0].Credential = strings.Repeat("replacement-peer-fixture-", 3)
	federationConfig(t, f.source, directory)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision), 409)
	directory.Servers[0].Credential = f.peerKey
	directory.Servers[0].SessionRuntimes = fixtureSessionSet(t, "webmux")
	federationConfig(t, f.source, directory)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision), 409)
}
func TestCommonPeerReadWithholdsHeldBytesAfterCallerRevocation(t *testing.T) {
	f := newCommonPeerFixture(t)
	entered, released := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(released) }) }
	defer unblock()
	held := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := httptest.NewRecorder()
		f.target.handler.ServeHTTP(body, r)
		entered <- struct{}{}
		<-released
		for k, values := range body.Header() {
			for _, v := range values {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(body.Code)
		_, _ = io.Copy(w, body.Body)
	}))
	defer func() { unblock(); held.Close() }()
	directory, _ := f.source.serverDirectory()
	directory.Servers[0].URL = held.URL
	federationConfig(t, f.source, directory)
	revision := peerSelection(t, f.handler, f.key, "remote")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("peer read did not reach held response")
	}
	directory, _ = f.source.serverDirectory()
	directory.Grants[0].Credential = strings.Repeat("revoked-source-fixture-", 3)
	federationConfig(t, f.source, directory)
	unblock()
	select {
	case response := <-done:
		requireStatus(t, response, 409)
	case <-time.After(3 * time.Second):
		t.Fatal("held peer read did not drain")
	}
}
func TestCommonPeerManagementPreservesOmittedEnrollmentAndRequiresDeliberateOwnerRemapping(t *testing.T) {
	f := newCommonPeerFixture(t)
	admin := token(t, f.source, "owner")
	directory, _ := f.source.serverDirectory()
	original := directory.Servers[0]
	body := map[string]any{"name": "Renamed fixture", "url": original.URL, "allow_http": true, "credential": f.peerKey}
	requireStatus(t, request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin), 204)
	current, _ := f.source.serverDirectory()
	if current.Servers[0].SessionOwner != original.SessionOwner || current.Servers[0].SessionPrincipal != original.SessionPrincipal || current.Servers[0].SessionRuntimes != original.SessionRuntimes {
		t.Fatal("metadata edit changed peer enrollment")
	}
	body["session_owner"] = "other"
	requireStatus(t, request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin), 400)
	current, _ = f.source.serverDirectory()
	if current.Servers[0].SessionOwner != "owner" {
		t.Fatal("rejected mapping changed owner")
	}
	body["session_owner"] = ""
	requireStatus(t, request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin), 204)
	current, _ = f.source.serverDirectory()
	if current.Servers[0].SessionPrincipal != (protocol.Principal{}) || current.Servers[0].SessionRuntimes != "" {
		t.Fatal("disabled mapping retained delegation")
	}
}

func TestCommonPeerConcurrentReadsRetainEachHostsNativeSessionIdentity(t *testing.T) {
	first := newCommonPeerFixture(t)
	second := newCommonPeerFixture(t)
	firstIDs := nativeSessionFixture(t, first.target.s, 1)
	secondIDs := nativeSessionFixture(t, second.target.s, 1)
	directory, _ := first.source.serverDirectory()
	other, _ := second.source.serverDirectory()
	peer := other.Servers[0]
	peer.ID = "second-peer"
	peer.Name = "Second configured fixture"
	directory.Servers = append(directory.Servers, peer)
	federationConfig(t, first.source, directory)
	revisions := map[string]string{
		"remote":      peerSelection(t, first.handler, first.key, "remote"),
		"second-peer": peerSelection(t, first.handler, first.key, "second-peer"),
	}
	type reply struct {
		peer     string
		response *httptest.ResponseRecorder
	}
	results := make(chan reply, 2)
	for _, id := range []string{"remote", "second-peer"} {
		go func(id string) {
			results <- reply{id, commonPeerReadRequest(first.handler, first.key,
				"/session-access/v1/peers/"+id+"/runtimes/webmux/sessions", revisions[id])}
		}(id)
	}
	expected := map[string]string{"remote": firstIDs[0], "second-peer": secondIDs[0]}
	authorities := map[string]string{}
	for i := 0; i < 2; i++ {
		select {
		case result := <-results:
			requireStatus(t, result.response, 200)
			var page struct{ Sessions []commonSession }
			if json.Unmarshal(result.response.Body.Bytes(), &page) != nil || len(page.Sessions) != 1 ||
				page.Sessions[0].ID != expected[result.peer] {
				t.Fatal("concurrent peer request changed native target")
			}
			authorities[result.peer] = page.Sessions[0].Selection.AuthorityID
		case <-time.After(8 * time.Second):
			t.Fatal("concurrent peer read did not complete")
		}
	}
	if authorities["remote"] == authorities["second-peer"] {
		t.Fatal("distinct native hosts lost authority identity")
	}
}

// A fleet credential is not evidence that the same grant permits native
// sessions. Enrollment must preserve the previously authorized native grant.
func TestFleetCredentialReplacementPreservesNativeSessionAccess(t *testing.T) {
	f := newCommonPeerFixture(t)
	receiver := httptest.NewServer(f.target.handler)
	defer receiver.Close()
	d, _ := f.source.serverDirectory()
	d.Servers[0].URL = receiver.URL
	federationConfig(t, f.source, d)
	nativeBefore := peerSelection(t, f.handler, f.key, "remote")
	coordKey := strings.Repeat("coordination-only-fixture-", 3)
	target, _ := f.target.s.serverDirectory()
	target.Grants = append(target.Grants, serverGrant{ID: "coordination", Owner: "owner", Credential: coordKey, Coordination: true})
	federationConfig(t, f.target.s, target)
	admin := token(t, f.source, "owner")
	body := map[string]any{"name": "Remote", "url": receiver.URL, "allow_http": true, "credential": coordKey}
	requireStatus(t, request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin), 204)
	// Old selections are invalid after a directory edit; fresh ones still use the
	// native credential. The ordinary federation path uses the replacement grant.
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", nativeBefore), 409)
	revision := peerSelection(t, f.handler, f.key, "remote")
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision), 200)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote/runtimes/mac/sessions", revision), 200)
	_, selected, err := f.source.peer("remote")
	if err != nil || selected != coordKey {
		t.Fatal("coordination credential was reverted", err)
	}
	requireStatus(t, request(f.handler, "GET", "/api/servers/remote/sessions", "", admin), 200)
	d, _ = f.source.serverDirectory()
	if d.Servers[0].SessionCredential != f.peerKey || d.Servers[0].SessionPrincipal != targetPrincipal(t, f) {
		t.Fatal("native authority changed")
	}
	for _, route := range []string{"/api/servers", "/api/server-directory", "/session-access/v1/peers"} {
		key := admin
		if route == "/session-access/v1/peers" {
			key = f.key
		}
		response := request(f.handler, "GET", route, "", key)
		requireStatus(t, response, 200)
		if strings.Contains(response.Body.String(), coordKey) || strings.Contains(response.Body.String(), f.peerKey) {
			t.Fatal("peer credentials leaked")
		}
	}
	// A coordination-only replacement for the native grant is refused without
	// changing either selected credential or replaying any native write.
	body["session_credential"] = coordKey
	requireStatus(t, request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin), 403)
	unchanged, _ := f.source.serverDirectory()
	if unchanged.Servers[0] != d.Servers[0] {
		t.Fatal("failed native preflight changed enrollment")
	}
	readless := target.Grants[0]
	readless.ID = "native-without-read"
	readless.Credential = strings.Repeat("native-without-read-", 3)
	readless.Scopes = fixtureSessionSet(t, "fleet.read")
	target.Grants = append(target.Grants, readless)
	federationConfig(t, f.target.s, target)
	body["session_credential"] = readless.Credential
	response := request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin)
	if response.Code < 400 {
		t.Fatal("native credential without session reads was accepted")
	}
	unchanged, _ = f.source.serverDirectory()
	if unchanged.Servers[0] != d.Servers[0] {
		t.Fatal("readless preflight changed enrollment")
	}
	nativeKey := strings.Repeat("rotated-native-fixture-", 3)
	target.Grants[0].Credential = nativeKey
	federationConfig(t, f.target.s, target)
	body["session_credential"] = nativeKey
	requireStatus(t, request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin), 204)
	delete(body, "session_credential")
	_, selected, err = f.source.peer("remote")
	if err != nil || selected != coordKey {
		t.Fatal("native rotation replaced coordination grant", err)
	}
	// Cosmetic edits preserve both grants and never upgrade a coordination-only
	// peer to native enrollment.
	body["credential"] = ""
	body["name"] = "Renamed"
	requireStatus(t, request(f.handler, "PUT", "/api/servers/remote", directoryJSON(body), admin), 204)
	revision = peerSelection(t, f.handler, f.key, "remote")
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision), 200)
	requireStatus(t, commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/legacy", peerSelection(t, f.handler, f.key, "legacy")), 503)
}
func targetPrincipal(t *testing.T, f *commonPeerFixture) protocol.Principal {
	t.Helper()
	d, err := f.target.s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.target.s.commonTerminalRuntime("owner", d.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	return r.Owner
}

func TestPeerDescriptionErrorsDistinguishAuthorizationAndTransport(t *testing.T) {
	for _, code := range []int{401, 403, 404, 501, 503, 500} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			f := newCommonPeerFixture(t)
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				_, _ = w.Write([]byte("private upstream information"))
			}))
			defer receiver.Close()
			d, _ := f.source.serverDirectory()
			d.Servers[0].URL = receiver.URL
			federationConfig(t, f.source, d)
			response := commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", peerSelection(t, f.handler, f.key, "remote"))
			want := 502
			if code == 401 || code == 403 {
				want = 403
			}
			if code == 404 || code == 501 {
				want = 501
			}
			if code == 503 {
				want = 503
			}
			requireStatus(t, response, want)
			if strings.Contains(response.Body.String(), "private upstream information") {
				t.Fatal("upstream body leaked")
			}
			if want == 403 && !strings.Contains(response.Body.String(), "peer_authorization_refused") {
				t.Fatal("missing actionable authorization reason")
			}
		})
	}
}
