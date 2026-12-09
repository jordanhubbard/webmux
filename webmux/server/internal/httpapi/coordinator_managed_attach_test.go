package httpapi

import (
	"testing"
)

func TestManagedAttachmentHTTPGatesHaveNoNativeOrPaneEffects(t *testing.T) {
	s, h := terminalModeFixture(t, nil)
	path := "/api/coordinator/managed-threads/thread-one/attach"
	requireStatus(t, request(h, "POST", path, "{}", ""), 401)
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"managed-pane-fixture-password"}`, ""))
	requireStatus(t, request(h, "POST", path, "{}", admin), 409)
	requireStatus(t, request(h, "POST", "/api/auth/register", `{"username":"member","password":"member-fixture-password"}`, admin), 201)
	member := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"member","password":"member-fixture-password"}`, ""))
	requireStatus(t, request(h, "POST", path, "{}", member), 403)
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"coordinator"}`, admin), 200)
	for _, body := range []string{`{"argv":["/foreign/program"]}`, `{"pid":1}`, `{"native_home":"/foreign/home"}`, `{"goal":"replacement"}`} {
		requireStatus(t, request(h, "POST", path, body, admin), 400)
	}
	if len(s.sessions.List("owner")) != 0 {
		t.Fatal("invalid attachment created a pane")
	}
	if claims, err := s.sessionCoord.service.ManagedExecutions("owner"); err != nil || len(claims) != 0 {
		t.Fatal("invalid attachment created native ownership", err)
	}
}
