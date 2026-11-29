package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func commonTerminalGrant(t *testing.T, s *Server) string {
	t.Helper()
	key := sessionClientGrantFixture(t, s, "owner")
	d, _ := s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "terminal.observe", "terminal.input")
	d.Grants[0].Runtimes = fixtureSessionSet(t, terminalRuntimeID)
	federationConfig(t, s, d)
	return key
}
func commonTerminalPage(t *testing.T, h http.Handler, key, cursor string) ([]commonSession, string) {
	t.Helper()
	path := "/session-access/v1/runtimes/webmux/sessions"
	if cursor != "" {
		path += "?cursor=" + cursor
	}
	response := request(h, "GET", path, "", key)
	requireStatus(t, response, 200)
	var page struct {
		Contract   string          `json:"contract"`
		Sessions   []commonSession `json:"sessions"`
		NextCursor string          `json:"next_cursor"`
	}
	if json.Unmarshal(response.Body.Bytes(), &page) != nil || page.Contract != protocol.Contract {
		t.Fatal("invalid common session page")
	}
	return page.Sessions, page.NextCursor
}
func TestCommonTerminalInventoryHasNativeAuthorityHostAndBoundedOwnerQualifiedSelections(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	ids := nativeSessionFixture(t, s, 205)
	key := commonTerminalGrant(t, s)
	description := request(h, "GET", "/session-access/v1", "", key)
	requireStatus(t, description, 200)
	var root struct {
		Contract  string             `json:"contract"`
		Runtimes  []commonRuntime    `json:"runtimes"`
		Principal protocol.Principal `json:"authenticated_principal"`
	}
	if json.Unmarshal(description.Body.Bytes(), &root) != nil || root.Contract != protocol.Contract || len(root.Runtimes) != 1 ||
		!root.Principal.Valid() || root.Runtimes[0].RuntimeID != "webmux" || root.Runtimes[0].DisplayName == "fixture" {
		t.Fatal("runtime identity is not native", description.Body.String())
	}
	rows, cursor := commonTerminalPage(t, h, key, "")
	if len(rows) != 100 || cursor == "" {
		t.Fatal("inventory is not bounded")
	}
	all := append([]commonSession{}, rows...)
	for cursor != "" {
		var next []commonSession
		next, cursor = commonTerminalPage(t, h, key, cursor)
		all = append(all, next...)
	}
	if len(all) != len(ids) {
		t.Fatal("inventory omitted native terminal records")
	}
	seen := map[string]bool{}
	for _, row := range all {
		if seen[row.ID] || row.Selection.Validate() != nil || row.Selection.SessionID != row.ID ||
			row.Selection.Owner != root.Principal || row.Selection.RuntimeIncarnation != root.Runtimes[0].RuntimeIncarnation ||
			row.Reachability != "unknown" {
			t.Fatal("terminal authority or reachability was invented")
		}
		seen[row.ID] = true
	}
	status := request(h, "GET", "/session-access/v1/runtimes/webmux/sessions/"+rows[0].ID, "", key)
	requireStatus(t, status, 200)
	var current struct {
		Session commonSession `json:"session"`
	}
	_ = json.Unmarshal(status.Body.Bytes(), &current)
	if protocol.MatchSelection(rows[0].Selection, current.Session.Selection, time.Now().UnixMilli()) != nil {
		t.Fatal("stable session changed identity")
	}
	// A native owner mapping selects that owner's catalog, never all OS sessions.
	d, _ := s.serverDirectory()
	d.Grants[0].Owner = "other"
	federationConfig(t, s, d)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/sessions", "", key), 403)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/sessions/"+rows[0].ID, "", key), 403)
}
func TestCommonTerminalRejectsLegacyAuthorityWrongAudienceAndUnboundedOptions(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	legacy := nativeBridgeGrantFixture(t, s, "owner")
	requireStatus(t, request(h, "GET", "/session-access/v1", "", legacy), 403)
	// Use a clean directory for the independent session client credential.
	federationConfig(t, s, serverDirectory{Version: 1})
	key := commonTerminalGrant(t, s)
	for _, path := range []string{"/session-access/v1?target=all",
		"/session-access/v1/runtimes/webmux/sessions?limit=10000",
		"/session-access/v1/runtimes/webmux/sessions?cursor=a&cursor=b"} {
		requireStatus(t, request(h, "GET", path, "", key), 400)
	}
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/mac/sessions", "", key), 403)
	d, _ := s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read")
	federationConfig(t, s, d)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/sessions", "", key), 403)
}
func TestCommonTerminalAttachRequiresOriginalSelectionAndRestrictsObserverFrames(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	nativeSessionFixture(t, s, 1)
	key := commonTerminalGrant(t, s)
	rows, _ := commonTerminalPage(t, h, key, "")
	selected := rows[0].Selection
	path := "/session-access/v1/runtimes/webmux/sessions/" + rows[0].ID + "/terminal"
	requireStatus(t, request(h, "GET", path, "", key), 428)
	attach := func(value protocol.Selection) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+key)
		raw, _ := json.Marshal(value)
		r.Header.Set("X-Session-Selection", string(raw))
		response := httptest.NewRecorder()
		h.ServeHTTP(response, r)
		return response
	}
	bad := selected
	bad.ExpiresAtMS = time.Now().Add(-time.Second).UnixMilli()
	requireStatus(t, attach(bad), 409)
	bad = selected
	bad.Owner.SubjectID = "other"
	requireStatus(t, attach(bad), 409)
	bad = selected
	bad.RuntimeID = "codex"
	requireStatus(t, attach(bad), 409)
	// Observe-only authorization can attach, but cannot mutate input/resize/focus.
	d, _ := s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "terminal.observe")
	federationConfig(t, s, d)
	rows, _ = commonTerminalPage(t, h, key, "")
	raw, _ := json.Marshal(rows[0].Selection)
	server := httptest.NewServer(h)
	defer server.Close()
	headers := http.Header{"Authorization": {"Bearer " + key}, "X-Session-Selection": {string(raw)}}
	ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+path, headers)
	if err != nil {
		if response != nil {
			t.Fatal(response.Status, err)
		}
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err = ws.WriteJSON(map[string]any{"type": "focus"}); err != nil {
		t.Fatal(err)
	}
	for {
		_, _, err = ws.ReadMessage()
		if err != nil {
			break
		}
	}
	if !websocket.IsCloseError(err, 1008) {
		t.Fatal("observer frame gained mutation authority", err)
	}
}
func TestCommonTerminalStreamRechecksRoleAndGrantAfterAttach(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	nativeSessionFixture(t, s, 1)
	key := commonTerminalGrant(t, s)
	rows, _ := commonTerminalPage(t, h, key, "")
	raw, _ := json.Marshal(rows[0].Selection)
	server := httptest.NewServer(h)
	defer server.Close()
	path := "/session-access/v1/runtimes/webmux/sessions/" + rows[0].ID + "/terminal"
	ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+path,
		http.Header{"Authorization": {"Bearer " + key}, "X-Session-Selection": {string(raw)}})
	if err != nil {
		if response != nil {
			t.Fatal(response.Status, err)
		}
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	d, _ := s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "session.read")
	federationConfig(t, s, d)
	_ = ws.WriteJSON(map[string]any{"type": "input", "data": "must not dispatch"})
	for {
		_, _, err = ws.ReadMessage()
		if err != nil {
			break
		}
	}
	if !websocket.IsCloseError(err, 1008) {
		t.Fatal("revocation did not close native stream", err)
	}
}
