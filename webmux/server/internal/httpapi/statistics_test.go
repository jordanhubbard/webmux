package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStatisticsAvailableInTerminalModeWithoutModel(t *testing.T) {
	s, h := terminalModeFixture(t, nil)
	admin := modeAdmin(t, h)
	requireStatus(t, request(h, "GET", "/api/statistics", "", ""), 401)
	requireStatus(t, request(h, "GET", "/api/statistics?range=year", "", admin), 400)
	requireStatus(t, request(h, "GET", "/api/statistics?range=week", "", admin), 200)
	requireStatus(t, request(h, "GET", "/api/statistics?range=month", "", admin), 200)
	response := request(h, "GET", "/api/statistics", "", admin)
	requireStatus(t, response, 200)
	var view struct {
		Nodes []statisticsNode `json:"nodes"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || len(view.Nodes) != 1 || view.Nodes[0].History == nil || !view.Nodes[0].History.Valid(time.Now()) {
		t.Fatal("singleton statistics invalid", response.Body.String(), err)
	}
	if strings.Contains(response.Body.String(), s.store.Home) || strings.Contains(response.Body.String(), admin) {
		t.Fatal("private path or key exposed")
	}
}
func TestStatisticsFleetGrantAndLocalOnlyExport(t *testing.T) {
	a, b, h, _, secret := nodePair(t, nil)
	admin := token(t, a, "owner")
	requireStatus(t, request(h, "POST", "/api/servers/remote/verify-identity", "{}", admin), 204)
	directory, e := a.serverDirectory()
	if e != nil {
		t.Fatal(e)
	}
	directory.Servers[0].CoordinationOwner = "owner"
	federationConfig(t, a, directory)
	// A general session grant does not acquire host observation rights.
	denied := request(h, "GET", "/api/statistics", "", admin)
	requireStatus(t, denied, 200)
	if !strings.Contains(denied.Body.String(), "Statistics access denied") {
		t.Fatal(denied.Body.String())
	}
	federationConfig(t, b, serverDirectory{Version: 1, Grants: []serverGrant{{ID: "controller", Owner: "owner", Credential: secret, Coordination: true}}})
	response := request(h, "GET", "/api/statistics", "", admin)
	requireStatus(t, response, 200)
	var view struct {
		Nodes []statisticsNode `json:"nodes"`
	}
	if e := json.Unmarshal(response.Body.Bytes(), &view); e != nil || len(view.Nodes) != 2 || view.Nodes[1].History == nil || view.Nodes[1].Error != "" {
		t.Fatal(response.Body.String(), e)
	}
	// The peer endpoint exports just its own history, never recursive cluster access.
	req := httptest.NewRequest("GET", statisticsPath, nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	w := httptest.NewRecorder()
	b.Handler().ServeHTTP(w, req)
	requireStatus(t, w, http.StatusForbidden)
}
