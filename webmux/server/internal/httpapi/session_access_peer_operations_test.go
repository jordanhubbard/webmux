package httpapi

import (
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func peerOperationRequest(h http.Handler, key, method, path, revision, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("X-Peer-Selection", revision)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const peerMessagePath = "/session-access/v1/peers/remote/runtimes/mac/sessions/agent-fixture/messages"
const peerReceiptPath = "/session-access/v1/peers/remote/runtimes/mac/operations/request-1"

func peerMessageBody(t *testing.T, f *commonPeerFixture, message string) string {
	t.Helper()
	raw, err := json.Marshal(protocol.MessageOperation{RequestID: "request-1", Selection: f.target.selection, Message: message})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func requirePeerReceipt(t *testing.T, w *httptest.ResponseRecorder, disposition string) {
	t.Helper()
	var body struct {
		Receipt struct {
			RequestID   string `json:"request_id"`
			Disposition string `json:"disposition"`
		} `json:"receipt"`
	}
	if json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Receipt.RequestID != "request-1" || body.Receipt.Disposition != disposition {
		t.Fatal("original receipt identity/disposition lost", w.Code, w.Body.String())
	}
}
func TestCommonPeerMessageAndReceiptPreserveIdentityAndNativeDeduplication(t *testing.T) {
	f := newCommonPeerFixture(t)
	revision := peerSelection(t, f.handler, f.key, "remote")
	body := peerMessageBody(t, f, "exact owned message")
	response := peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, revision, body)
	requireStatus(t, response, 202)
	requirePeerReceipt(t, response, "admitted")
	if strings.Contains(response.Body.String(), f.peerKey) || strings.Contains(response.Body.String(), f.target.nativeKey) || strings.Contains(response.Body.String(), "fixture-never-export") {
		t.Fatal("receipt exposed private data")
	}
	requireStatus(t, peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, revision, body), 202)
	requireStatus(t, peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, revision, peerMessageBody(t, f, "conflicting message")), 409)
	before := f.target.posts.Load()
	receipt := peerOperationRequest(f.handler, f.key, "GET", peerReceiptPath, revision, "")
	requireStatus(t, receipt, 200)
	requirePeerReceipt(t, receipt, "admitted")
	if f.target.effectCount() != 1 || f.target.posts.Load() != before {
		t.Fatal("receipt lookup republished or request deduplication failed")
	}
	d, _ := f.source.serverDirectory()
	other := d.Grants[0]
	other.ID = "another-client"
	other.Credential = strings.Repeat("another-client-fixture-", 3)
	d.Grants = append(d.Grants, other)
	federationConfig(t, f.source, d)
	otherRevision := peerSelection(t, f.handler, other.Credential, "remote")
	requireStatus(t, peerOperationRequest(f.handler, other.Credential, "GET", peerReceiptPath, otherRevision, ""), 404)
	requireStatus(t, peerOperationRequest(f.handler, other.Credential, "POST", peerMessagePath, otherRevision, body), 202)
	if f.target.effectCount() != 2 {
		t.Fatal("distinct source actors collided behind receiving credential")
	}
	// Credential replacement preserves receipt identity; it does not grant another actor's receipt.
	d.Grants[0].Credential = strings.Repeat("renewed-caller-fixture-", 3)
	federationConfig(t, f.source, d)
	renewed := d.Grants[0].Credential
	revision = peerSelection(t, f.handler, renewed, "remote")
	requireStatus(t, peerOperationRequest(f.handler, renewed, "GET", peerReceiptPath, revision, ""), 200)
	if f.target.posts.Load() != before+1 {
		t.Fatal("renewal readback published")
	}
}
func TestCommonPeerMessageLossIsUncertainAndReadbackNeverRetries(t *testing.T) {
	f := newCommonPeerFixture(t)
	revision := peerSelection(t, f.handler, f.key, "remote")
	f.target.mu.Lock()
	f.target.failAfterEffect = true
	f.target.mu.Unlock()
	response := peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, revision, peerMessageBody(t, f, "owned message"))
	requireStatus(t, response, 202)
	requirePeerReceipt(t, response, "uncertain")
	if f.target.posts.Load() != 1 || f.target.effectCount() != 1 {
		t.Fatal("lost reply caused replay")
	}
	receipt := peerOperationRequest(f.handler, f.key, "GET", peerReceiptPath, revision, "")
	requireStatus(t, receipt, 200)
	requirePeerReceipt(t, receipt, "admitted")
	if f.target.posts.Load() != 1 {
		t.Fatal("receipt read replayed mutation")
	}
}
func TestCommonPeerMessageAuthorityLossAfterEffectIsUncertain(t *testing.T) {
	f := newCommonPeerFixture(t)
	revision := peerSelection(t, f.handler, f.key, "remote")
	f.target.mu.Lock()
	f.target.afterEffect = func() {
		d, _ := f.source.serverDirectory()
		d.Grants[0].Credential = strings.Repeat("revoked-caller-fixture-", 3)
		federationConfig(t, f.source, d)
	}
	f.target.mu.Unlock()
	response := peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, revision, peerMessageBody(t, f, "owned message"))
	requireStatus(t, response, 202)
	requirePeerReceipt(t, response, "uncertain")
	if f.target.posts.Load() != 1 || f.target.effectCount() != 1 {
		t.Fatal("unexpected native admission count")
	}
}
func TestCommonPeerMessageScopeAndExactTargetAreRequiredBeforeDispatch(t *testing.T) {
	f := newCommonPeerFixture(t)
	revision := peerSelection(t, f.handler, f.key, "remote")
	var op protocol.MessageOperation
	_ = json.Unmarshal([]byte(peerMessageBody(t, f, "owned message")), &op)
	op.Selection.HostID = "wrong-host"
	raw, _ := json.Marshal(op)
	requireStatus(t, peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, revision, string(raw)), 409)
	requireStatus(t, peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, "", peerMessageBody(t, f, "owned message")), 409)
	d, _ := f.source.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
	federationConfig(t, f.source, d)
	revision = peerSelection(t, f.handler, f.key, "remote")
	requireStatus(t, peerOperationRequest(f.handler, f.key, "POST", peerMessagePath, revision, peerMessageBody(t, f, "owned message")), 403)
	root := commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote", revision)
	requireStatus(t, root, 200)
	if strings.Contains(root.Body.String(), "session.message") {
		t.Fatal("read-only actor acquired control capability")
	}
	if f.target.posts.Load() != 0 {
		t.Fatal("invalid target or scope dispatched")
	}
}
func TestCommonPeerOperationNamespaceIncludesControllerIdentityButNotAliasOrCredential(t *testing.T) {
	a := newCommonPeerFixture(t)
	b := newCommonPeerFixture(t)
	da, _ := a.source.serverDirectory()
	db, _ := b.source.serverDirectory()
	runtime := commonRuntime{AuthorityID: "mac:fixture", HostID: "puck-fixture", RuntimeID: "mac"}
	selected := commonPeerSelection{peer: da.Servers[0], grant: da.Grants[0], token: a.peerKey}
	first, err := a.source.commonPeerOperationID(selected, runtime, "request-1")
	if err != nil {
		t.Fatal(err)
	}
	selected.peer.ID = "another-alias"
	selected.peer.Credential = "renewed-credential"
	selected.token = "renewed"
	alias, err := a.source.commonPeerOperationID(selected, runtime, "request-1")
	if err != nil || alias != first {
		t.Fatal("alias or credential changed original request identity", err)
	}
	selected.peer = db.Servers[0]
	selected.grant = db.Grants[0]
	other, err := b.source.commonPeerOperationID(selected, runtime, "request-1")
	if err != nil || other == first {
		t.Fatal("different controllers collided behind receiving principal", err)
	}
}
