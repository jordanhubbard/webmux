package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// An owner on server A addresses a session on server B by (node, session):
// no project mapping or shared snapshot is involved, only the messages grant.
func TestOwnerMessageToPeerSession(t *testing.T) {
	p := peerPair(t)
	p.messaging(t, true)
	target := p.remote[0].Subject
	body := directoryJSON(map[string]any{"request_id": "remote-owner-0001", "kind": "message", "text": "rebase onto main", "target": target})
	response := request(p.ah, "POST", "/api/session-coordination/messages", body, token(t, p.a, "owner"))
	requireStatus(t, response, 200)
	var result plane.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Status != "admitted" || result.Record == "" {
		t.Fatalf("remote send = %s (%v)", response.Body.String(), err)
	}
	nodeB, _ := p.b.coordinationNode()
	nodeA, _ := p.a.coordinationNode()
	view, err := p.b.sessionCoord.service.AgentView(nodeB, p.remote[0].Capability, mustCoordinationInputs(t, p.b, nodeB), 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range view.Inbox {
		if m.ID == result.Record {
			found = m.Text == "rebase onto main" && m.From.Session == plane.ExternalSessionID && m.From.Node == nodeA
		}
	}
	if !found {
		t.Fatalf("recipient inbox = %+v", view.Inbox)
	}
	// Retrying the request ID returns the original record; changed content is refused.
	again := request(p.ah, "POST", "/api/session-coordination/messages", body, token(t, p.a, "owner"))
	requireStatus(t, again, 200)
	if again.Body.String() != response.Body.String() {
		t.Fatalf("retry changed result: %s", again.Body.String())
	}
	changed := directoryJSON(map[string]any{"request_id": "remote-owner-0001", "kind": "message", "text": "different", "target": target})
	requireStatus(t, request(p.ah, "POST", "/api/session-coordination/messages", changed, token(t, p.a, "owner")), 400)
	if text, err := p.b.sessions.Scrollback("owner", target.Session); err != nil || strings.Contains(text, "rebase onto main") {
		t.Fatal("remote owner message entered the terminal", err)
	}
	// Without the messages grant the peer is not used.
	p.messaging(t, false)
	denied := request(p.ah, "POST", "/api/session-coordination/messages", directoryJSON(map[string]any{"request_id": "remote-owner-0002", "text": "x", "target": target}), token(t, p.a, "owner"))
	requireStatus(t, denied, 200)
	if !strings.Contains(denied.Body.String(), "recipient-unavailable") {
		t.Fatalf("ungranted send = %s", denied.Body.String())
	}
}
