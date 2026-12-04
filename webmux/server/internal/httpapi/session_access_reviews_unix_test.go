//go:build unix

package httpapi

import (
	"context"
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func nativeReviewFixture(t *testing.T) *nativeCodexHTTPFixture {
	t.Helper()
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	f.emitReview.Store(true)
	op := nativeCodexMessage(t, f, "review-seed", "One instruction requiring a native decision")
	nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	return f
}
func reviewHTTPPage(t *testing.T, r *httptest.ResponseRecorder) commonReviewPage {
	t.Helper()
	requireStatus(t, r, 200)
	validateBody(t, "GET /session-access/v1/runtimes/{runtime}/sessions/{id}/reviews", 200, r.Body.Bytes())
	var page commonReviewPage
	if json.Unmarshal(r.Body.Bytes(), &page) != nil || len(page.Reviews) != 1 || page.Reviews[0].Binding == "" {
		t.Fatal("missing bound native question", r.Body.String())
	}
	return page
}
func reviewBody(q codexNativeReview, decision string) string {
	raw, _ := json.Marshal(map[string]any{"binding": q.Binding, "result": map[string]any{"decision": decision}})
	return string(raw)
}

const nativeReviewsPath = "/session-access/v1/runtimes/codex/sessions/public-one/reviews"

func TestCommonCodexReviewsRequireSeparateReplyGrantAndNeverReplay(t *testing.T) {
	f := nativeReviewFixture(t)
	page := reviewHTTPPage(t, request(f.handler, "GET", nativeReviewsPath, "", f.key))
	q := page.Reviews[0]
	path := nativeReviewsPath + "/" + q.ID + "/response"
	requireStatus(t, request(f.handler, "POST", path, reviewBody(q, "accept"), f.key), 403)
	if f.reviewResponses.Load() != 0 {
		t.Fatal("message authority answered a native review")
	}
	d, _ := f.s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "session.respond")
	federationConfig(t, f.s, d)
	// A changed receiving grant cannot adopt a previously presented binding.
	requireStatus(t, request(f.handler, "POST", path, reviewBody(q, "accept"), f.key), 409)
	q = reviewHTTPPage(t, request(f.handler, "GET", nativeReviewsPath, "", f.key)).Reviews[0]
	response := request(f.handler, "POST", path, reviewBody(q, "accept"), f.key)
	requireStatus(t, response, 202)
	validateBody(t, "POST /session-access/v1/runtimes/{runtime}/sessions/{id}/reviews/{review}/response", 202, response.Body.Bytes())
	for end := time.Now().Add(time.Second); f.reviewResponses.Load() == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if f.reviewResponses.Load() != 1 {
		t.Fatal("exact native response not observed")
	}
	// A repeated observation can be closed or report the original socket write;
	// neither the same nor changed result may write to the native socket again.
	for _, decision := range []string{"accept", "decline"} {
		r := request(f.handler, "POST", path, reviewBody(q, decision), f.key)
		if decision == "decline" && r.Code != 409 {
			t.Fatal("changed result attributed the original submission to the alternative", r.Body.String())
		}
		if r.Code != 202 && r.Code != 409 {
			t.Fatalf("unexpected repeat outcome %d", r.Code)
		}
	}
	if f.reviewResponses.Load() != 1 {
		t.Fatal("native decision replayed")
	}
}
func TestCommonCodexReviewsHidePrivateChangesAndRejectOldConnectionBinding(t *testing.T) {
	f := nativeReviewFixture(t)
	d, _ := f.s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "session.respond")
	federationConfig(t, f.s, d)
	q := reviewHTTPPage(t, request(f.handler, "GET", nativeReviewsPath, "", f.key)).Reviews[0]
	f.writeProducer(t, []string{"native-legacy", "public-one"})
	requireStatus(t, request(f.handler, "GET", nativeReviewsPath, "", f.key), 503)
	r := request(f.handler, "POST", nativeReviewsPath+"/"+q.ID+"/response", reviewBody(q, "accept"), f.key)
	if r.Code < 400 || strings.Contains(r.Body.String(), "review-item") || f.reviewResponses.Load() != 0 {
		t.Fatal("private native question remained replyable")
	}
	f.writeProducer(t, []string{"native-legacy"})
	f.s.commonCodex.mu.Lock()
	f.s.commonCodex.catalog.Close()
	f.s.commonCodex.mu.Unlock()
	requireStatus(t, request(f.handler, "POST", nativeReviewsPath+"/"+q.ID+"/response", reviewBody(q, "accept"), f.key), 409)
	if f.reviewResponses.Load() != 0 {
		t.Fatal("old registration adopted replacement connection")
	}
}
func TestCommonCodexReviewsRoundTripThroughOnePinnedPeer(t *testing.T) {
	target := nativeReviewFixture(t)
	td, _ := target.s.serverDirectory()
	td.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "session.respond")
	federationConfig(t, target.s, td)
	remote := httptest.NewServer(target.handler)
	t.Cleanup(remote.Close)
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	runtime, err := target.s.commonTerminalRuntime("owner", td.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	d, _ := source.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.respond")
	d.Grants[0].Runtimes = fixtureSessionSet(t, "codex", "webmux")
	d.Servers = []serverPeer{{ID: "remote", Name: "Review peer", URL: remote.URL, AllowHTTP: true, Credential: target.key, SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "codex", "webmux")}}
	federationConfig(t, source, d)
	selection := peerSelection(t, h, key, "remote")
	path := "/session-access/v1/peers/remote/runtimes/codex/sessions/public-one/reviews"
	page := reviewHTTPPage(t, commonPeerReadRequest(h, key, path, selection))
	q := page.Reviews[0]
	r := httptest.NewRequest(http.MethodPost, path+"/"+q.ID+"/response", strings.NewReader(reviewBody(q, "decline")))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("X-Peer-Selection", selection)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	requireStatus(t, w, 202)
	for end := time.Now().Add(time.Second); target.reviewResponses.Load() == 0 && time.Now().Before(end); {
		time.Sleep(time.Millisecond)
	}
	if target.reviewResponses.Load() != 1 {
		t.Fatal("peer response did not reach its original native request")
	}
}

type publicationCutReviewCatalog struct {
	codexCatalog
	reviews codexReviewCatalog
	cut     func()
}

func (c *publicationCutReviewCatalog) PendingReviews(ctx context.Context, owner, thread string, assert func() error) ([]codexNativeReview, error) {
	return c.reviews.PendingReviews(ctx, owner, thread, assert)
}
func (c *publicationCutReviewCatalog) RespondReview(ctx context.Context, owner, thread, id string, result json.RawMessage, assert func() error) (codexNativeReview, error) {
	q, err := c.reviews.RespondReview(ctx, owner, thread, id, result, assert)
	if err == nil {
		c.cut()
	}
	return q, err
}
func TestCommonCodexReviewPublicationWithholdsQuestionAfterAuthorityCut(t *testing.T) {
	for _, cut := range []string{"grant", "private"} {
		t.Run(cut, func(t *testing.T) {
			f := nativeReviewFixture(t)
			d, _ := f.s.serverDirectory()
			d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "session.respond")
			federationConfig(t, f.s, d)
			q := reviewHTTPPage(t, request(f.handler, "GET", nativeReviewsPath, "", f.key)).Reviews[0]
			f.s.commonCodex.mu.Lock()
			original := f.s.commonCodex.catalog
			wrapper := &publicationCutReviewCatalog{codexCatalog: original, reviews: original.(codexReviewCatalog), cut: func() {
				if cut == "private" {
					f.writeProducer(t, []string{"public-one", "native-legacy"})
				} else {
					d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
					federationConfig(t, f.s, d)
				}
			}}
			f.s.commonCodex.catalog = wrapper
			f.s.commonCodex.mu.Unlock()
			response := request(f.handler, "POST", nativeReviewsPath+"/"+q.ID+"/response", reviewBody(q, "decline"), f.key)
			requireStatus(t, response, 202)
			if strings.Contains(response.Body.String(), "review-item") || strings.Contains(response.Body.String(), "public-one") || strings.Contains(response.Body.String(), q.Binding) {
				t.Fatal("late question/identity content leaked after authority cut", response.Body.String())
			}
			for end := time.Now().Add(time.Second); f.reviewResponses.Load() == 0 && time.Now().Before(end); {
				time.Sleep(time.Millisecond)
			}
			if f.reviewResponses.Load() != 1 {
				t.Fatal("publication cut erased/duplicated exact native socket attempt")
			}
		})
	}
}

func TestCommonCodexPeerReviewReadPreservesReceiverRetryAfter(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "123")
		writeError(w, 429, "rate_limited")
	}))
	defer remote.Close()
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	d, _ := source.serverDirectory()
	d.Grants[0].Runtimes = fixtureSessionSet(t, "codex", "webmux")
	d.Servers = []serverPeer{{ID: "remote", Name: "Rate limited peer", URL: remote.URL, AllowHTTP: true, Credential: strings.Repeat("fixture-token-", 3), SessionOwner: "owner", SessionPrincipal: protocol.Principal{AuthorityID: "webmux:peer-fixture", SubjectID: "account:fixture"}, SessionRuntimes: fixtureSessionSet(t, "codex", "webmux")}}
	federationConfig(t, source, d)
	response := commonPeerReadRequest(h, key, "/session-access/v1/peers/remote/runtimes/codex/sessions/fixture/reviews", peerSelection(t, h, key, "remote"))
	requireStatus(t, response, 429)
	if response.Header().Get("Retry-After") != "123" {
		t.Fatal("receiver delay was discarded")
	}
}

func TestNativeReviewsAreAdvertisedOnlyByTypedReceiversAndSeparateScopes(t *testing.T) {
	g := serverGrant{Scopes: fixtureSessionSet(t, "session.read", "session.respond")}
	caps := []string{"session.list", "session.reviews", "session.respond"}
	if containsCapability(commonCapabilities(caps, g), "session.reviews") || containsCapability(commonCapabilities(caps, g), "session.respond") {
		t.Fatal("generic provider advertised an unimplemented native review route")
	}
	peer := commonPeerCapabilities(caps, g)
	if !containsCapability(peer, "session.reviews") || !containsCapability(peer, "session.respond") {
		t.Fatal("typed peer lost owner review forwarding")
	}
	g.Scopes = fixtureSessionSet(t, "session.message")
	if got := commonPeerCapabilities(caps, g); containsCapability(got, "session.reviews") || containsCapability(got, "session.respond") {
		t.Fatal("message grant acquired native reply authority")
	}
}
