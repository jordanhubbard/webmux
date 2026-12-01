package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

type windowFixture struct {
	ID          string `json:"window_id"`
	Incarnation string `json:"window_incarnation"`
	Token       string `json:"token"`
}

func presentationUI(h http.Handler, method, path, body, jwt string, window windowFixture) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+jwt)
	r.Header.Set("Content-Type", "application/json")
	if window.Token != "" {
		r.Header.Set("X-WebMux-Window-Token", window.Token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func registerWindow(t *testing.T, h http.Handler, jwt, label string) windowFixture {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"label": label})
	response := presentationUI(h, "POST", "/api/presentation/windows", string(raw), jwt, windowFixture{})
	requireStatus(t, response, 201)
	var value windowFixture
	if json.Unmarshal(response.Body.Bytes(), &value) != nil || value.ID == "" || value.Incarnation == "" || value.Token == "" {
		t.Fatal("missing private document registration")
	}
	return value
}
func presentationHTTPFixture(t *testing.T, mode string) (*Server, http.Handler, string, string, windowFixture, windowFixture, protocol.ViewOpenOperation) {
	t.Helper()
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	jwt := token(t, s, "owner")
	first := registerWindow(t, h, jwt, "Chosen window")
	other := registerWindow(t, h, jwt, "Other window")
	launches := installOpeningBroker(t, s, true)
	native, err := s.sessions.Create("owner", session.CreateRequest{Hostname: "owned.invalid", Username: "fixture", Transport: "ssh"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-launches:
	default:
		t.Fatal("fixture did not create its original provider")
	}
	key := commonTerminalGrant(t, s)
	directory, _ := s.serverDirectory()
	g := &directory.Grants[0]
	g.Scopes = fixtureSessionSet(t, "view.list", "view.open", "operation.read")
	g.Runtimes = fixtureSessionSet(t, terminalRuntimeID)
	g.ExpiresAt = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	g.Presentation = presentationGrantPolicy{Mode: mode, Windows: fixtureSessionSet(t, first.ID), Sessions: fixtureSessionSet(t, native.ID), ExpiresAt: g.ExpiresAt, MaxViews: 8, PerMinute: 8}
	federationConfig(t, s, directory)
	response := request(h, "GET", "/session-access/v1/runtimes/webmux/windows", "", key)
	requireStatus(t, response, 200)
	var catalog struct {
		Windows []struct {
			Selection protocol.ResourceSelection `json:"selection"`
		} `json:"windows"`
		Sessions []commonSession `json:"sessions"`
	}
	if json.Unmarshal(response.Body.Bytes(), &catalog) != nil || len(catalog.Windows) != 1 || len(catalog.Sessions) != 1 {
		t.Fatal("allowlisted catalog wrong", response.Body.String())
	}
	if strings.Contains(response.Body.String(), first.Token) || strings.Contains(response.Body.String(), other.ID) {
		t.Fatal("private window proof or foreign window escaped")
	}
	op := protocol.ViewOpenOperation{Contract: protocol.PresentationContract, RequestID: "original-view", Operation: "view.open", Intent: "additional-tab", Target: catalog.Sessions[0].Selection, Window: catalog.Windows[0].Selection}
	t.Cleanup(func() {
		select {
		case <-launches:
			t.Error("opening a view launched another provider")
		default:
		}
	})
	return s, h, jwt, key, first, other, op
}
func presentationJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func postPresentation(t *testing.T, h http.Handler, key string, op protocol.ViewOpenOperation) *httptest.ResponseRecorder {
	t.Helper()
	return request(h, "POST", "/session-access/v1/runtimes/webmux/windows/"+op.Window.ResourceID+"/views", presentationJSON(t, op), key)
}
func pollPresentation(t *testing.T, h http.Handler, jwt string, window windowFixture) []map[string]any {
	t.Helper()
	response := presentationUI(h, "POST", "/api/presentation/windows/"+window.ID+"/poll", "", jwt, window)
	requireStatus(t, response, 200)
	var result struct {
		Requests []map[string]any `json:"requests"`
	}
	if json.Unmarshal(response.Body.Bytes(), &result) != nil {
		t.Fatal("invalid receiver queue")
	}
	return result.Requests
}
func viewAction(t *testing.T, h http.Handler, jwt string, window windowFixture, operation, action, view string) *httptest.ResponseRecorder {
	t.Helper()
	body := map[string]any{"operation_id": operation, "action": action}
	if action == "rendered" {
		body["view_id"] = view
		body["visible"] = true
	}
	return presentationUI(h, "POST", "/api/presentation/windows/"+window.ID+"/actions", presentationJSON(t, body), jwt, window)
}
func presentationFirst(t *testing.T, response *httptest.ResponseRecorder) bool {
	t.Helper()
	requireStatus(t, response, 200)
	var v struct {
		First bool `json:"first"`
	}
	if json.Unmarshal(response.Body.Bytes(), &v) != nil {
		t.Fatal("invalid claim")
	}
	return v.First
}
func readViewPhase(t *testing.T, h http.Handler, key, requestID string) string {
	t.Helper()
	response := request(h, "GET", "/session-access/v1/runtimes/webmux/operations/"+requestID+"?kind=view.open", "", key)
	requireStatus(t, response, 200)
	var v struct {
		Receipt struct {
			Phase string `json:"phase"`
		} `json:"receipt"`
	}
	if json.Unmarshal(response.Body.Bytes(), &v) != nil {
		t.Fatal("invalid original receipt")
	}
	return v.Receipt.Phase
}

func TestPresentationHTTPReviewRequiredAndExactWindowGetsOneConsumedIntent(t *testing.T) {
	_, h, jwt, key, chosen, other, op := presentationHTTPFixture(t, "reviewed")
	requireStatus(t, postPresentation(t, h, key, op), 202)
	if phase := readViewPhase(t, h, key, op.RequestID); phase != "review" {
		t.Fatal("admission claimed rendering", phase)
	}
	rows := pollPresentation(t, h, jwt, chosen)
	if len(rows) != 1 {
		t.Fatal("original missing")
	}
	operation := rows[0]["operation_id"].(string)
	view := rows[0]["view_id"].(string)
	if len(pollPresentation(t, h, jwt, other)) != 0 {
		t.Fatal("request routed to other window")
	}
	requireStatus(t, viewAction(t, h, jwt, other, operation, "approve", ""), 404)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "claim", ""), 409)
	requireStatus(t, viewAction(t, h, key, chosen, operation, "approve", ""), 401)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "approve", ""), 200)
	if !presentationFirst(t, viewAction(t, h, jwt, chosen, operation, "claim", "")) {
		t.Fatal("first document claim refused")
	}
	if presentationFirst(t, viewAction(t, h, jwt, chosen, operation, "claim", "")) {
		t.Fatal("duplicate issued another effect")
	}
	if phase := readViewPhase(t, h, key, op.RequestID); phase != "uncertain" {
		t.Fatal("delivery conflated with rendering", phase)
	}
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "rendered", view), 200)
	if phase := readViewPhase(t, h, key, op.RequestID); phase != "rendered" {
		t.Fatal("visible original acknowledgment missing", phase)
	}
	requireStatus(t, postPresentation(t, h, key, op), 200)
	changed := op
	changed.Window.Revision = "changed-window"
	requireStatus(t, postPresentation(t, h, key, changed), 409)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/sessions", "", key), 403)
	requireStatus(t, presentationUI(h, "POST", "/api/presentation/windows", `{"label":"untrusted"}`, key, windowFixture{}), 401)
}
func TestPresentationHTTPAutomationIsExplicitAndConcurrentOriginalsKeepOneView(t *testing.T) {
	_, h, jwt, key, chosen, _, op := presentationHTTPFixture(t, "automation")
	responses := make(chan *httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); responses <- postPresentation(t, h, key, op) }()
	}
	wg.Wait()
	close(responses)
	views := map[string]bool{}
	for response := range responses {
		if response.Code != 200 && response.Code != 202 {
			t.Fatal(response.Code, response.Body.String())
		}
		var v struct {
			Receipt struct {
				ViewID string `json:"view_id"`
			} `json:"receipt"`
		}
		_ = json.Unmarshal(response.Body.Bytes(), &v)
		views[v.Receipt.ViewID] = true
	}
	if len(views) != 1 || views[""] {
		t.Fatal("concurrent duplicate changed view identity")
	}
	rows := pollPresentation(t, h, jwt, chosen)
	if len(rows) != 1 || rows[0]["phase"] != "queued" {
		t.Fatal("explicit automation not queued once")
	}
	operation := rows[0]["operation_id"].(string)
	if !presentationFirst(t, viewAction(t, h, jwt, chosen, operation, "claim", "")) {
		t.Fatal("automation claim missing")
	}
	if presentationFirst(t, viewAction(t, h, jwt, chosen, operation, "claim", "")) {
		t.Fatal("automation duplicated")
	}
}
func TestPresentationHTTPRevocationAndClosedWindowCannotAuthorizeNewEffect(t *testing.T) {
	s, h, jwt, key, chosen, _, op := presentationHTTPFixture(t, "automation")
	requireStatus(t, postPresentation(t, h, key, op), 202)
	rows := pollPresentation(t, h, jwt, chosen)
	operation := rows[0]["operation_id"].(string)
	directory, _ := s.serverDirectory()
	directory.Grants = nil
	federationConfig(t, s, directory)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "claim", ""), 409)
	if len(pollPresentation(t, h, jwt, chosen)) != 0 {
		t.Fatal("revoked unconsumed request delivered")
	}
	requireStatus(t, presentationUI(h, "POST", "/api/presentation/windows/"+chosen.ID+"/close", "", jwt, chosen), 204)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "claim", ""), 403)
}
func TestPresentationHTTPOriginalDocumentProofCanSettleAfterRegistryAndGrantLoss(t *testing.T) {
	s, h, jwt, key, chosen, other, op := presentationHTTPFixture(t, "automation")
	requireStatus(t, postPresentation(t, h, key, op), 202)
	row := pollPresentation(t, h, jwt, chosen)[0]
	operation := row["operation_id"].(string)
	view := row["view_id"].(string)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "claim", ""), 200)
	directory, _ := s.serverDirectory()
	directory.Grants = nil
	federationConfig(t, s, directory)
	s.presentation.mu.Lock()
	s.presentation.windows = nil
	s.presentation.mu.Unlock()
	s.store = &storage.Store{Home: s.store.Home}
	// No new delivery/claim can run after the document registry is lost. Only
	// the original consumed intent's authenticated positive acknowledgment settles.
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "claim", ""), 403)
	changed := chosen
	changed.Token = other.Token
	requireStatus(t, viewAction(t, h, jwt, changed, operation, "rendered", view), 403)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "rendered", "wrong-view"), 403)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "rendered", view), 200)
	requireStatus(t, viewAction(t, h, jwt, chosen, operation, "rendered", view), 200)
}
func TestPresentationGrantCannotBeInferredOrAmbiguouslyConfigured(t *testing.T) {
	s, _, _, _, _, _, _ := presentationHTTPFixture(t, "automation")
	directory, _ := s.serverDirectory()
	valid := directory.Grants[0]
	for name, change := range map[string]func(*serverGrant){"missing policy": func(g *serverGrant) { g.Presentation = presentationGrantPolicy{} }, "missing receivers": func(g *serverGrant) { g.Presentation.Windows = "" }, "missing sessions": func(g *serverGrant) { g.Presentation.Sessions = "" }, "missing expiry": func(g *serverGrant) { g.Presentation.ExpiresAt = "" }, "missing budget": func(g *serverGrant) { g.Presentation.MaxViews = 0 }, "implicit mode": func(g *serverGrant) { g.Presentation.Mode = "" }} {
		t.Run(name, func(t *testing.T) {
			g := valid
			change(&g)
			if validSessionGrantScopes(g) {
				t.Fatal("unbounded presentation permission admitted")
			}
		})
	}
	for _, raw := range []string{`{"mode":"reviewed","mode":"automation"}`, `{"mode":"automation"}`, `{"command":"run"}`} {
		var p presentationGrantPolicy
		if json.Unmarshal([]byte(raw), &p) == nil {
			t.Fatal("ambiguous policy accepted", raw)
		}
	}
}

func TestPresentationReceiptCannotInventTerminalExpiryFromAnOldSnapshot(t *testing.T) {
	s, _, _, _, _, _, op := presentationHTTPFixture(t, "automation")
	// A receipt snapshot can be delayed while another receiver consumes it.
	// Its old deadline does not prove that the current original was unconsumed.
	raw, _ := json.Marshal(op)
	for _, phase := range []string{"review", "queued"} {
		t.Run(phase, func(t *testing.T) {
			original := storage.PresentationOperation{Account: "owner", Context: string(raw),
				RequestID: op.RequestID, ViewID: "original-view", Phase: phase,
				WindowID: op.Window.ResourceID, WindowIncarnation: op.Window.ResourceIncarnation,
				ExpiresAtMS: time.Now().Add(-time.Minute).UnixMilli()}
			w := httptest.NewRecorder()
			s.writePresentationReceipt(w, 200, original)
			var response struct {
				Receipt struct {
					Phase string `json:"phase"`
				} `json:"receipt"`
			}
			if json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Receipt.Phase != phase {
				t.Fatal("snapshot formatting invented a terminal non-consumption outcome", w.Body.String())
			}
		})
	}
}
