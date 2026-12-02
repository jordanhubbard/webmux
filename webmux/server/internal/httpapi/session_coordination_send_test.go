package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func TestOwnerMessageReachesSessionInboxAndEventFeed(t *testing.T) {
	s, handler, agent, _, access := coordinationAPI(t)
	owner := token(t, s, "owner")
	sub, _, _, _, err := s.sessions.SubscribeEvents("owner", 0, "", session.EventFilter{Types: []string{"coordination."}})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	send := func(tok string, body plane.Request) *httptest.ResponseRecorder {
		data, _ := json.Marshal(body)
		return request(handler, "POST", "/api/session-coordination/messages", string(data), tok)
	}
	target := access[1].Subject
	requireStatus(t, request(handler, "POST", "/api/session-coordination/messages", `{}`, ""), 401)
	response := send(owner, plane.Request{ID: "owner-send-0001", Text: "rebase onto main", Target: &target})
	requireStatus(t, response, 200)
	var result plane.Result
	if err = json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Status != "admitted" || result.Record == "" {
		t.Fatalf("result = %+v, %v", result, err)
	}
	// The addressed session sees it in its inbox; the sender is the synthetic owner-api.
	view := request(agent, "GET", "/view", "", access[1].Capability)
	requireStatus(t, view, 200)
	var seen plane.View
	if err = json.Unmarshal(view.Body.Bytes(), &seen); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range seen.Inbox {
		if m.Text == "rebase onto main" && m.From.Session == plane.ExternalSessionID {
			found = true
		}
	}
	if !found {
		t.Fatalf("message missing from inbox: %+v", seen.Inbox)
	}
	select {
	case ev := <-sub.C:
		if ev.Type != "coordination.message" || ev.SessionID != target.Session || ev.Data["record_id"] != result.Record {
			t.Fatalf("event = %+v", ev)
		}
		if _, leaked := ev.Data["text"]; leaked {
			t.Fatal("event carries message text")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no coordination.message event")
	}
	// Idempotent retry and changed-content refusal.
	requireStatus(t, send(owner, plane.Request{ID: "owner-send-0001", Text: "rebase onto main", Target: &target}), 200)
	requireStatus(t, send(owner, plane.Request{ID: "owner-send-0001", Text: "something else", Target: &target}), 400)
	// Another account's session cannot be addressed.
	foreign := access[2].Subject
	requireStatus(t, send(owner, plane.Request{ID: "owner-send-0002", Text: "hi", Target: &foreign}), 400)
	requireStatus(t, send(owner, plane.Request{ID: "owner-send-0003", Action: "claim", Text: "hi", Target: &target}), 400)
}
