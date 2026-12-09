package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/clauderuntime"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

// The Python qualifier owns this disposable native worker/provider namespace.
// This test uses actual HTTP configuration, owner authorization, reviewer and
// durable admission, rather than replacing the native transport with a mock.
func TestNativePeerIsolatedExecutable(t *testing.T) {
	if os.Getenv("WEBMUX_CLAUDE_FIXTURE") != "owner-fixture" {
		t.Skip("requires explicit disposable Claude fixture")
	}
	root, config, id := os.Getenv("WEBMUX_CLAUDE_FIXTURE_ROOT"), os.Getenv("WEBMUX_CLAUDE_CONFIG_DIR"), os.Getenv("WEBMUX_CLAUDE_SESSION_ID")
	if !filepath.IsAbs(root) || filepath.Dir(config) != root {
		t.Fatal("invalid fixture layout")
	}
	ctx, stop := context.WithTimeout(context.Background(), 16*time.Second)
	defer stop()
	catalog, err := native.New(native.Enrollment{Owner: "owner", UID: uint32(os.Geteuid()), ConfigDir: config, SessionIDs: []string{id}})
	if err != nil {
		t.Fatal(err)
	}
	original, err := catalog.Read(ctx, "owner", id, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if original.Directory() != filepath.Join(root, "work") {
		t.Fatal("fixture selected another workspace")
	}
	if os.Getenv("WEBMUX_NATIVE_NO_REPOSITORY") != "1" {
		coordinationGit(t, original.Directory(), "init")
		coordinationGit(t, original.Directory(), "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "root")
		coordinationGit(t, original.Directory(), "remote", "add", "origin", "https://example.test/team/claude-controller.git")
	}
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	admin := token(t, s, "owner")
	profile := claudeRuntimeProfile{Version: 1, Enabled: true, Owner: "owner", UID: uint32(os.Geteuid()), ConfigDir: config, SessionIDs: []string{id}, AllowMessages: true}
	requireStatus(t, request(h, "GET", "/api/coordinator/claude/config", "", ""), 401)
	requireStatus(t, request(h, "GET", "/api/coordinator/claude/config", "", token(t, s, "other")), 403)
	raw, _ := json.Marshal(profile)
	requireStatus(t, request(h, "PUT", "/api/coordinator/claude/config", string(raw), admin), 200)
	if os.Getenv("WEBMUX_NATIVE_NO_REPOSITORY") == "1" {
		source, err := s.claudeCoordinatorSource(ctx, "owner", id)
		if err != nil || source.input.Project.Source != "native-session" {
			t.Fatal("nonrepository fixture did not select native-only authority", err)
		}
	}
	requireStatus(t, request(h, "GET", "/api/coordinator/claude/sessions", "", admin), 200)
	requireStatus(t, request(h, "GET", "/api/coordinator/claude/sessions", "", token(t, s, "other")), 503)
	if os.Getenv("WEBMUX_NATIVE_NO_REPOSITORY") != "1" {
		pin, _ := json.Marshal(map[string]any{"session_id": "claude:" + id, "authority_server_id": "local"})
		requireStatus(t, request(h, "POST", "/api/coordinator/task-authorities", string(pin), admin), 200)
	}
	unresolved := 0
	if os.Getenv("WEBMUX_NATIVE_PENDING_ADVICE") == "1" {
		// Model the real crash window after durable begin-dispatch but before
		// native I/O. Preserve its unknown outcome; only the later, independent
		// reviewer action below uses the actual native transport.
		source, err := s.claudeCoordinatorSource(ctx, "owner", id)
		if err != nil {
			t.Fatal(err)
		}
		source.task.Steer = func(context.Context, string, string, func() error) (nativeSteeringReceipt, error) {
			return nativeSteeringReceipt{Outcome: "uncertain"}, errors.New("fixture crash window before native I/O")
		}
		s.operation.effects.RLock()
		_, err = s.dispatchObservedNativeSubject(ctx, "owner", source, "Preserve the previous retained job while it runs.", "fixture-unobserved-old-advice", "steer", "")
		s.operation.effects.RUnlock()
		if err == nil {
			t.Fatal("Fixture did not retain the first unknown outcome")
		}
		unresolved = 1
	}
	const skills = "Use the original job identity; preserve this native conversation."
	guide, _ := json.Marshal(map[string]string{"content": skills})
	requireStatus(t, request(h, "PUT", "/api/evaluator/guidance", string(guide), admin), 200)
	calls := 0
	const finding = "The owned native conversation is busy while its fixture provider waits."
	reviewer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var input map[string]any
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		modelInput, _ := json.Marshal(input)
		if !strings.Contains(string(modelInput), skills) {
			t.Error("native controller model did not read saved steering skills")
		}
		if unresolved != 0 && !strings.Contains(string(modelInput), "advice_delivery_notice") {
			t.Error("reviewer was not told to preserve the earlier unknown outcome")
		}
		decision, _ := json.Marshal(evaluator.Decision{Summary: "The disposable native job awaits its provider; preserve its scope.", Actions: []evaluator.Action{{Target: "claude:" + id, Intervention: "event_wait", Reason: finding}}})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(decision)}}}})
	}))
	defer reviewer.Close()
	settings, _ := json.Marshal(map[string]any{"provider": "openai-compatible", "base_url": reviewer.URL, "model": "isolated-reviewer"})
	requireStatus(t, request(h, "PUT", "/api/evaluator/config", string(settings), admin), 200)
	engine, err := s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	engine.Tick(ctx)
	intent := ""
	uncertain := false
	for _, entry := range engine.View().Entries {
		if entry.Kind == "steering_intent" {
			if !strings.Contains(entry.Input, "Specific finding: "+finding) {
				t.Fatal("controller dropped the concrete finding before native admission", entry.Input)
			}
			intent = entry.Receipt
		}
		if entry.Kind == "steering_uncertain" {
			uncertain = true
		}
	}
	if intent == "" || !uncertain || calls != 1 {
		t.Fatal("controller did not retain uncertain native advice", engine.View(), calls)
	}
	node, _ := s.coordinationNode()
	inventory, err := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Tasks) != 1 || inventory.Tasks[0].Pending == nil || len(inventory.Tasks[0].UnresolvedAdvice) != unresolved || inventory.Tasks[0].Spec.ScopeKind != "conversation_advice" || inventory.Tasks[0].Pending.NativeTurn != "" || inventory.Tasks[0].Pending.NativeSenderPID != os.Getpid() {
		t.Fatal("advice admitted as exact-turn execution", inventory, err)
	}
	originalCustodian := inventory.Tasks[0].Custodian
	ready, _ := json.Marshal(map[string]any{"marker": intent})
	if err = os.WriteFile(filepath.Join(root, "go-send-ready.json"), ready, 0600); err != nil {
		t.Fatal(err)
	}
	// Restore service state before readback, retaining the original native worker.
	store := s.store
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(store, Options{Name: "local"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h = s.routes()
	engine, err = s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(9 * time.Second); time.Now().Before(deadline); {
		s.maintainNativeTaskReceipts(ctx)
		inventory, err = s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(inventory.Tasks) == 1 && inventory.Tasks[0].Pending == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(inventory.Tasks) != 1 || inventory.Tasks[0].Pending != nil || len(inventory.Tasks[0].UnresolvedAdvice) != unresolved || inventory.Tasks[0].Custodian != originalCustodian || inventory.Tasks[0].ExecutionState != "conversation advice only; execution is not controlled" {
		t.Fatal("native advice receipt/custody incorrect", inventory)
	}
	visible := false
	for _, entry := range engine.View().Entries {
		if entry.Kind == "native_receipt" {
			visible = true
		}
	}
	if !visible || calls != 1 {
		t.Fatal("reconciliation called model or omitted native receipt", engine.View(), calls)
	}
	nativeContext := s.nativeProjectContext(ctx, "owner", inventory.Tasks[0].Project)
	if nativeContext == nil || !nativeContext.Valid() || len(nativeContext.Tasks) != 1 || nativeContext.Tasks[0].ScopeKind != "conversation_advice" || nativeContext.Tasks[0].NativeState == "" || nativeContext.Tasks[0].NativeState == "unknown" || !nativeContext.Incomplete {
		t.Fatal("real native project context unavailable", nativeContext)
	}

	logs := request(h, "GET", "/api/coordinator/claude/sessions/"+id+"/logs", "", admin)
	requireStatus(t, logs, 200)
	if logs.Header().Get("X-WebMux-Log-Available") != "true" {
		t.Fatal("native log existence omitted")
	}
	requireStatus(t, request(h, "GET", "/api/coordinator/claude/sessions/"+id+"/logs", "", token(t, s, "other")), 503)
	if len(s.sessions.List("owner")) != 0 {
		t.Fatal("advice created a broker session")
	}
	if _, err = s.applyOperatingMode("terminal", nil); err != nil {
		t.Fatal(err)
	}
	requireStatus(t, request(h, "GET", "/api/coordinator/claude/sessions", "", admin), 409)
	if _, err = catalog.Read(ctx, "owner", id, func() error { return nil }); err != nil {
		t.Fatal("mode switch lost independent native worker", err)
	}
	t.Log("real Claude controller: one model decision, durable conversation-advice intent, exact native user receipt, visible audit after service restoration, original custody, owner isolation, log availability, and Terminal-mode isolation verified")
}
