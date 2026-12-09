package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func TestSteeringGuidanceAdminAPIAndRestartPersistence(t *testing.T) {
	s, h := fixture(t, "local")
	path := "/api/evaluator/guidance"
	requireStatus(t, request(h, "GET", path, "", ""), 401)
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	requireStatus(t, request(h, "POST", "/api/auth/register", `{"username":"member","password":"member-password"}`, admin), 201)
	member := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"member","password":"member-password"}`, ""))
	for _, method := range []string{"GET", "PUT"} {
		requireStatus(t, request(h, method, path, `{"content":"change all accounts"}`, member), 403)
	}
	initial := request(h, "GET", path, "", admin)
	requireStatus(t, initial, 200)
	if initial.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("guidance can be cached")
	}
	var first evaluatorGuidanceView
	if err := json.Unmarshal(initial.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.Content != evaluator.DefaultGuidance || !strings.Contains(first.Content, "Resume paused goals") {
		t.Fatal("missing starter skills")
	}
	before, err := s.loadReviewerConfiguration()
	if err != nil {
		t.Fatal(err)
	}
	content := "# Custom skills\nResume paused goals. Track the exact original job.\n"
	raw, _ := json.Marshal(map[string]any{"content": content, "revision": first.Revision})
	saved := request(h, "PUT", path, string(raw), admin)
	requireStatus(t, saved, 200)
	bytes, err := os.ReadFile(s.store.ConfigPath(evaluatorGuidanceFile))
	if err != nil || string(bytes) != content {
		t.Fatal("not stored as plain Markdown", err)
	}
	after, err := s.loadReviewerConfiguration()
	if err != nil || before.Revision == after.Revision || after.Guidance != content {
		t.Fatal("guidance not bound to reviewer configuration", err)
	}
	requireStatus(t, request(h, "PUT", path, string(raw), admin), 409)
	requireStatus(t, request(h, "PUT", path, `{"content":"x","mission":"replace the mission"}`, admin), 400)
	oversized, _ := json.Marshal(map[string]string{"content": strings.Repeat("x", evaluator.MaxGuidanceBytes+1)})
	requireStatus(t, request(h, "PUT", path, string(oversized), admin), 400)
	requireStatus(t, request(h, "PUT", path, `{"content":"bad\u0000control"}`, admin), 400)
	store := s.store
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(store, Options{Name: "restored"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	result := request(s.routes(), "GET", path, "", admin)
	requireStatus(t, result, 200)
	var restored evaluatorGuidanceView
	json.Unmarshal(result.Body.Bytes(), &restored)
	if restored.Content != content {
		t.Fatal("restart lost guidance")
	}
	// Configuration remains editable in Terminal mode, without creating a worker.
	requireStatus(t, request(s.routes(), "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	requireStatus(t, request(s.routes(), "PUT", path, `{"content":"# Terminal-mode saved skills"}`, admin), 200)
	if len(s.evaluators) != 0 {
		t.Fatal("editing skills started a Terminal-mode reviewer")
	}
}

func TestSteeringGuidanceReachesProviderAtStartupAndAfterAPIEdit(t *testing.T) {
	prompts := make(chan string, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		for _, m := range body.Messages {
			if m.Role == "system" {
				prompts <- m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"Skills explained."}}]}`))
	}))
	defer upstream.Close()
	s, h := fixture(t, "local")
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	model, _ := json.Marshal(map[string]string{"provider": "openai-compatible", "base_url": upstream.URL, "model": "fixture-model"})
	requireStatus(t, request(h, "PUT", "/api/evaluator/config", string(model), admin), 200)
	first := "# Startup skill\nTrack original job PID 1234."
	raw, _ := json.Marshal(map[string]string{"content": first})
	requireStatus(t, request(h, "PUT", "/api/evaluator/guidance", string(raw), admin), 200)
	store := s.store
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	s, err = New(store, Options{Name: "restored"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	engine, err := s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	if err = engine.Question(context.Background(), "Explain your current skills"); err != nil {
		t.Fatal(err)
	}
	prompt := <-prompts
	if !strings.Contains(prompt, first) || !strings.HasPrefix(prompt, evaluator.Mission) || !strings.Contains(prompt, "NO action tools") {
		t.Fatal("startup provider did not receive the saved guidance with fixed mission/channel")
	}
	spent := engine.View().Calls
	second := "# API-updated skill\nBatch the existing remote job."
	raw, _ = json.Marshal(map[string]string{"content": second})
	requireStatus(t, request(s.routes(), "PUT", "/api/evaluator/guidance", string(raw), admin), 200)
	if engine.View().Calls != spent {
		t.Fatal("guidance edit reset provider usage")
	}
	if err = engine.Question(context.Background(), "Explain the updated skills"); err != nil {
		t.Fatal(err)
	}
	prompt = <-prompts
	if !strings.Contains(prompt, second) || strings.Contains(prompt, first) {
		t.Fatal("running provider used stale steering skills")
	}
}
