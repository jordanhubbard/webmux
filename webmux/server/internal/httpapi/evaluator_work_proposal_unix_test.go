//go:build unix

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func TestReviewerRequestsLocalProposalBeforeAnyAssignmentAdmission(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	source, _, process, original, _ := taskAdoptionFixture(t)
	if err := f.s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	f.s.sessions = source.sessions
	f.taskCwd.Store(process.repo)
	const nativeID = "cadc08a9-0d73-4b44-af10-084a60b44f5b"
	f.activityLoaded.Store([]string{nativeID})
	f.steerThreadID.Store(nativeID)
	f.profile.AllowMessages = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	admin := token(t, f.s, "owner")
	requireStatus(t, request(f.handler, "POST", "/api/coordinator/task-authorities", directoryJSON(map[string]string{"session_id": "codex:" + nativeID, "authority_server_id": "local"}), admin), 200)
	agent := httptest.NewServer(f.s.CoordinationAgentHandler())
	defer agent.Close()
	f.s.EnableSessionCoordination(agent.URL)
	observed := make(chan []evaluator.Observation, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		for _, m := range body.Messages {
			if m.Role == "user" {
				var rows []evaluator.Observation
				if err := json.Unmarshal([]byte(m.Content), &rows); err != nil {
					t.Error(err)
				}
				observed <- rows
			}
		}
		decision, _ := json.Marshal(evaluator.Decision{Summary: "Ask the original worker for an independent unit.", Actions: []evaluator.Action{{Target: "codex:" + nativeID, Intervention: "propose_work", Reason: "The original task has independent parser and UI checks with committed inputs."}}})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(decision)}}}})
	}))
	defer upstream.Close()
	config, _ := json.Marshal(map[string]string{"provider": "openai-compatible", "base_url": upstream.URL, "model": "fixture"})
	requireStatus(t, request(f.handler, "PUT", "/api/evaluator/config", string(config), admin), 200)
	engine, err := f.s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	engine.Tick(context.Background())
	select {
	case rows := <-observed:
		found := false
		for _, row := range rows {
			if row.ID == "codex:"+nativeID {
				found = row.CanSteer && row.CanProposeWork
			}
		}
		if !found {
			t.Fatalf("bound native source did not offer local proposal advice: %+v", rows)
		}
	default:
		t.Fatal("reviewer did not receive observations", engine.View())
	}
	f.mu.Lock()
	steers := len(f.steered)
	f.mu.Unlock()
	if steers != 1 || process.inputs.Load() != 0 {
		t.Fatal("proposal did not use one exact native advice call", steers, process.inputs.Load(), engine.View())
	}
	node, _ := f.s.coordinationNode()
	inventory, err := f.s.sessionCoord.service.WorkInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Assignments) != 0 {
		t.Fatal("requesting a proposal admitted work", inventory, err)
	}
	current, err := f.s.sessions.Get("owner", original.ID)
	if err != nil || current.CreatedAt != original.CreatedAt || current.State != "connected" {
		t.Fatal("proposal advice changed the original terminal", current, err)
	}
	tasks, err := f.s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || len(tasks.Tasks) != 1 || tasks.Tasks[0].Spec.Original != tasks.Tasks[0].Custodian {
		t.Fatal("proposal advice changed parent custody", tasks, err)
	}
}
