package httpapi

import (
	"encoding/json"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagedSourceAdminAndTerminalMode(t *testing.T) {
	s, h := terminalModeFixture(t, nil)
	body := `{"request_id":"new-managed-session","source_directory":"/private/repository","goal":"Explicit new task"}`
	requireStatus(t, request(h, "POST", "/api/coordinator/managed-sessions", body, ""), 401)
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"managed-fixture-password"}`, ""))
	requireStatus(t, request(h, "POST", "/api/coordinator/managed-sessions", body, admin), 409)
	requireStatus(t, request(h, "POST", "/api/auth/register", `{"username":"member","password":"member-fixture-password"}`, admin), 201)
	member := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"member","password":"member-fixture-password"}`, ""))
	requireStatus(t, request(h, "POST", "/api/coordinator/managed-sessions", body, member), 403)
	if rows, e := s.sessionCoord.service.ManagedExecutions("owner"); e != nil || len(rows) != 0 {
		t.Fatal("Terminal/ordinary member request created native work", e)
	}
}
func TestManagedSourceRejectsLifecycleAndPathProofFields(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	admin := token(t, s, "owner")
	for _, body := range []string{`{"request_id":"fixture-request","source_directory":"relative"}`, `{"request_id":"fixture-request","source_directory":"/private/repo","pid":1}`, `{"request_id":"fixture-request","source_directory":"/private/repo","native_home":"/private/foreign"}`, `{"request_id":"fixture-request","source_directory":"/private/repo","checkpoint":{}}`} {
		requireStatus(t, request(h, "POST", "/api/coordinator/managed-sessions", body, admin), 400)
	}
}
func TestManagedSourceContextBindsOwnerOriginalAndImmutableDirectory(t *testing.T) {
	q := managedSourceRequest{Request: "fixture-request", Directory: filepath.Join(t.TempDir(), "repo"), Goal: "Explicit original goal"}
	scope := strings.Repeat("a", 64)
	c := managedSourceContext{Contract: "webmux-managed-source/v1", Owner: "owner", ID: evaluatorDigest(scope + "\n" + q.Request), Request: q, Commit: strings.Repeat("b", 40)}
	raw, _ := json.Marshal(c)
	r := storage.OriginalAdmission{Scope: scope, RequestID: q.Request, Digest: migrationConfiguration(q), Context: string(raw)}
	if _, e := decodeManagedSource("owner", scope, r); e != nil {
		t.Fatal(e)
	}
	for _, mutate := range []func(*managedSourceContext){func(c *managedSourceContext) { c.Owner = "foreign" }, func(c *managedSourceContext) {
		c.Request.Directory = filepath.Join(filepath.Dir(c.Request.Directory), "other")
	}, func(c *managedSourceContext) { c.ID = strings.Repeat("c", 64) }} {
		copy := c
		mutate(&copy)
		raw, _ := json.Marshal(copy)
		r.Context = string(raw)
		if _, e := decodeManagedSource("owner", scope, r); e == nil {
			t.Fatal("original binding changed")
		}
	}
}
