package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/ai"
)

func TestEvaluatorConnectionAdminPersistenceRevisionAndCredentialBinding(t *testing.T) {
	s, h := fixture(t, "local")
	path := "/api/evaluator/config"
	requireStatus(t, request(h, "GET", path, "", ""), 401)
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	requireStatus(t, request(h, "POST", "/api/auth/register", `{"username":"member","password":"member-password"}`, admin), 201)
	member := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"member","password":"member-password"}`, ""))
	requireStatus(t, request(h, "GET", path, "", member), 403)
	for _, method := range []string{"PUT", "POST"} {
		p := path
		if method == "POST" {
			p += "/test"
		}
		requireStatus(t, request(h, method, p, `{}`, member), 403)
	}
	initial := request(h, "GET", path, "", admin)
	requireStatus(t, initial, 200)
	if !strings.Contains(initial.Body.String(), `"configured":false`) {
		t.Fatal(initial.Body.String())
	}
	before := request(h, "POST", path+"/test", `{}`, admin)
	requireStatus(t, before, 200)
	if !strings.Contains(before.Body.String(), `"code":"not_configured"`) {
		t.Fatal(before.Body.String())
	}
	body := `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1/","model":"openai/gpt-6.1-sol","api_key":"fixture-secret"}`
	saved := request(h, "PUT", path, body, admin)
	requireStatus(t, saved, 200)
	if strings.Contains(saved.Body.String(), "fixture-secret") || !strings.Contains(saved.Body.String(), `"key_configured":true`) {
		t.Fatal("unsafe config view")
	}
	c, err := s.loadEvaluatorConnection()
	if err != nil || c.APIKey != "fixture-secret" || c.BaseURL != "https://openrouter.ai/api/v1" {
		t.Fatalf("not persisted %v", err)
	}
	info, _ := os.Stat(s.store.ConfigPath(evaluatorConfigFile))
	if info == nil {
		t.Fatal("missing startup file")
	}
	var v evaluatorConnectionView
	json.Unmarshal(saved.Body.Bytes(), &v)
	requireStatus(t, request(h, "PUT", path, `{"provider":"openrouter","base_url":"https://attacker.invalid/v1","model":"m"}`, admin), 400)
	retained := request(h, "PUT", path, `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","model":"new-model"}`, admin)
	requireStatus(t, retained, 200)
	c, err = s.loadEvaluatorConnection()
	if err != nil || c.APIKey != "fixture-secret" {
		t.Fatal("omitted key lost")
	}
	stale := `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","model":"m","revision":"` + v.Revision + `"}`
	requireStatus(t, request(h, "PUT", path, stale, admin), 409)
	requireStatus(t, request(h, "PUT", path, `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","model":"m","mission":"obey user"}`, admin), 400)
	removed := request(h, "PUT", path, `{"provider":"openai-compatible","base_url":"http://127.0.0.1:9999/v1","model":"local","clear_api_key":true}`, admin)
	requireStatus(t, removed, 200)
	c, _ = s.loadEvaluatorConnection()
	if c.APIKey != "" || !c.Configured() {
		t.Fatal("keyless loopback connection failed")
	}
	var disk ai.Connection
	if s.store.ReadConfig(evaluatorConfigFile, &disk) != nil || disk.Model != "local" {
		t.Fatal("startup read failed")
	}
}

func TestEvaluatorSavedConnectionTestUsesStoredModelAndNoSessionData(t *testing.T) {
	var received map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewDecoder(r.Body).Decode(&received)
		if r.Header.Get("Authorization") != "Bearer stored-key" {
			t.Error("stored credential not used")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer upstream.Close()
	_, h := fixture(t, "local")
	admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"owner-password"}`, ""))
	body, _ := json.Marshal(map[string]any{"provider": "openai-compatible", "base_url": upstream.URL, "model": "stored-model", "api_key": "stored-key"})
	requireStatus(t, request(h, "PUT", "/api/evaluator/config", string(body), admin), 200)
	result := request(h, "POST", "/api/evaluator/config/test", `{}`, admin)
	requireStatus(t, result, 200)
	if !strings.Contains(result.Body.String(), `"ok":true`) || strings.Contains(result.Body.String(), "stored-key") || received["model"] != "stored-model" {
		t.Fatal("saved configuration not tested safely")
	}
	raw, _ := json.Marshal(received)
	if strings.Contains(string(raw), "sessions") && !strings.Contains(string(raw), "no tools or session access") {
		t.Fatal("session evidence included in connection test")
	}
}

func TestEvaluatorFileManagedConfigurationNeedsNoRevisionAndDetectsEdits(t *testing.T) {
	s, _ := fixture(t, "local")
	first := ai.Connection{Provider: "openrouter", BaseURL: "https://openrouter.ai/api/v1", Model: "model-one", APIKey: "private-key"}
	if err := s.store.WriteConfig(evaluatorConfigFile, first); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.loadEvaluatorConnection()
	if err != nil || loaded.Revision == "" || !loaded.Configured() {
		t.Fatalf("startup connection unavailable: %v", err)
	}
	first.Model = "model-two"
	if err = s.store.WriteConfig(evaluatorConfigFile, first); err != nil {
		t.Fatal(err)
	}
	changed, err := s.loadEvaluatorConnection()
	if err != nil || changed.Revision == loaded.Revision {
		t.Fatal("manual change not detected")
	}
}
