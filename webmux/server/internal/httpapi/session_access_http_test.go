package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

type httpRuntimeFixture struct {
	originalOperations map[string]protocol.MessageOperation
	coverage           *catalogCoverage
	coverageOptInSeen  bool
	afterEffect        func()
	s                  *Server
	handler            http.Handler
	key                string
	nativeKey          string
	profile            sessionRuntimeProfile
	selection          protocol.Selection
	native             *httptest.Server
	mu                 sync.Mutex
	receipts           map[string]map[string]any
	inputs             []protocol.MessageOperation
	effects            int
	failAfterEffect    bool
	wrongPrincipal     bool
	wrongRow           bool
	posts              atomic.Int32
}

func newHTTPRuntimeFixture(t *testing.T) *httpRuntimeFixture {
	t.Helper()
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	f := &httpRuntimeFixture{s: s, handler: h, receipts: map[string]map[string]any{}, originalOperations: map[string]protocol.MessageOperation{}, nativeKey: strings.Repeat("native-purpose-fixture-", 3)}
	f.key = commonTerminalGrant(t, s)
	d, _ := s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message")
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "mac")
	federationConfig(t, s, d)
	principal := protocol.Principal{AuthorityID: "mac:fixture", SubjectID: "jkh"}
	f.profile = sessionRuntimeProfile{RuntimeID: "mac", WebMuxOwner: "owner", AllowHTTP: true, Credential: f.nativeKey,
		AuthorityID: "mac:fixture", HostID: "puck-fixture", NativeOwner: principal, NativePrincipal: principal}
	f.selection = protocol.Selection{Contract: protocol.Contract, AuthorityID: "mac:fixture", AuthorityEpoch: "native-client-epoch",
		HostID: "puck-fixture", RuntimeID: "mac", RuntimeIncarnation: "native-connection-a", Owner: principal,
		SessionID: "agent-fixture", SessionIncarnation: "agent-generation", Revision: "native-revision", ExpiresAtMS: time.Now().Add(time.Minute).UnixMilli()}
	f.native = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+f.nativeKey || r.Header.Get("Cookie") != "" || r.Header.Get("X-WebMux-Session-Client") != "" {
			t.Error("incoming credential or caller metadata replaced enrolled native authority")
			writeError(w, 401, "fixture_authority")
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/session-access/v1":
			acting := principal
			if f.wrongPrincipal {
				acting.SubjectID = "foreign"
			}
			writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "credential": f.nativeKey,
				"authenticated_principal": acting, "runtimes": []commonRuntime{{
					AuthorityID: principal.AuthorityID, HostID: f.profile.HostID, RuntimeID: "mac", RuntimeIncarnation: f.selection.RuntimeIncarnation,
					Owner: principal, Kind: "mac.agentbus", DisplayName: "Puck MAC", Capabilities: []string{"session.list", "session.status", "session.message", "arbitrary.rpc"}}}})
		case r.Method == "GET" && (r.URL.Path == "/session-access/v1/runtimes/mac/sessions" || r.URL.Path == "/session-access/v1/runtimes/mac/sessions/agent-fixture"):
			selected := f.selection
			if f.wrongRow {
				selected.HostID = "foreign-host"
			}
			row := map[string]any{"id": "agent-fixture", "kind": "agent-channel", "display_name": "Owned agent", "selection": selected,
				"native_machine_id": "machine-madmax", "last_heartbeat_at": "2026-11-29T20:00:00Z",
				"capabilities":  []string{"session.list", "session.status", "session.message", "arbitrary.rpc"},
				"native_status": "idle", "reachability": "reachable", "credential": f.nativeKey}
			if strings.HasSuffix(r.URL.Path, "/agent-fixture") {
				writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "session": row, "observed_at_ms": time.Now().UnixMilli()})
			} else {
				page := map[string]any{"contract": protocol.Contract, "sessions": []any{row}, "next_cursor": nil, "observed_at_ms": time.Now().UnixMilli()}
				if f.coverage != nil {
					page["coverage"] = f.coverage
				}
				f.coverageOptInSeen = acceptsCatalogCoverage(r)
				writeJSON(w, 200, page)
			}
		case r.Method == "POST" && r.URL.Path == "/session-access/v1/runtimes/mac/sessions/agent-fixture/messages":
			f.posts.Add(1)
			var op protocol.MessageOperation
			if json.NewDecoder(r.Body).Decode(&op) != nil {
				writeError(w, 400, "fixture_invalid")
				return
			}
			f.inputs = append(f.inputs, op)
			if receipt := f.receipts[op.RequestID]; receipt != nil {
				if f.originalOperations[op.RequestID] != op {
					writeError(w, 409, "fixture_operation_conflict")
					return
				}
				receipt["replayed"] = true
				writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": receipt})
				return
			}
			f.effects++
			receipt := map[string]any{"request_id": op.RequestID, "id": "busop-fixture", "disposition": "admitted", "replayed": false,
				"context": map[string]any{"selection": op.Selection, "message": "fixture-never-export", "credential": f.nativeKey}, "message": "fixture-never-export"}
			f.receipts[op.RequestID] = receipt
			f.originalOperations[op.RequestID] = op
			if f.afterEffect != nil {
				f.afterEffect()
			}
			if f.failAfterEffect {
				connection, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = connection.Close()
				}
				return
			}
			writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": receipt})
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/session-access/v1/runtimes/mac/operations/"):
			requestID := strings.TrimPrefix(r.URL.Path, "/session-access/v1/runtimes/mac/operations/")
			receipt := f.receipts[requestID]
			if receipt == nil {
				writeError(w, 404, "fixture_missing")
				return
			}
			writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "receipt": receipt})
		default:
			writeError(w, 404, "fixture_missing")
		}
	}))
	t.Cleanup(f.native.Close)
	f.profile.URL = f.native.URL
	if err := s.store.WriteConfig("session-access.yaml", sessionRuntimeProfiles{Version: 1, Providers: []sessionRuntimeProfile{f.profile}}); err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *httpRuntimeFixture) message(t *testing.T, requestID, key string) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(protocol.MessageOperation{RequestID: requestID, Selection: f.selection, Message: "owned exact message"})
	return request(f.handler, "POST", "/session-access/v1/runtimes/mac/sessions/agent-fixture/messages", string(raw), key)
}

func (f *httpRuntimeFixture) effectCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.effects }
func (f *httpRuntimeFixture) inputSnapshot() []protocol.MessageOperation {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.MessageOperation(nil), f.inputs...)
}
func TestCommonHTTPRuntimeRequiresExplicitOriginsPrincipalAndOwnerEnrollment(t *testing.T) {
	for _, item := range []struct {
		origin       string
		allow, valid bool
	}{
		{"http://127.0.0.1:8000", true, true}, {"http://[::1]:8000", true, true}, {"https://mac.example.test", false, true},
		{"http://127.0.0.1:8000", false, false}, {"http://10.0.0.1:8000", true, false}, {"http://localhost:8000", true, false},
		{"https://actor@host", false, false}, {"https://host/api", false, false}, {"https://host?credential=x", false, false},
	} {
		if validRuntimeOrigin(item.origin, item.allow) != item.valid {
			t.Fatal("origin policy", item.origin)
		}
	}
	f := newHTTPRuntimeFixture(t)
	profile, token, err := f.s.runtimeProfile("owner", "mac")
	if err != nil || profile != f.profile || token != f.nativeKey {
		t.Fatal("native principal YAML binding lost", err)
	}
	f.mu.Lock()
	f.wrongPrincipal = true
	f.mu.Unlock()
	response := f.message(t, "request-1", f.key)
	requireStatus(t, response, 502)
	if f.posts.Load() != 0 {
		t.Fatal("wrong native identity received a write")
	}
	root := request(f.handler, "GET", "/session-access/v1", "", f.key)
	requireStatus(t, root, 200)
	var body struct {
		Runtimes []commonRuntime     `json:"runtimes"`
		Errors   []map[string]string `json:"runtime_errors"`
	}
	_ = json.Unmarshal(root.Body.Bytes(), &body)
	if len(body.Runtimes) != 1 || body.Runtimes[0].RuntimeID != "webmux" || len(body.Errors) != 1 {
		t.Fatal("failed provider erased successful runtime")
	}
}
func TestCommonHTTPReadProjectsNativeIdentityAndCapabilitiesWithoutCredentialsOrReachabilityClaims(t *testing.T) {
	f := newHTTPRuntimeFixture(t)
	root := request(f.handler, "GET", "/session-access/v1", "", f.key)
	requireStatus(t, root, 200)
	rows, _ := commonTerminalPage(t, f.handler, f.key, "")
	if len(rows) != 0 {
		t.Fatal("fixture expected no WebMux terminals")
	}
	response := request(f.handler, "GET", "/session-access/v1/runtimes/mac/sessions", "", f.key)
	requireStatus(t, response, 200)
	if strings.Contains(response.Body.String(), f.nativeKey) || strings.Contains(response.Body.String(), "arbitrary.rpc") || strings.Contains(root.Body.String(), f.nativeKey) {
		t.Fatal("unprojected native data escaped")
	}
	var page struct {
		Sessions []commonSession `json:"sessions"`
	}
	_ = json.Unmarshal(response.Body.Bytes(), &page)
	if len(page.Sessions) != 1 || page.Sessions[0].Selection != f.selection ||
		page.Sessions[0].NativeMachineID != "machine-madmax" || page.Sessions[0].Reachability != "unknown" {
		t.Fatal("native identity or reachability projection lost")
	}
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/mac/sessions/agent-fixture", "", f.key), 200)
	f.mu.Lock()
	f.wrongRow = true
	f.mu.Unlock()
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/mac/sessions", "", f.key), 502)
}
func TestCommonHTTPMessageNamespacesRequestsAndReadsOriginalReceiptWithoutPublishing(t *testing.T) {
	f := newHTTPRuntimeFixture(t)
	response := f.message(t, "request-1", f.key)
	requireStatus(t, response, 202)
	if strings.Contains(response.Body.String(), f.nativeKey) || strings.Contains(response.Body.String(), "fixture-never-export") {
		t.Fatal("receipt exported non-contract content")
	}
	var body struct {
		Receipt struct {
			RequestID   string `json:"request_id"`
			Disposition string `json:"disposition"`
		} `json:"receipt"`
	}
	_ = json.Unmarshal(response.Body.Bytes(), &body)
	if body.Receipt.RequestID != "request-1" || body.Receipt.Disposition != "admitted" {
		t.Fatal("original caller receipt changed")
	}
	d, _ := f.s.serverDirectory()
	expected, err := f.s.nativeOperationID(f.profile, d.Grants[0], "request-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.inputSnapshot()) != 1 || f.inputSnapshot()[0].RequestID != expected || expected == "request-1" || f.inputSnapshot()[0].Selection != f.selection {
		t.Fatal("native request not bound to caller and exact selection")
	}
	requireStatus(t, f.message(t, "request-1", f.key), 202)
	before := f.posts.Load()
	observed := request(f.handler, "GET", "/session-access/v1/runtimes/mac/operations/request-1", "", f.key)
	requireStatus(t, observed, 200)
	if f.effectCount() != 1 || f.posts.Load() != before {
		t.Fatal("receipt lookup republished")
	}
	// A second client grant cannot borrow the first client's original receipt.
	second := d.Grants[0]
	second.ID = "second-client"
	second.Credential = strings.Repeat("second-client-fixture-", 3)
	d.Grants = append(d.Grants, second)
	federationConfig(t, f.s, d)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/mac/operations/request-1", "", second.Credential), 404)
}
func TestCommonHTTPLostWriteResponseStaysUncertainAndIsNotRetried(t *testing.T) {
	f := newHTTPRuntimeFixture(t)
	f.mu.Lock()
	f.failAfterEffect = true
	f.mu.Unlock()
	response := f.message(t, "request-uncertain", f.key)
	requireStatus(t, response, 202)
	if !strings.Contains(response.Body.String(), `"disposition":"uncertain"`) || f.posts.Load() != 1 || f.effectCount() != 1 {
		t.Fatal("uncertain write was replayed or called failed")
	}
	receipt := request(f.handler, "GET", "/session-access/v1/runtimes/mac/operations/request-uncertain", "", f.key)
	requireStatus(t, receipt, 200)
	if !strings.Contains(receipt.Body.String(), `"disposition":"admitted"`) || f.posts.Load() != 1 {
		t.Fatal("readback did not observe original admission")
	}
}
func TestCommonHTTPMessageCannotBroadenIncomingScopeOrActor(t *testing.T) {
	f := newHTTPRuntimeFixture(t)
	raw, _ := json.Marshal(protocol.MessageOperation{RequestID: "request-1", Selection: f.selection, Message: "message"})
	bad := strings.TrimSuffix(string(raw), "}") + `,"actor":"forged"}`
	requireStatus(t, request(f.handler, "POST", "/session-access/v1/runtimes/mac/sessions/agent-fixture/messages", bad, f.key), 400)
	d, _ := f.s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
	federationConfig(t, f.s, d)
	requireStatus(t, f.message(t, "request-1", f.key), 403)
	if f.posts.Load() != 0 {
		t.Fatal("ungranted write reached runtime")
	}
	response := request(f.handler, "GET", "/session-access/v1/runtimes/mac/sessions", "", f.key)
	requireStatus(t, response, 200)
	if strings.Contains(response.Body.String(), "session.message") {
		t.Fatal("ungranted capability advertised")
	}
}

func TestCommonHTTPConflictingRequestCannotBecomeASuccessfulReplay(t *testing.T) {
	f := newHTTPRuntimeFixture(t)
	requireStatus(t, f.message(t, "request-conflict", f.key), 202)
	raw, _ := json.Marshal(protocol.MessageOperation{RequestID: "request-conflict", Selection: f.selection, Message: "different exact message"})
	requireStatus(t, request(f.handler, "POST", "/session-access/v1/runtimes/mac/sessions/agent-fixture/messages", string(raw), f.key), 409)
	if f.effectCount() != 1 {
		t.Fatal("conflicting request changed native admission")
	}
}
func TestCommonHTTPRevocationAfterNativeAdmissionReturnsUncertainAndReadbackDoesNotReplay(t *testing.T) {
	f := newHTTPRuntimeFixture(t)
	f.afterEffect = func() {
		d, err := f.s.serverDirectory()
		if err != nil {
			t.Error(err)
			return
		}
		d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
		federationConfig(t, f.s, d)
	}
	response := f.message(t, "request-revoked", f.key)
	requireStatus(t, response, 202)
	if !strings.Contains(response.Body.String(), `"disposition":"uncertain"`) {
		t.Fatal("post-dispatch authority loss fabricated success")
	}
	before := f.posts.Load()
	observed := request(f.handler, "GET", "/session-access/v1/runtimes/mac/operations/request-revoked", "", f.key)
	requireStatus(t, observed, 200)
	if f.posts.Load() != before || f.effectCount() != 1 {
		t.Fatal("authority recovery replayed a native write")
	}
}

func TestCommonHTTPOperationIdentityIncludesForwardingHostAndSurvivesCredentialRenewal(t *testing.T) {
	a, _ := fixture(t, "local")
	b, _ := fixture(t, "local")
	p := sessionRuntimeProfile{AuthorityID: "mac:shared", HostID: "shared-control-plane", RuntimeID: "mac", WebMuxOwner: "owner"}
	grant := serverGrant{ID: "same-client-id", Owner: "owner", Credential: strings.Repeat("first-fixture-", 4)}
	first, err := a.nativeOperationID(p, grant, "same-request-id")
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.nativeOperationID(p, grant, "same-request-id")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("forwarding hosts collided through a shared native credential")
	}
	grant.Credential = strings.Repeat("renewed-fixture-", 4)
	renewed, err := a.nativeOperationID(p, grant, "same-request-id")
	if err != nil || first != renewed {
		t.Fatal("credential renewal lost the original operation identity", err)
	}
	grant.Owner = "another-owner"
	foreign, err := a.nativeOperationID(p, grant, "same-request-id")
	if err != nil || foreign == first {
		t.Fatal("native operation lost the original actor boundary", err)
	}
}

func TestCommonHTTPProviderPreservesNegotiatedCoverage(t *testing.T) {
	f := newHTTPRuntimeFixture(t)
	f.mu.Lock()
	f.coverage = &catalogCoverage{State: "partial", Reason: "identity_unavailable"}
	f.mu.Unlock()
	path := "/session-access/v1/runtimes/mac/sessions"
	requireStatus(t, request(f.handler, "GET", path, "", f.key), 502)
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Authorization", "Bearer "+f.key)
	r.Header.Set(catalogCoverageHeader, "v1")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	requireStatus(t, w, 200)
	var body struct {
		Coverage catalogCoverage `json:"coverage"`
		Sessions []commonSession `json:"sessions"`
	}
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Coverage.State != "partial" || len(body.Sessions) != 1 {
		t.Fatal("HTTP provider lost negotiated partial coverage")
	}
	f.mu.Lock()
	seen := f.coverageOptInSeen
	f.mu.Unlock()
	if !seen {
		t.Fatal("fixed coverage opt-in did not reach native provider")
	}
}
