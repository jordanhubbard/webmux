//go:build linux

package handoffsource

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == workersupervisor.Helper {
		if workersupervisor.Run(context.Background(), os.Args[2:]) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestOfficialActiveSourceCheckpointStopAndLedgerRestart(t *testing.T) {
	runOfficialActiveSource(t, false)
}
func TestOfficialActiveSourceReconcilesAfterCaptureControllerRestart(t *testing.T) {
	runOfficialActiveSource(t, true)
}
func runOfficialActiveSource(t *testing.T, restartBeforeSeal bool) {
	if os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("explicit private official-native qualification")
	}
	binary, sum, base := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MANAGED_BINARY_SHA256"), os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(base) || len(sum) != 64 {
		t.Fatal("pin official executable and private fixture root")
	}
	root, err := os.MkdirTemp(base, "source-controller-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			os.RemoveAll(root)
		} else {
			t.Log("retained fixture", root)
		}
	})
	home, work, run, supervisor := filepath.Join(root, "home"), filepath.Join(root, "work"), filepath.Join(root, "run"), filepath.Join(root, "supervisor")
	for _, dir := range []string{home, work, run, supervisor} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	requested, shutdown := make(chan struct{}, 1), make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected fixture inference request")
			http.Error(w, "fixture", 400)
			return
		}
		select {
		case requested <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-shutdown:
		}
	}))
	t.Cleanup(func() { close(shutdown); provider.Close() })
	config := fmt.Sprintf(`model = "gpt-5.2"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "danger-full-access"
check_for_update_on_startup = false
[model_providers.fixture]
name = "No-inference supervised native qualification"
base_url = %q
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
[features]
goals = true
plugins = false
remote_plugin = false
enable_mcp_apps = false
[analytics]
enabled = false
`, provider.URL+"/v1")
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		out, e := exec.Command("git", append([]string{"-C", work}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatalf("fixture git %v: %v %s", args, e, out)
		}
	}
	git("init")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "root")
	git("remote", "add", "origin", "https://example.test/fixture/original.git")
	if err = os.WriteFile(filepath.Join(work, "unfinished.txt"), []byte("original progress and required validation remain unfinished\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reservations := filepath.Join(root, "reservations.json")
	raw, _ := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: "source-controller-fixture", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}})
	if err = os.WriteFile(reservations, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	worker, ticket, err := native.StartSupervisedManagedWorker(ctx, native.ManagedLaunch{Binary: binary, BinarySHA256: sum, AccountHome: home, NativeHome: home, Directory: work, RuntimeBase: run}, supervisor)
	if worker != nil {
		defer worker.Close()
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 8*time.Second)
		defer done()
		if worker != nil {
			exec.CommandContext(cleanup, "systemctl", "--user", "stop", worker.Peer().Domain.Unit).Run()
		}
		if ticket.ID != "" {
			exec.CommandContext(cleanup, "systemctl", "--user", "stop", "webmux-supervisor-"+ticket.ID+".service").Run()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := native.NewAuthorizedCatalog(worker.NativeClient(), native.Enrollment{WebMuxOwner: "owner", NativeUID: uint32(os.Geteuid()), Reservations: []native.ReservationSource{{Path: reservations, ApplicationID: "source-controller-fixture"}}})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := catalog.CreateIndependent(ctx, "owner", work, worker.Check)
	if err != nil {
		t.Fatal(err)
	}
	fixtureNativePausedGoal(t, ctx, strings.TrimPrefix(worker.RemoteArguments()[1], "unix://"), thread.ID)
	paused, err := catalog.Task(ctx, "owner", thread, worker.Check)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := catalog.ResumeGoal(ctx, "owner", paused, worker.Check)
	if err != nil || resumed.Outcome != "acknowledged" {
		t.Fatal(resumed, err)
	}
	select {
	case <-requested:
	case <-ctx.Done():
		t.Fatal("official native turn never reached deterministic local provider")
	}
	active, err := catalog.Task(ctx, "owner", thread, worker.Check)
	if err != nil || active.Goal.Status != "active" || active.Turn == nil || active.Turn.Status != "inProgress" {
		t.Fatal("native task not actively running", active, err)
	}
	node := strings.Repeat("a", 32)
	project, err := plane.InspectRepository(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	ledgerHome := filepath.Join(root, "ledger")
	ledger := plane.New(ledgerHome)
	defer func() { ledger.Close() }()
	if _, err = ledger.PinTaskAuthority(node, "owner", project.ID, node); err != nil {
		t.Fatal(err)
	}
	ref := plane.Ref{Node: node, Owner: "owner", Session: "codex:" + thread.ID, Incarnation: active.NativeInstance[:32]}
	proof := plane.NativeTaskInput{MemberInput: plane.MemberInput{Ref: ref, Active: true, ExecutionHost: node, Transport: "native-codex", Project: project}, Runtime: "codex", NativeSession: thread.ID, NativeTask: active.TaskID, NativeRevision: active.Revision, NativeIncarnation: active.NativeInstance}
	spec := plane.TaskSpec{Key: "original-running-job", Scope: "Retain original progress, scope and every required validation.", Original: ref, ExecutionHost: node, Transport: "native-codex", Runtime: "codex", NativeSession: thread.ID, NativeTask: active.TaskID, NativeRevision: active.Revision, NativeIncarnation: active.NativeInstance}
	registered, err := ledger.ExecuteNativeTask(node, "owner", proof, plane.TaskCommand{ID: "register-original-task", Action: "register", Project: project.ID, Spec: &spec})
	if err != nil {
		t.Fatal(err)
	}
	holder := plane.SteeringHolder{Node: node, Instance: "private-controller"}
	held, err := ledger.ExecuteNativeTask(node, "owner", proof, plane.TaskCommand{ID: "hold-original-task-lease", Action: "acquire", Project: project.ID, Task: registered.Task.ID, Revision: registered.Task.Revision, Holder: holder, Seconds: 120})
	if err != nil {
		t.Fatal(err)
	}
	peer := worker.Peer()
	claim := plane.ManagedExecution{Owner: "owner", Thread: thread.ID, ThreadCreated: thread.CreatedAt, NativeInstance: active.NativeInstance, Socket: strings.TrimPrefix(worker.RemoteArguments()[1], "unix://"), Directory: work, NativeHome: home, SupervisorID: ticket.ID, SupervisorDirectory: ticket.Directory, PID: peer.PID, StartTicks: peer.StartTicks, BinarySHA256: peer.BinarySHA256, Domain: peer.Domain}
	if err = ledger.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	command := plane.TaskCommand{ID: "begin-active-source-handoff", Action: "handoff", Project: project.ID, Task: held.Task.ID, Revision: held.Task.Revision, Holder: holder, Lease: held.Task.Lease.ID, Fence: held.Task.Fence}
	source := Source{Ledger: ledger, Node: node, Owner: "owner", Worker: worker, Catalog: catalog, Thread: thread, Assert: func() error {
		if restartBeforeSeal {
			if _, e := os.Stat(filepath.Join(supervisor, "capture.json")); e == nil {
				return plane.ErrUnauthorized
			}
		}
		return nil
	}}
	result, err := source.CaptureAndStop(ctx, command, "active-source-handoff", plane.Ref{Node: strings.Repeat("b", 32), Owner: "owner", Session: "codex:reserved-destination", Incarnation: strings.Repeat("c", 32)})
	if restartBeforeSeal {
		if err == nil {
			t.Fatal("controller did not stop at injected permission loss after capture")
		}
		retained, _, e := ledger.ManagedHandoffSource(node, "owner", held.Task.ID)
		if e != nil || retained.Handoff.State != "checkpoint-pending" || retained.Handoff.Stop != nil {
			t.Fatal("interrupted controller manufactured proof", retained, e)
		}
		client, e := workersupervisor.Open(ticket)
		if e != nil {
			t.Fatal(e)
		}
		state, e := client.State(ctx)
		client.Close()
		if e != nil || state.Phase != "frozen" {
			t.Fatal("source did not stay frozen across controller loss", state, e)
		}
		worker.Close()
		if e = ledger.Close(); e != nil {
			t.Fatal(e)
		}
		ledger = plane.New(ledgerHome)
		result, err = Reconcile(ctx, ledger, node, "owner", held.Task.ID, func() error { return nil })
	}
	if err != nil || result.Task.Status != "source-stopped" || result.Task.Task.ID != held.Task.ID || result.Task.Task.Custodian != held.Task.Custodian || !reflect.DeepEqual(result.Task.Task.Spec, held.Task.Spec) || result.Task.Task.Handoff.Stop == nil {
		t.Fatal("original source handoff", result, err)
	}
	if err = ledger.Close(); err != nil {
		t.Fatal(err)
	}
	ledger = plane.New(ledgerHome)
	again, err := Reconcile(ctx, ledger, node, "owner", held.Task.ID, func() error { return nil })
	if err != nil || !reflect.DeepEqual(again.Task.Task, result.Task.Task) || !reflect.DeepEqual(again.Capsule, result.Capsule) {
		t.Fatal("source controller restart", again, err)
	}
	store := filepath.Join(root, "imported")
	if err = os.Mkdir(store, 0700); err != nil {
		t.Fatal(err)
	}
	archive, err := os.Open(result.Capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	imported, err := checkpoint.Import(ctx, store, result.Capsule.Receipt, archive, checkpoint.Limits{}, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(imported.Workspace, "unfinished.txt"))
	if err != nil || !strings.Contains(string(content), "original progress") {
		t.Fatal("original workspace lost", err)
	}
	if err = ledger.ManagedExecutionWritable(claim); err == nil {
		t.Fatal("source input unfenced after stop")
	}
	t.Log("official active goal/turn paused and interrupted; exact original ledger fenced; dirty Git workspace, selected rollout and original goal/accounting captured; independent supervisor sealed/stopped; new ledger instance recovered identical task/capsule/custody; import preserved unfinished progress; no destination native continuation or production credentials")
}

func fixtureNativePausedGoal(t *testing.T, ctx context.Context, socket, thread string) {
	t.Helper()
	real, err := filepath.EvalSymlinks(socket)
	if err != nil {
		t.Fatal(err)
	}
	socket = real
	d := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	conn, response, err := d.DialContext(ctx, "ws://localhost/rpc", nil)
	if response != nil && response.Body != nil {
		response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetReadDeadline(deadline)
	conn.SetWriteDeadline(deadline)
	rpc := func(id int, method string, params any) {
		if e := conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); e != nil {
			t.Fatal(e)
		}
		for n := 0; n < 1000; n++ {
			var r map[string]json.RawMessage
			if e := conn.ReadJSON(&r); e != nil {
				t.Fatal(e)
			}
			if r["method"] != nil {
				continue
			}
			var rid int
			json.Unmarshal(r["id"], &rid)
			if rid != id || r["error"] != nil {
				t.Fatal("fixture native RPC", method, string(r["error"]))
			}
			return
		}
		t.Fatal("fixture notification limit")
	}
	rpc(1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "webmux_resume_fixture", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}})
	conn.WriteJSON(map[string]any{"method": "initialized"})
	rpc(2, "thread/goal/set", map[string]any{"threadId": thread, "objective": "Retain the exact paused controller goal and all required validation.", "tokenBudget": 10000, "status": "paused", "origin": "user"})
}
