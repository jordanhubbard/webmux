package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func nativeSessionFixture(t *testing.T, s *Server, n int) []string {
	t.Helper()
	ids := []string{}
	for i := 0; i < n; i++ {
		value, err := s.sessions.Create("owner", session.CreateRequest{Hostname: "owned.invalid", Username: "fixture", Transport: "unsupported-native-fixture"})
		if err != nil || value.State != "error" {
			t.Fatal("non-executing terminal fixture failed", err, value.State)
		}
		ids = append(ids, value.ID)
	}
	return ids
}
func readNativePage(t *testing.T, h http.Handler, key, revision, cursor string) nativeSessionPage {
	t.Helper()
	path := "/api/native-bridge/servers/local/sessions"
	if cursor != "" {
		path += "?cursor=" + cursor
	}
	r := nativeBridgeRequest(h, "GET", path, key, revision)
	requireStatus(t, r, 200)
	var page nativeSessionPage
	if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Contract != "webmux-native-sessions/v1" || page.Owner != "owner" {
		t.Fatal("wrong terminal page identity")
	}
	return page
}
func nativeTerminalSelectionRequest(h http.Handler, id, key, target, execution string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/api/native-bridge/servers/local/term/"+id, nil)
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("X-WebMux-Target-Revision", target)
	if execution != "" {
		r.Header.Set("X-WebMux-Session-Revision", execution)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func secondNativeGrant(t *testing.T, s *Server) string {
	t.Helper()
	key := strings.Repeat("second-native-fixture-", 3)
	d, _ := s.serverDirectory()
	d.Grants = append(d.Grants, serverGrant{ID: "second-phone", Owner: "owner", Kind: nativeBridgeGrantKind, NativeBridge: true, Credential: key, ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)})
	federationConfig(t, s, d)
	return key
}
func TestNativeSessionPagesHaveCompleteBoundedInventoryAndAuthenticatedCursors(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	ids := nativeSessionFixture(t, s, 205)
	key := nativeBridgeGrantFixture(t, s, "owner")
	revision := nativeDirectory(t, h, key)[0].TargetRevision
	first := readNativePage(t, h, key, revision, "")
	if len(first.Sessions) != 100 || first.NextCursor == "" {
		t.Fatal("first page is incomplete")
	}
	second := readNativePage(t, h, key, revision, first.NextCursor)
	third := readNativePage(t, h, key, revision, second.NextCursor)
	if len(second.Sessions) != 100 || len(third.Sessions) != 5 || third.NextCursor != "" {
		t.Fatal("terminal pagination silently omitted records")
	}
	seen := map[string]bool{}
	for _, p := range []nativeSessionPage{first, second, third} {
		for _, v := range p.Sessions {
			if seen[v.ID] || len(v.Revision) != 64 {
				t.Fatal("ambiguous terminal identity")
			}
			seen[v.ID] = true
		}
	}
	for _, id := range ids {
		if !seen[id] {
			t.Fatal("terminal omitted from pages")
		}
	}
	raw, _ := base64.RawURLEncoding.DecodeString(first.NextCursor)
	var cursor nativeSessionCursor
	_ = json.Unmarshal(raw, &cursor)
	cursor.Offset = 150
	raw, _ = json.Marshal(cursor)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/local/sessions?cursor="+base64.RawURLEncoding.EncodeToString(raw), key, revision), 409)
	otherKey := secondNativeGrant(t, s)
	otherTarget := nativeDirectory(t, h, otherKey)[0].TargetRevision
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/local/sessions?cursor="+first.NextCursor, otherKey, otherTarget), 409)
	nativeSessionFixture(t, s, 1)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/local/sessions?cursor="+first.NextCursor, key, revision), 409)
}
func TestNativeTerminalSelectionBindsGrantExecutionAndReceivingBoot(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	ids := nativeSessionFixture(t, s, 1)
	key := nativeBridgeGrantFixture(t, s, "owner")
	target := nativeDirectory(t, h, key)[0].TargetRevision
	row := readNativePage(t, h, key, target, "").Sessions[0]
	requireStatus(t, nativeTerminalSelectionRequest(h, ids[0], key, target, ""), 428)
	other := secondNativeGrant(t, s)
	otherTarget := nativeDirectory(t, h, other)[0].TargetRevision
	requireStatus(t, nativeTerminalSelectionRequest(h, ids[0], other, otherTarget, row.Revision), 409)
	_, _ = s.sessions.Reconnect("owner", ids[0], "")
	requireStatus(t, nativeTerminalSelectionRequest(h, ids[0], key, target, row.Revision), 409)
	changed := readNativePage(t, h, key, target, "").Sessions[0]
	if changed.Revision == row.Revision {
		t.Fatal("restarted terminal retained its old selection")
	}
	s.nativeBridgeSecret[0] ^= 1
	target = nativeDirectory(t, h, key)[0].TargetRevision
	requireStatus(t, nativeTerminalSelectionRequest(h, ids[0], key, target, changed.Revision), 409)
}
func TestNativeSessionPagesRefuseOtherQuerySurfacesAndExcludeCredentialState(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	nativeSessionFixture(t, s, 1)
	key := nativeBridgeGrantFixture(t, s, "owner")
	target := nativeDirectory(t, h, key)[0].TargetRevision
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/local/sessions?token=not-accepted", key, target), 400)
	page := readNativePage(t, h, key, target, "")
	raw, _ := json.Marshal(page)
	for _, field := range []string{"password", "private_key", "exec_command", "recovery_key", key} {
		if strings.Contains(string(raw), field) {
			t.Fatal("private terminal state exported")
		}
	}
}
