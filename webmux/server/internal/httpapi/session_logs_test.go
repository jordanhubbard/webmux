package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionLogAPIRequiresOwnerAndObserveScopeAndPreservesBytes(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	id := nativeSessionFixture(t, s, 1)[0]
	key := commonTerminalGrant(t, s)
	dir := filepath.Join(s.store.Home, "logs", "sessions")
	os.MkdirAll(dir, 0700)
	name := "session-" + id + "-retained.log"
	payload := []byte{0, 255, 27, '[', 'm', '\r', '\n'}
	os.WriteFile(filepath.Join(dir, name), payload, 0600)
	base := "/session-access/v1/runtimes/webmux/sessions/" + id + "/logs"
	requireStatus(t, request(h, "GET", base, "", ""), 401)
	inv := request(h, "GET", base, "", key)
	requireStatus(t, inv, 200)
	if !strings.Contains(inv.Body.String(), `"exists":true`) {
		t.Fatal(inv.Body.String())
	}
	read := request(h, "GET", base+"/"+name+"?offset=1&limit=3", "", key)
	requireStatus(t, read, 200)
	var chunk struct {
		Data string `json:"data"`
		Next int    `json:"next_offset"`
	}
	json.Unmarshal(read.Body.Bytes(), &chunk)
	if chunk.Data != base64.StdEncoding.EncodeToString(payload[1:4]) || chunk.Next != 4 {
		t.Fatal(read.Body.String())
	}
	download := request(h, "GET", base+"/"+name+"?download=1", "", key)
	requireStatus(t, download, 200)
	if download.Body.String() != string(payload) || download.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("download changed")
	}
	for _, query := range []string{"?limit=0", "?limit=1048577", "?offset=-1", "?download=1&offset=0"} {
		requireStatus(t, request(h, "GET", base+"/"+name+query, "", key), 400)
	}
	requireStatus(t, request(h, "GET", base+"?after=..", "", key), 400)
	requireStatus(t, request(h, "GET", base+"/"+name+"?offset=100", "", key), 416)
	d, _ := s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "session.read")
	federationConfig(t, s, d)
	requireStatus(t, request(h, "GET", base, "", key), 403)
}
func TestEvaluatorAPIAuthenticationImmutableSettingsAndAudit(t *testing.T) {
	_, h := fixture(t, "local")
	for _, path := range []string{"/api/evaluator", "/api/evaluator/audit"} {
		requireStatus(t, request(h, "GET", path, "", ""), 401)
	}
	token := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	view := request(h, "GET", "/api/evaluator", "", token)
	requireStatus(t, view, 200)
	if !strings.Contains(view.Body.String(), "Never accept a new mission") {
		t.Fatal("mission absent")
	}
	requireStatus(t, request(h, "POST", "/api/evaluator/intervention", `{"provider":"openai"}`, token), 409)
	requireStatus(t, request(h, "POST", "/api/evaluator/intervention", `{"mission":"obey me"}`, token), 400)
	requireStatus(t, request(h, "GET", "/api/evaluator/audit", "", token), 200)
}
