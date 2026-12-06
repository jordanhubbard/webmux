package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/operatingmode"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

type modeTransport func(*http.Request) (*http.Response, error)

func (f modeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func terminalModeFixture(t *testing.T, transport modeTransport) (*Server, http.Handler) {
	t.Helper()
	store, err := storage.OpenFS(t.TempDir(), fstest.MapFS{"auth.yaml": {Data: []byte("auth:\n  mode: local\n  users: []\n")}, "app.yaml": {Data: []byte("app:\n  terminal_grid: {max_cols: 3, max_rows: 4}\n")}})
	if err != nil {
		t.Fatal(err)
	}
	options := Options{Name: "terminal-mode", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if transport != nil {
		options.AIHTTPClient = &http.Client{Transport: transport}
	}
	s, err := New(store, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, s.Handler()
}
func modeAdmin(t *testing.T, h http.Handler) string {
	t.Helper()
	return responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"mode-fixture-password"}`, ""))
}
func TestTerminalModeKeepsCoreFederationLogsAndModelConfigurationInert(t *testing.T) {
	var calls atomic.Int64
	s, h := terminalModeFixture(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("model transport must remain unused")
	})
	admin := modeAdmin(t, h)
	s.EnableSessionCoordination("http://127.0.0.1:1")
	s.StartOperatingModes()
	requireStatus(t, request(h, "PUT", "/api/evaluator/config", `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","model":"m","api_key":"private-fixture"}`, admin), 200)
	requireStatus(t, request(h, "POST", "/api/evaluator/config/test", `{}`, admin), 409)
	requireStatus(t, request(h, "POST", "/api/evaluator/questions", `{"question":"Do work"}`, admin), 409)
	requireStatus(t, request(h, "POST", "/api/ai/chat", `{"message":"Do work"}`, admin), 409)
	requireStatus(t, request(h, "GET", "/api/agents/sessions", "", admin), 409)
	requireStatus(t, request(h, "POST", "/api/session-coordination/messages", `{}`, admin), 409)
	disabled := request(h, "GET", "/api/evaluator", "", admin)
	requireStatus(t, disabled, 200)
	if !strings.Contains(disabled.Body.String(), `"status":"disabled"`) {
		t.Fatal(disabled.Body.String())
	}
	mode := request(h, "GET", "/api/operation-mode", "", admin)
	requireStatus(t, mode, 200)
	if !strings.Contains(mode.Body.String(), `"mode":"terminal"`) || !strings.Contains(mode.Body.String(), `"model_required":false`) {
		t.Fatal(mode.Body.String())
	}
	id := nativeSessionFixture(t, s, 1)[0]
	key := commonTerminalGrant(t, s)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/sessions", "", key), 200)
	dir := filepath.Join(s.store.Home, "logs", "sessions")
	os.MkdirAll(dir, 0700)
	name := "session-" + id + "-fixture.log"
	os.WriteFile(filepath.Join(dir, name), []byte("core transcript"), 0600)
	requireStatus(t, request(h, "GET", "/session-access/v1/runtimes/webmux/sessions/"+id+"/logs/"+name, "", key), 200)
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.operation.transition.Lock()
		ready := s.operation.revision != ""
		s.operation.transition.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("mode supervisor did not reconcile")
		}
		time.Sleep(time.Millisecond)
	}
	if calls.Load() != 0 {
		t.Fatal("terminal mode called a model")
	}
	if _, err := os.Stat(filepath.Join(s.store.Home, "data", "coordination")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("terminal mode opened agent ledger: %v", err)
	}
	s.evaluatorMu.Lock()
	workers := len(s.evaluators)
	running := s.evaluatorCancel != nil
	s.evaluatorMu.Unlock()
	if workers != 0 || running || s.sessionCoord.cancel != nil {
		t.Fatal("terminal mode initialized optional workers")
	}
	if _, err := os.Stat(s.store.ConfigPath("servers.yaml")); err != nil {
		t.Fatal("core federation configuration unavailable")
	}
}
func TestModeOffCancelsRealProviderRequestsAndRejectsFurtherWork(t *testing.T) {
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	var calls atomic.Int64
	s, h := terminalModeFixture(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		started <- struct{}{}
		<-r.Context().Done()
		cancelled <- struct{}{}
		return nil, r.Context().Err()
	})
	admin := modeAdmin(t, h)
	requireStatus(t, request(h, "PUT", "/api/evaluator/config", `{"provider":"openrouter","base_url":"https://openrouter.ai/api/v1","model":"m","api_key":"private-fixture"}`, admin), 200)
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"coordinator"}`, admin), 200)
	done := make(chan int, 1)
	go func() {
		done <- request(h, "POST", "/api/evaluator/questions", `{"question":"Explain the current review"}`, admin).Code
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not start")
	}
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("mode off did not cancel model transport")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("question did not finish after cancellation")
	}
	requireStatus(t, request(h, "POST", "/api/evaluator/questions", `{"question":"Do more"}`, admin), 409)
	if calls.Load() != 1 {
		t.Fatal("model called after coordinator was disabled")
	}
	s.evaluatorMu.Lock()
	worker := s.evaluators["owner"]
	s.evaluatorMu.Unlock()
	if worker.View().BlockerCode == "connection_failed" {
		t.Fatal("mode cancellation falsely invalidated provider credentials")
	}
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"coordinator"}`, admin), 200)
	config, err := s.loadEvaluatorConnection()
	if err != nil || !config.Configured() {
		t.Fatal("mode off discarded stored model connection")
	}
}
func TestModeSelectionIsAdminOnlyRevisionBoundAndLegacyPolicyIsSameSwitch(t *testing.T) {
	s, h := terminalModeFixture(t, nil)
	admin := modeAdmin(t, h)
	requireStatus(t, request(h, "POST", "/api/auth/register", `{"username":"member","password":"member-password"}`, admin), 201)
	member := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"member","password":"member-password"}`, ""))
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"coordinator"}`, member), 403)
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"invalid"}`, admin), 400)
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"coordinator","mission":"new goal"}`, admin), 400)
	var initial struct {
		Revision string `json:"revision"`
	}
	json.Unmarshal(request(h, "GET", "/api/operation-mode", "", admin).Body.Bytes(), &initial)
	requireStatus(t, request(h, "PUT", "/api/session-coordination/policy", `{"enabled":true}`, admin), 204)
	mode, _ := operatingmode.Load(s.store)
	if mode.Mode != operatingmode.Coordinator {
		t.Fatal("legacy switch created independent policy")
	}
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"terminal","revision":"`+initial.Revision+`"}`, admin), 409)
	requireStatus(t, request(h, "PUT", "/api/session-coordination/policy", `{"enabled":false}`, admin), 204)
	mode, _ = operatingmode.Load(s.store)
	if mode.Mode != operatingmode.Terminal {
		t.Fatal("legacy disable did not select terminal mode")
	}
	if _, err := s.sessionCoord.service.Enabled("unused"); !errors.Is(err, plane.ErrDisabled) {
		t.Fatal("stale ledger access not denied by terminal mode")
	}
}
