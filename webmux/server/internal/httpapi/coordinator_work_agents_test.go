package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

func TestAssignmentAvailabilityIsScopedAndRequiresFreshLocalSource(t *testing.T) {
	s, h, _, original, _ := taskAdoptionFixture(t)
	plainAgent := s.CoordinationAgentHandler()
	agent := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(coordinationclient.WorkerInstanceHeader, strings.Repeat("a", 32))
		plainAgent.ServeHTTP(w, r)
	})
	listener := httptest.NewServer(agent)
	t.Cleanup(listener.Close)
	s.EnableSessionCoordination(listener.URL)
	node, err := s.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	snapshots, err := s.coordinationSnapshots()
	if err != nil {
		t.Fatal(err)
	}
	inputs := s.coordinationInputs(node, snapshots)
	if len(inputs) != 1 {
		t.Fatal(inputs)
	}
	if err = s.sessionCoord.service.Sync(node, inputs); err != nil {
		t.Fatal(err)
	}
	capability, err := s.sessionCoord.service.Provision(node, inputs[0])
	if err != nil {
		t.Fatal(err)
	}
	subject := coordinationRef(node, original)
	requireStatus(t, request(plainAgent, "POST", "/availability", `{"available":true}`, capability), 409)
	response := request(agent, "POST", "/availability", `{"available":true,"seconds":120}`, capability)
	requireStatus(t, response, 200)
	var offer plane.WorkOffer
	if err := json.Unmarshal(response.Body.Bytes(), &offer); err != nil || offer.Worker != subject || offer.Project == "" || offer.ContextDigest == "" || offer.Revision != 1 || !offer.Available {
		t.Fatal(offer, err)
	}
	local := request(agent, "GET", "/work", "", capability)
	requireStatus(t, local, 200)
	var view plane.WorkerView
	if err := json.Unmarshal(local.Body.Bytes(), &view); err != nil || view.AssignmentOffer == nil || view.AssignmentOffer.Revision != offer.Revision || view.ExecutionAdmission {
		t.Fatal(view, err)
	}
	requireStatus(t, request(agent, "GET", "/work", "", "wmc1.forged.value"), 401)
	for _, body := range []string{`{}`, `{"available":true,"seconds":1}`, `{"available":true,"context_sha256":"forged"}`, `{"available":true,"worker":{"session_id":"other"}}`, `{"available":true,"hardware":{}}`, `{"available":true} {}`} {
		requireStatus(t, request(agent, "POST", "/availability", body, capability), 400)
	}
	requireStatus(t, request(agent, "POST", "/availability", `{"available":true}`, ""), 401)
	requireStatus(t, request(agent, "POST", "/availability?project=forged", `{"available":true}`, capability), 400)
	requireStatus(t, request(agent, "POST", "/assignments/report", `{"request_id":"cannot-create-a-job","assignment_id":"`+strings.Repeat("f", 64)+`","fence":1,"action":"acknowledge"}`, capability), 401)
	requireStatus(t, request(agent, "POST", "/assignments/report", `{"request_id":"cannot-release-work","assignment_id":"`+strings.Repeat("f", 64)+`","fence":1,"action":"complete"}`, capability), 400)
	requireStatus(t, request(agent, "POST", "/availability", `{"available":false}`, capability), 200)
	admin := token(t, s, "owner")
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	requireStatus(t, request(agent, "POST", "/availability", `{"available":true}`, capability), 409)
	current, err := s.sessions.Get("owner", original.ID)
	if err != nil || current.CreatedAt != original.CreatedAt || current.State != "connected" {
		t.Fatal("availability changed worker lifecycle", current, err)
	}
}
