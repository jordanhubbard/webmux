//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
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
)

// A disposable native daemon and local deterministic provider qualify the real
// exact-turn precondition and readback. No production session/socket/key is used.
func TestNativeTaskSteeringIsolatedExecutable(t *testing.T) {
	runNativeTaskIsolated(t, false)
}

func TestNativeGoalCompletionIsolatedExecutable(t *testing.T) {
	runNativeTaskIsolated(t, true)
}

func TestNativeManagedBackgroundIsolatedExecutable(t *testing.T) {
	runNativeTaskIsolated(t, true, true)
}

func runNativeTaskIsolated(t *testing.T, withGoal bool, background ...bool) {
	withBackground := len(background) > 0 && background[0]
	if os.Getenv("WEBMUX_ISOLATED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("requires explicit isolated native executable qualification")
	}
	binary := os.Getenv("WEBMUX_CODEX_BINARY")
	base := os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(base) {
		t.Fatal("pin native binary and owner-private fixture root")
	}
	if err := os.MkdirAll(base, 0700); err != nil || !protectedPath(base) {
		t.Fatal("invalid isolated fixture ancestry")
	}
	root, err := os.MkdirTemp(base, "task-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	home, workspace := filepath.Join(root, "home"), filepath.Join(root, "workspace")
	for _, p := range []string{home, workspace} {
		if err = os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	release := make(chan struct{})
	requested := make(chan struct{}, 1)
	var once sync.Once
	var calls atomic.Int64
	var resumeFixture atomic.Bool
	resumeRelease := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" {
			http.Error(w, "fixture route", 404)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("isolated task provider received credentials")
		}
		number := calls.Add(1)
		if withBackground && number == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			arguments, _ := json.Marshal(map[string]any{"cmd": "python3 -c 'import time; time.sleep(8)'", "yield_time_ms": 1000, "max_output_tokens": 128})
			item := map[string]any{"type": "function_call", "id": "fixture-background-call", "call_id": "fixture-background-call", "name": "exec_command", "namespace": "functions", "arguments": string(arguments)}
			for _, event := range []any{map[string]any{"type": "response.output_item.done", "item": item}, map[string]any{"type": "response.completed", "response": map[string]any{"id": "background-response", "usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0}}}} {
				raw, _ := json.Marshal(event)
				fmt.Fprintf(w, "data: %s\n\n", raw)
			}
			return
		}
		select {
		case requested <- struct{}{}:
		default:
		}
		if resumeFixture.Load() {
			select {
			case <-resumeRelease:
			case <-r.Context().Done():
			}
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		item := map[string]any{"type": "message", "id": "fixture-task-result", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "ISOLATED_TASK_DONE"}}}
		for _, event := range []any{map[string]any{"type": "response.output_item.done", "item": item}, map[string]any{"type": "response.completed", "response": map[string]any{"id": "task-response", "usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0}}}} {
			raw, _ := json.Marshal(event)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
	}))
	defer func() { once.Do(func() { close(release) }); close(resumeRelease); provider.Close() }()
	config := fmt.Sprintf("model = \"mock-model\"\nmodel_provider = \"fixture\"\napproval_policy = \"on-request\"\napprovals_reviewer = \"user\"\nsandbox_mode = \"read-only\"\n[model_providers.fixture]\nname = \"Isolated task provider\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\n[features]\ngoals = true\n[analytics]\nenabled = false\n", provider.URL+"/v1")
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
	cmd.Dir = workspace
	cmd.Stdout = log
	cmd.Stderr = log
	for _, key := range []string{"PATH", "USER", "LOGNAME", "LANG", "TMPDIR"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+home, "CODEX_HOME="+home)
	if err = cmd.Start(); err != nil {
		t.Fatal("isolated task daemon startup failed")
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if info, e := os.Stat(socket); e == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("isolated task socket startup deadline")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err = os.Chmod(socket, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), 45*time.Second)
	defer stop()
	client, err := DialForOwnerReviews(ctx, socket)
	if err != nil {
		t.Fatal("isolated task connection", err)
	}
	defer client.Close()
	source := producer(t, "isolated-task-fixture", []string{}, []string{})
	catalog, err := NewAuthorizedCatalog(client, Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{source}})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := catalog.CreateIndependent(ctx, "fixture-owner", workspace, allow)
	if err != nil {
		t.Fatal("isolated thread creation", err)
	}
	if withGoal {
		// Only the disposable fixture owner mutates this new thread's goal.
		// Production completion maintenance has no goal/set operation.
		setIsolatedFixtureGoal(t, ctx, socket, map[string]any{"threadId": thread.ID, "objective": "Disposable completion qualification only.", "status": "paused", "origin": "user"})
	}
	admission, err := catalog.QueueMessage(ctx, "fixture-owner", thread, "fixture-original", "Disposable native task; respond with the fixture marker.", allow)
	if err != nil {
		t.Fatal("isolated native task start", err)
	}
	select {
	case <-requested:
	case <-ctx.Done():
		t.Fatal("isolated provider was not reached")
	}
	// The independent reviewer has its own native connection. It must neither
	// take over nor resume the connection which created the original job.
	reviewerClient, err := DialForOwnerReviews(ctx, socket)
	if err != nil {
		t.Fatal("independent reviewer connection", err)
	}
	defer reviewerClient.Close()
	reviewer, err := NewAuthorizedCatalog(reviewerClient, Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{source}})
	if err != nil {
		t.Fatal(err)
	}
	task, err := reviewer.Task(ctx, "fixture-owner", thread, allow)
	if err != nil || task.Turn == nil || !withGoal && !task.CanSteer() || admission.StartedTurnID != "" && task.Turn.ID != admission.StartedTurnID {
		t.Fatal("isolated active task identity", err)
	}
	if withBackground {
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
			current, e := reviewer.Task(ctx, "fixture-owner", thread, allow)
			if e != nil {
				t.Fatal("background observation", e)
			}
			if current.Background.Status == "available" && current.Background.Count == 1 {
				task = current
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if task.Background.Status != "available" || task.Background.Count != 1 {
			t.Fatal("native managed command did not become visible", task.Background)
		}
	}
	if withGoal {
		if task.Goal == nil || task.Goal.Status != "paused" || task.CompletedGoal() {
			t.Fatal("paused native goal granted completion")
		}
		setIsolatedFixtureGoal(t, ctx, socket, map[string]any{"threadId": thread.ID, "status": "complete", "origin": "user"})
		current, e := reviewer.Task(ctx, "fixture-owner", thread, allow)
		if e != nil || (current.NativeStatus == "active" || current.Turn != nil && current.Turn.Status == "inProgress") && current.CompletedGoal() {
			t.Fatal("in-flight native task released execution", e)
		}
		once.Do(func() { close(release) })
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
			current, e = reviewer.Task(ctx, "fixture-owner", thread, allow)
			if e != nil {
				t.Fatal("isolated completion observation", e)
			}
			if current.CompletedGoal() {
				if current.TaskID != task.TaskID || current.Revision != task.Revision || current.NativeInstance != task.NativeInstance {
					t.Fatal("completed native task identity changed")
				}
				if withBackground {
					if current.Background.Status != "available" || current.Background.Count != 1 || current.CompletedManagedWork() {
						t.Fatal("completed native goal released a running managed command", current.Background)
					}
					for end := time.Now().Add(15 * time.Second); time.Now().Before(end); {
						current, e = reviewer.Task(ctx, "fixture-owner", thread, allow)
						if e != nil {
							t.Fatal("managed command exit observation", e)
						}
						if current.CompletedManagedWork() {
							t.Logf("actual managed background command blocked capacity after native goal completion, then exited; provider_calls=%d", calls.Load())
							return
						}
						time.Sleep(100 * time.Millisecond)
					}
					t.Fatal("owned bounded managed command did not finish")
				}
				t.Logf("actual native goal completion and idle turn verified; provider_calls=%d", calls.Load())
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("native goal did not reach verified completion and quiescence")
	}
	receipt, err := reviewer.SteerTask(ctx, "fixture-owner", task, "fixture-steering-one", "Keep the original disposable task scope and required validation.", allow)
	if err != nil || receipt.Outcome != "acknowledged" || receipt.TurnID != task.Turn.ID {
		t.Fatal("native exact-turn steering was not acknowledged", receipt.Outcome, err)
	}
	once.Do(func() { close(release) })
	found := false
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); {
		page, e := reviewer.SteeringReceipt(ctx, "fixture-owner", task, "fixture-steering-one", receipt.InputSHA256, "", allow)
		if e != nil {
			t.Fatal("isolated native steering readback", e)
		}
		if page.Receipt.Outcome == "acknowledged" {
			found = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		t.Fatal("native steering correlation was not independently read back")
	}
	// The original turn has ended: the stale snapshot must not start or queue work.
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		current, _, e := catalog.ReadThread(ctx, "fixture-owner", thread.ID, allow)
		if e != nil {
			t.Fatal(e)
		}
		if current.ObservedStatus() == "idle" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	stale, e := reviewer.SteerTask(ctx, "fixture-owner", task, "stale-steering", "Do not start another turn.", allow)
	if e == nil || stale.Outcome != "not_attempted" {
		t.Fatal("stale turn did not refuse before input", stale.Outcome, e)
	}
	if strings.Contains(stale.InputSHA256, "Do not") {
		t.Fatal("input text escaped digest")
	}

	// Qualify the real paused-goal lifecycle on the same disposable daemon. The
	// provider holds the resumed turn open, avoiding an artificial fast goal loop.
	resumeFixture.Store(true)
	for len(requested) > 0 {
		<-requested
	}
	// Create only this disposable goal through the fixture owner's transport.
	// The production client deliberately refuses creating/replacing goal scope.
	setIsolatedFixtureGoal(t, ctx, socket, map[string]any{"threadId": thread.ID, "objective": "Preserve this disposable paused goal and its original budget.", "tokenBudget": 10000, "status": "paused", "origin": "user"})
	paused, err := reviewer.Task(ctx, "fixture-owner", thread, allow)
	if err != nil || !paused.CanResumeGoal() {
		t.Fatal("native paused-goal evidence", err, paused.Status, paused.NativeStatus)
	}
	resumed, err := reviewer.ResumeGoal(ctx, "fixture-owner", paused, allow)
	if err != nil || resumed.Outcome != "acknowledged" {
		t.Fatal("native paused goal resume", resumed, err)
	}
	select {
	case <-requested:
	case <-ctx.Done():
		t.Fatal("resumed goal did not reach its provider")
	}
	readClient, err := DialForOwnerReviews(ctx, socket)
	if err != nil {
		t.Fatal(err)
	}
	defer readClient.Close()
	readCatalog, err := NewAuthorizedCatalog(readClient, Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{source}})
	if err != nil {
		t.Fatal(err)
	}
	observed, err := readCatalog.GoalResumeReadback(ctx, "fixture-owner", thread, resumed.Intent, allow)
	if err != nil || observed.Outcome != "postcondition_observed" {
		t.Fatal("independent goal resume readback", observed, err)
	}
	staleResume, err := reviewer.ResumeGoal(ctx, "fixture-owner", paused, allow)
	if !errors.Is(err, ErrNotDispatched) || staleResume.Outcome != "not_attempted" {
		t.Fatal("stale paused-goal intent was not refused", staleResume, err)
	}
	t.Log("actual status-only native goal resume started work; independent owner connection verified unchanged goal and budget; stale resume refused")
	t.Logf("actual native exact-turn ACK and independent transcript receipt verified; stale task refused, original turn=%s, provider_calls=%d", task.Turn.ID, calls.Load())
}

// A raw disposable-owner connection provides explicit fixture user input.
// Keep this in _test.go: production clients must continue refusing goal/set.
func setIsolatedFixtureGoal(t *testing.T, ctx context.Context, socket string, params map[string]any) {
	t.Helper()
	client, err := Dial(ctx, socket)
	if err != nil {
		t.Fatal("isolated fixture owner connection", err)
	}
	defer client.Close()
	deadline := time.Now().Add(5 * time.Second)
	client.conn.SetWriteDeadline(deadline)
	client.conn.SetReadDeadline(deadline)
	if err = client.conn.WriteJSON(map[string]any{"id": 900, "method": "thread/goal/set", "params": params}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 100; n++ {
		var reply struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err = client.conn.ReadJSON(&reply); err != nil {
			t.Fatal("isolated fixture goal response", err)
		}
		if reply.ID == nil && reply.Method != "" {
			continue
		}
		if reply.ID == nil || *reply.ID != 900 || len(reply.Error) != 0 || len(reply.Result) == 0 {
			t.Fatalf("isolated owner goal mutation refused: %s", reply.Error)
		}
		return
	}
	t.Fatal("isolated fixture goal notification limit")
}
