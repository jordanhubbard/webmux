//go:build unix

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// Qualify the actual native transport, evaluator, configured provider, authority
// pin and ledger together. Only the provider is a deterministic fixture. Never
// connects to a production daemon, task or credential.
func TestCoordinatorNativeIsolatedExecutable(t *testing.T) {
	if os.Getenv("WEBMUX_ISOLATED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("requires explicit isolated native executable qualification")
	}
	for _, lost := range []bool{false, true} {
		name := "acknowledged"
		if lost {
			name = "accepted-receipt-lost"
		}
		t.Run(name, func(t *testing.T) { runCoordinatorNativeIsolated(t, lost) })
	}
}

// This test adapter discards one actual successful native receipt and closes
// only the reviewer's connection. The original job's independent connection is
// retained. Production recovery must reopen, read back, and never resend.
type isolatedLostACKCatalog struct {
	*codexCatalogAdapter
	sends atomic.Int64
}

func (c *isolatedLostACKCatalog) CoordinatorTask(ctx context.Context, owner string, thread codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	task, err := c.codexCatalogAdapter.CoordinatorTask(ctx, owner, thread, assert)
	if err != nil {
		return task, err
	}
	send := task.Steer
	task.Steer = func(ctx context.Context, id, text string, permit func() error) (nativeSteeringReceipt, error) {
		c.sends.Add(1)
		receipt, e := send(ctx, id, text, permit)
		if e == nil && receipt.Outcome == "acknowledged" {
			c.client.Close()
			return nativeSteeringReceipt{Outcome: "unknown", Turn: receipt.Turn, ClientID: id, Digest: receipt.Digest}, fmt.Errorf("isolated accepted receipt loss")
		}
		return receipt, e
	}
	return task, nil
}
func runCoordinatorNativeIsolated(t *testing.T, lost bool) {
	if os.Getenv("WEBMUX_ISOLATED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("requires explicit isolated native executable qualification")
	}
	binary, base := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(base) {
		t.Fatal("pin executable and private fixture root")
	}
	root, err := os.MkdirTemp(base, "controller-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	home, workspace := filepath.Join(root, "home"), filepath.Join(root, "workspace")
	for _, dir := range []string{home, workspace} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	coordinationGit(t, workspace, "init")
	coordinationGit(t, workspace, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "root")
	coordinationGit(t, workspace, "remote", "add", "origin", "https://example.test/team/native-controller.git")
	var target atomic.Value
	var reviews, workerCalls atomic.Int64
	release, requested := make(chan struct{}), make(chan struct{}, 1)
	var once sync.Once
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			http.Error(w, "fixture method", 405)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("fixture received unexpected credentials")
		}
		switch r.URL.Path {
		case "/v1/chat/completions":
			reviews.Add(1)
			id, _ := target.Load().(string)
			decision, _ := json.Marshal(evaluator.Decision{Summary: "The isolated task awaits its provider; preserve its original job.", Actions: []evaluator.Action{{Target: "codex:" + id, Intervention: "event_wait", Reason: "The native task is active while its deterministic provider is waiting."}}})
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(decision)}}}})
		case "/v1/responses":
			workerCalls.Add(1)
			select {
			case requested <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			item := map[string]any{"type": "message", "id": "fixture-controller-result", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "ISOLATED_CONTROLLER_DONE"}}}
			for _, event := range []any{map[string]any{"type": "response.output_item.done", "item": item}, map[string]any{"type": "response.completed", "response": map[string]any{"id": "controller-response", "usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0}}}} {
				raw, _ := json.Marshal(event)
				fmt.Fprintf(w, "data: %s\n\n", raw)
			}
		default:
			http.Error(w, "fixture route", 404)
		}
	}))
	defer func() { once.Do(func() { close(release) }); provider.Close() }()
	config := fmt.Sprintf("model = \"mock-model\"\nmodel_provider = \"fixture\"\napproval_policy = \"on-request\"\napprovals_reviewer = \"user\"\nsandbox_mode = \"read-only\"\n[model_providers.fixture]\nname = \"Isolated controller provider\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\n[analytics]\nenabled = false\n", provider.URL+"/v1")
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "native.sock")
	log, err := os.OpenFile(filepath.Join(root, "native.log"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(binary, "app-server", "--listen", "unix://"+socket)
	cmd.Dir, cmd.Stdout, cmd.Stderr = workspace, log, log
	for _, key := range []string{"PATH", "USER", "LOGNAME", "LANG", "TMPDIR"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+home, "CODEX_HOME="+home)
	if err = cmd.Start(); err != nil {
		t.Fatal("isolated daemon startup failed")
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	for deadline := time.Now().Add(15 * time.Second); ; {
		if info, e := os.Stat(socket); e == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("isolated socket deadline")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err = os.Chmod(socket, 0600); err != nil {
		t.Fatal(err)
	}
	producer := filepath.Join(root, "reservations.json")
	raw, _ := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: "isolated-controller", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}})
	if err = os.WriteFile(producer, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
	defer stop()
	client, err := native.DialForOwnerReviews(ctx, socket)
	if err != nil {
		t.Fatal("original job connection", err)
	}
	defer client.Close()
	catalog, err := native.NewAuthorizedCatalog(client, native.Enrollment{WebMuxOwner: "owner", NativeUID: uint32(os.Geteuid()), Reservations: []native.ReservationSource{{Path: producer, ApplicationID: "isolated-controller"}}})
	if err != nil {
		t.Fatal(err)
	}
	allow := func() error { return nil }
	thread, err := catalog.CreateIndependent(ctx, "owner", workspace, allow)
	if err != nil {
		t.Fatal("original thread creation", err)
	}
	_, err = catalog.QueueMessage(ctx, "owner", thread, "fixture-controller-original", "Disposable task: respond with the isolated controller marker.", allow)
	if err != nil {
		t.Fatal("original task start", err)
	}
	select {
	case <-requested:
	case <-ctx.Done():
		t.Fatal("worker did not reach provider")
	}
	// Codex 0.174.0 can return a creation response timestamp one second
	// different from its persisted metadata at a clock boundary. Production
	// enrollment selects fresh metadata, not the creation response. Do the same
	// without relaxing any native identity check or changing the original task.
	fresh, _, err := catalog.ReadThread(ctx, "owner", thread.ID, allow)
	if err != nil || fresh.ID != thread.ID || fresh.Cwd != workspace {
		t.Fatal("fresh original task selection", err)
	}
	thread = fresh
	originalTask, err := catalog.Task(ctx, "owner", thread, allow)
	if err != nil || originalTask.Turn == nil {
		t.Fatal("original native task identity", err)
	}
	target.Store(thread.ID)
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	uid := uint32(os.Geteuid())
	profile := codexRuntimeProfile{Version: 1, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: socket, AllowMessages: true, Reservations: []codexReservationProfile{{Path: producer, ApplicationID: "isolated-controller"}}}
	if err = s.store.WriteConfig("codex-runtime.yaml", profile); err != nil {
		t.Fatal(err)
	}
	admin := token(t, s, "owner")
	body, _ := json.Marshal(map[string]any{"session_id": "codex:" + thread.ID, "authority_server_id": "local"})
	requireStatus(t, request(h, "POST", "/api/coordinator/task-authorities", string(body), admin), 200)
	body, _ = json.Marshal(map[string]any{"provider": "openai-compatible", "base_url": provider.URL + "/v1", "model": "isolated-reviewer"})
	requireStatus(t, request(h, "PUT", "/api/evaluator/config", string(body), admin), 200)
	var lossy *isolatedLostACKCatalog
	if lost {
		s.commonCodex.mu.Lock()
		adapter, ok := s.commonCodex.catalog.(*codexCatalogAdapter)
		if ok {
			lossy = &isolatedLostACKCatalog{codexCatalogAdapter: adapter}
			s.commonCodex.catalog = lossy
		}
		s.commonCodex.mu.Unlock()
		if !ok {
			t.Fatal("actual enrolled adapter unavailable")
		}
	}
	engine, err := s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	engine.Tick(ctx)
	view := engine.View()
	var intent, ack string
	for _, entry := range view.Entries {
		if entry.Kind == "steering_intent" {
			intent = entry.Receipt
		}
		if entry.Kind == "steering_receipt" || lost && entry.Kind == "steering_uncertain" {
			ack = entry.Receipt
		}
	}
	if intent == "" || (!lost && !strings.Contains(ack, "acknowledged")) || (lost && !strings.Contains(ack, "uncertain")) || reviews.Load() != 1 {
		t.Fatal("actual controller acknowledgement missing", view, reviews.Load())
	}
	node, _ := s.coordinationNode()
	inventory, err := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Tasks) != 1 || ((inventory.Tasks[0].Pending != nil) != lost) || inventory.Tasks[0].Custodian.Session != "codex:"+thread.ID {
		t.Fatal("native custody", inventory, err)
	}
	original := inventory.Tasks[0]
	if lost {
		// Replace the reviewer connection with an unreachable provider. Receipt
		// reconciliation is deterministic and must not depend on an inference call.
		unavailable, _ := json.Marshal(map[string]any{"provider": "openai-compatible", "base_url": "http://127.0.0.1:1/v1", "model": "unavailable"})
		requireStatus(t, request(h, "PUT", "/api/evaluator/config", string(unavailable), admin), 200)
		once.Do(func() { close(release) })
		resolved := false
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			s.maintainNativeTaskReceipts(ctx)
			current, e := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
			if e != nil {
				t.Fatal(e)
			}
			if len(current.Tasks) == 1 && current.Tasks[0].Pending == nil {
				resolved = true
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !resolved || lossy.sends.Load() != 1 {
			t.Fatal("actual native readback failed or resent input", lossy.sends.Load())
		}
		visible := false
		for _, entry := range engine.View().Entries {
			if entry.Kind == "native_receipt" {
				visible = true
			}
		}
		if !visible || engine.View().Calls != 1 || reviews.Load() != 1 {
			t.Fatal("native receipt not visible independently of provider", engine.View())
		}
	}
	if !lost {
		s.operation.effects.RLock()
		repeated, err := s.steerNativeCoordinatorTask(ctx, "owner", thread.ID, evaluator.Interventions["event_wait"], intent)
		s.operation.effects.RUnlock()
		if err != nil || !strings.Contains(repeated, "no resend") {
			t.Fatal("actual controller retry", repeated, err)
		}
	}
	once.Do(func() { close(release) })
	snapshot, err := catalog.ReceiptContext(ctx, "owner", thread, allow)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Turn = originalTask.Turn
	if snapshot.Turn.ID == "" {
		t.Fatal("native turn identity missing")
	}
	text := "WebMux independent evaluator: " + evaluator.Interventions["event_wait"]
	found := false
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		page, e := catalog.SteeringReceipt(ctx, "owner", snapshot, intent, evaluatorDigest(text), "", allow)
		if e != nil {
			t.Fatal("independent native readback", e)
		}
		if page.Receipt.Outcome == "acknowledged" {
			found = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		t.Fatal("actual native input not independently read back")
	}
	inventory, err = s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Tasks) != 1 || inventory.Tasks[0].Custodian != original.Custodian || inventory.Tasks[0].ExecutionState != "observed; execution unconfirmed" {
		t.Fatal("acknowledgement changed original custody/completion", inventory, err)
	}
	if len(s.sessions.List("owner")) != 0 {
		t.Fatal("controller created a broker session")
	}
	t.Logf("actual Codex controller: model decisions=%d, one exact-turn input, native ACK/readback, no replay, original custody retained; worker provider calls=%d", reviews.Load(), workerCalls.Load())
}
