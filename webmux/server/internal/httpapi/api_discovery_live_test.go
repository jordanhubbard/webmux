//go:build !windows

package httpapi

import (
	"encoding/json"
	"testing"
)

// Validates real session and event responses (not only empty lists) against
// the catalog schemas.
func TestLiveSessionAndEventResponsesMatchCatalog(t *testing.T) {
	base, owner, _, handler := eventFixture(t)
	live, code := openSSE(t, base, "/api/events", owner, nil)
	if code != 200 || live.resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d %v", code, live.resp.Header)
	}
	id := createFor(t, handler, owner)
	var sawCreated bool
	for i := 0; i < 3 && !sawCreated; i++ {
		ev := live.next(t)
		raw, _ := json.Marshal(ev)
		var v any
		_ = json.Unmarshal(raw, &v)
		var envelope schema
		for _, op := range catalogOperations {
			if op.Route() == "GET /api/events" {
				envelope = op.EventEnvelope
			}
		}
		if err := validate("event", envelope, v); err != nil {
			t.Errorf("%v: %s", err, raw)
		}
		sawCreated = ev.Type == "session.created" && ev.SessionID == id
	}
	if !sawCreated {
		t.Fatal("no session.created event")
	}
	w := request(handler, "GET", "/api/sessions", "", owner)
	requireStatus(t, w, 200)
	validateBody(t, "GET /api/sessions", 200, w.Body.Bytes())
	w = request(handler, "GET", "/api/sessions/"+id, "", owner)
	requireStatus(t, w, 200)
	validateBody(t, "GET /api/sessions/{id}", 200, w.Body.Bytes())
}
