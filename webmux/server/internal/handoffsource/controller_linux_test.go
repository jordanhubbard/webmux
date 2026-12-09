//go:build linux

package handoffsource

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gorilla/websocket"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/handoffdestination"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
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
func TestOfficialSourceCheckpointPreparesPausedDestination(t *testing.T) {
	runOfficialActiveSource(t, false, true)
}
func TestOfficialContinuationResultClosesOriginalTask(t *testing.T) {
	runOfficialActiveSource(t, false, true, true)
}
func TestOfficialContinuationUsesDurableDestinationJournal(t *testing.T) {
	runOfficialActiveSource(t, false, true, true, true)
}
func TestOfficialDestinationControllerReconcilesWithoutNativeReplay(t *testing.T) {
	runOfficialActiveSource(t, false, true, true, true, true)
}

var errDiscardControllerReport = errors.New("fixture discarded destination running report")

type fixtureHandoffAuthority struct {
	ledger  func() *plane.Service
	node    string
	discard *atomic.Bool
}

func (a fixtureHandoffAuthority) Ready(_ context.Context, r plane.DestinationHandoff) (plane.CoordinatorTask, error) {
	task, err := a.ledger().NativeHandoffTask(a.node, r.Owner, r.Source.ID)
	if err != nil {
		return task, err
	}
	if task.Handoff.State != "source-stopped" {
		if task.Handoff.Continuation != nil && task.Handoff.Continuation.Digest() == r.Continuation.Digest() {
			return task, nil
		}
		return task, plane.ErrTaskConflict
	}
	out, err := a.ledger().RecordHandoffDestinationReady(a.node, r.Owner, plane.HandoffDestinationReady{Request: "controller-ready-original", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Fence, Destination: task.Handoff.Destination, Checkpoint: task.Handoff.Checkpoint, SourceAccounting: task.Handoff.GoalAccounting, Continuation: *r.Continuation})
	return out.Task, err
}
func (a fixtureHandoffAuthority) Authorize(_ context.Context, r plane.DestinationHandoff) (plane.CoordinatorTask, error) {
	task, err := a.ledger().NativeHandoffTask(a.node, r.Owner, r.Source.ID)
	if err != nil {
		return task, err
	}
	if task.Handoff.State != "destination-ready" {
		if task.Handoff.Continuation != nil && task.Handoff.Continuation.Digest() == r.Continuation.Digest() {
			return task, nil
		}
		return task, plane.ErrTaskConflict
	}
	out, err := a.ledger().AuthorizeHandoffDestinationStart(a.node, r.Owner, plane.HandoffDestinationCommand{Request: "controller-authorize-original", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Fence, Continuation: r.Continuation.Digest()})
	return out.Task, err
}
func (a fixtureHandoffAuthority) Running(_ context.Context, r plane.DestinationHandoff) (plane.CoordinatorTask, error) {
	if a.discard.Load() {
		return plane.CoordinatorTask{}, errDiscardControllerReport
	}
	task, err := a.ledger().NativeHandoffTask(a.node, r.Owner, r.Source.ID)
	if err != nil {
		return task, err
	}
	if task.Handoff.State == "destination-running" {
		return task, nil
	}
	out, err := a.ledger().RecordHandoffDestinationStarted(a.node, r.Owner, plane.HandoffDestinationStarted{HandoffDestinationCommand: plane.HandoffDestinationCommand{Request: "controller-observe-original", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Fence, Continuation: r.Continuation.Digest()}, Outcome: "postcondition_observed", Intent: r.Continuation.Goal})
	return out.Task, err
}

func runOfficialActiveSource(t *testing.T, restartBeforeSeal bool, destination ...bool) {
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
	var destinationPhase, destinationAuthorized, warmupDone, destinationHistorySeen atomic.Bool
	var completionStep atomic.Int64
	completeAllowed := make(chan struct{})
	withCompletion := len(destination) > 1 && destination[1]
	withJournal := len(destination) > 2 && destination[2]
	withController := len(destination) > 3 && destination[3]
	withDestination := len(destination) > 0 && destination[0]
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if destinationPhase.Load() && !destinationAuthorized.Load() {
			t.Error("destination inference arrived before custody/start authorization")
		}
		if r.Method != "POST" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected fixture inference request")
			http.Error(w, "fixture", 400)
			return
		}
		body, e := io.ReadAll(io.LimitReader(r.Body, (8<<20)+1))
		if e != nil || len(body) > 8<<20 {
			t.Error("oversize fixture model request")
			http.Error(w, "fixture", 400)
			return
		}
		if destinationPhase.Load() {
			if !strings.Contains(string(body), "Source partial progress W1049") {
				t.Error("destination request lost source assistant history")
			} else {
				destinationHistorySeen.Store(true)
			}
		}
		if withDestination && !warmupDone.Swap(true) {
			w.Header().Set("Content-Type", "text/event-stream")
			events := []map[string]any{
				{"type": "response.created", "response": map[string]any{"id": "source-partial-progress"}},
				{"type": "response.output_item.done", "item": map[string]any{"type": "message", "id": "source-partial-message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "Source partial progress W1049; original required validation remains unfinished."}}}},
				{"type": "response.completed", "response": map[string]any{"id": "source-partial-progress", "usage": map[string]int{"input_tokens": 17, "output_tokens": 5, "total_tokens": 22}}},
			}
			for _, event := range events {
				raw, _ := json.Marshal(event)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
			}
			return
		}
		select {
		case requested <- struct{}{}:
		default:
		}
		if withCompletion && destinationPhase.Load() {
			select {
			case <-completeAllowed:
			case <-r.Context().Done():
				return
			case <-shutdown:
				return
			}
			serveCompletionResponse(t, w, body, completionStep.Add(1))
			return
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
	objective := "Retain the exact paused controller goal and all required validation."
	if withCompletion {
		objective = "Continue this original task after handoff. Preserve unfinished.txt unchanged. Write result.txt containing original scope W1049 satisfied followed by a newline, run the required Python validation of both files, then mark the original goal complete."
	}
	fixtureNativePausedGoal(t, ctx, strings.TrimPrefix(worker.RemoteArguments()[1], "unix://"), thread.ID, objective)
	paused, err := catalog.Task(ctx, "owner", thread, worker.Check)
	if err != nil {
		current, revision, readErr := catalog.ReadThread(ctx, "owner", thread.ID, worker.Check)
		t.Fatalf("initial task: %v; original=%+v; current=%+v revision=%s read=%v worker=%v", err, thread, current, revision, readErr, worker.Check())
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
	if withDestination && active.Goal.TokensUsed <= 0 {
		t.Fatal("source usage was not accrued before checkpoint", active.Goal)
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
	var validationPolicy handoffresult.Policy
	if withCompletion {
		binary, _ := os.ReadFile("/usr/bin/python3")
		pythonHash := sha256.Sum256(binary)
		validationPolicy = handoffresult.Policy{Contract: handoffresult.PolicyContract, Scope: active.Revision, Seconds: 10, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/python3", "-c", "from pathlib import Path; assert Path('result.txt').read_text() == 'original scope W1049 satisfied\\n'; assert Path('unfinished.txt').read_text() == 'original progress and required validation remain unfinished\\n'; print('required original validation passed')"}, BinarySHA256: hex.EncodeToString(pythonHash[:])}}}
	}
	source := Source{Ledger: ledger, Node: node, Owner: "owner", Worker: worker, Catalog: catalog, Thread: thread, Assert: func() error {
		if restartBeforeSeal {
			if _, e := os.Stat(filepath.Join(supervisor, "capture.json")); e == nil {
				return plane.ErrUnauthorized
			}
		}
		return nil
	}}
	if withCompletion {
		source.AcceptancePolicy = validationPolicy.Digest()
	}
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
	var destinationLedger *plane.Service
	var destinationRecord plane.DestinationHandoff
	var destinationClaim plane.ManagedExecution
	destinationLedgerHome := filepath.Join(root, "destination-ledger")
	destinationNode := strings.Repeat("b", 32)
	destHome, destRun, destSupervisor := filepath.Join(root, "destination-home"), filepath.Join(root, "destination-run"), filepath.Join(root, "destination-supervisor")
	if withJournal {
		destinationLedger = plane.New(destinationLedgerHome)
		t.Cleanup(func() { _ = destinationLedger.Close() })
		if _, err = destinationLedger.PinTaskAuthority(destinationNode, "owner", project.ID, node); err != nil {
			t.Fatal(err)
		}
		destinationRecord, err = destinationLedger.ReserveHandoffDestination(destinationNode, "owner", result.Task.Task, result.Capsule.Receipt, plane.DestinationLaunch{Binary: binary, BinarySHA256: sum, AccountHome: destHome, NativeHome: destHome, RuntimeBase: destRun, SupervisorDirectory: destSupervisor, ImportStore: store})
		if err != nil {
			t.Fatal("reserve before history import", err)
		}
		if !withController {
			var once bool
			destinationRecord, once, err = destinationLedger.BeginDestinationPreparation(destinationNode, "owner", destinationRecord.ID, destinationRecord.Revision)
			if err != nil || !once {
				t.Fatal("native preparation once permit", err)
			}
		}
	}
	if withJournal {
		exported, file, e := OpenExport(ctx, ledger, node, "owner", held.Task.ID, func() error { return nil })
		if e != nil || exported.Checkpoint != result.Capsule.Receipt || !exported.Valid(node, "owner", destinationNode, "owner") {
			t.Fatal("read-only retained source export", e)
		}
		hash := sha256.New()
		_, e = io.Copy(hash, file)
		file.Close()
		if e != nil || hex.EncodeToString(hash.Sum(nil)) != result.Capsule.Receipt.SHA256 {
			t.Fatal("export changed sealed source bytes", e)
		}
		if _, file, e := OpenExport(ctx, ledger, node, "owner", held.Task.ID, func() error { return plane.ErrUnauthorized }); e == nil {
			file.Close()
			t.Fatal("revoked source export exposed archive")
		}
		t.Log("read-only source export selected the exact sealed capsule and verified original source-stop ledger; source bytes matched; revoked export refused before disclosure")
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
	var discardController atomic.Bool
	discardController.Store(true)
	enrollDestination := native.Enrollment{WebMuxOwner: "owner", NativeUID: uint32(os.Geteuid()), Reservations: []native.ReservationSource{{Path: reservations, ApplicationID: "source-controller-fixture"}}}
	controller := func() handoffdestination.Controller {
		return handoffdestination.Controller{Ledger: destinationLedger, Node: destinationNode, Owner: "owner", Enrollment: enrollDestination, Assert: func() error { return nil }, Import: func(ctx context.Context, r plane.DestinationHandoff) (checkpoint.Imported, error) {
			return checkpoint.VerifyImported(ctx, r.Launch.ImportStore, r.Checkpoint, checkpoint.Limits{}, func() error { return nil })
		}, Source: fixtureHandoffAuthority{ledger: func() *plane.Service { return ledger }, node: node, discard: &discardController}}
	}
	if len(destination) > 0 && destination[0] {
		destinationPhase.Store(true)
		for _, dir := range []string{destHome, destRun, destSupervisor} {
			if e := os.Mkdir(dir, 0700); e != nil {
				t.Fatal(e)
			}
		}
		if e := os.WriteFile(filepath.Join(destHome, "config.toml"), []byte(config), 0600); e != nil {
			t.Fatal(e)
		}
		var dest *native.ManagedWorker
		var destTicket workersupervisor.Ticket
		var controlled *handoffdestination.Handle
		var e error
		if withController {
			controlled, e = controller().Prepare(ctx, destinationRecord.ID)
			if e == nil {
				dest = controlled.Worker
				destTicket = dest.Supervision()
				destinationRecord = controlled.Record
			}
		} else {
			dest, destTicket, e = native.StartSupervisedManagedWorker(ctx, native.ManagedLaunch{Binary: binary, BinarySHA256: sum, AccountHome: destHome, NativeHome: destHome, Directory: imported.Workspace, RuntimeBase: destRun}, destSupervisor)
		}
		if dest != nil {
			defer dest.Close()
		}
		t.Cleanup(func() {
			cleanup, done := context.WithTimeout(context.Background(), 8*time.Second)
			defer done()
			if dest != nil {
				exec.CommandContext(cleanup, "systemctl", "--user", "stop", dest.Peer().Domain.Unit).Run()
			}
			if destTicket.ID != "" {
				exec.CommandContext(cleanup, "systemctl", "--user", "stop", "webmux-supervisor-"+destTicket.ID+".service").Run()
			}
		})
		if e != nil {
			t.Fatal("destination native launch", e)
		}
		enroll := native.Enrollment{WebMuxOwner: "owner", NativeUID: uint32(os.Geteuid()), Reservations: []native.ReservationSource{{Path: reservations, ApplicationID: "source-controller-fixture"}}}
		target, e := native.NewAuthorizedCatalog(dest.NativeClient(), enroll)
		if e != nil {
			t.Fatal(e)
		}
		stopProof := func() error {
			task, _, err := ledger.ManagedHandoffSource(node, "owner", held.Task.ID)
			if err != nil || task.Handoff.State != "source-stopped" || task.Handoff.Stop == nil || task.Handoff.Checkpoint != result.Capsule.Receipt.SHA256 {
				return plane.ErrTaskConflict
			}
			return dest.Check()
		}
		var prepared native.CheckpointContinuationReceipt
		if withController {
			prepared = native.CheckpointContinuationReceipt{Outcome: "prepared", Snapshot: controlled.Snapshot, Accounting: controlled.Accounting}
		} else {
			prepared, e = target.PrepareCheckpointContinuation(ctx, "owner", store, result.Capsule.Receipt, stopProof)
		}
		if e != nil || prepared.Outcome != "prepared" || !prepared.Snapshot.CanResumeGoal() || prepared.Snapshot.ThreadID != thread.ID || prepared.Snapshot.NativeInstance == active.NativeInstance || prepared.Snapshot.Thread.Cwd != imported.Workspace || prepared.Accounting.Generation != 1 || prepared.Accounting.Original.Objective != active.Goal.Objective || prepared.Accounting.PriorTokens < active.Goal.TokensUsed || prepared.Accounting.PreviousCheckpoint != result.Capsule.Receipt.SHA256 {
			t.Fatal("destination continuation not prepared", prepared, e)
		}
		select {
		case <-requested:
			t.Fatal("destination started inference before custody/start permission")
		default:
		}
		if _, e = target.PrepareCheckpointContinuation(ctx, "owner", store, result.Capsule.Receipt, stopProof); e == nil {
			t.Fatal("continuation preparation replayed")
		}
		if withController {
			recovered, e := controller().Prepare(ctx, destinationRecord.ID)
			if e != nil || recovered.Record.Revision != destinationRecord.Revision || recovered.Snapshot.NativeInstance != prepared.Snapshot.NativeInstance {
				t.Fatal("controller preparation reply recovery", e)
			}
			recovered.Close()
		}
		retainedPeer, retainedSocket := dest.Peer(), strings.TrimPrefix(dest.RemoteArguments()[1], "unix://")
		dest.Close()
		dest, e = native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: retainedPeer, Socket: retainedSocket, NativeHome: destHome, Supervisor: destTicket})
		if e != nil {
			t.Fatal(e)
		}
		defer dest.Close()
		target, e = native.NewAuthorizedCatalog(dest.NativeClient(), enroll)
		if e != nil {
			t.Fatal(e)
		}
		observed, e := target.CheckpointContinuationReadback(ctx, "owner", store, result.Capsule.Receipt, stopProof)
		if e != nil || observed.Outcome != "postcondition_observed" || observed.Snapshot.NativeInstance != prepared.Snapshot.NativeInstance || !reflect.DeepEqual(observed.Accounting, prepared.Accounting) {
			t.Fatal("destination observer restart changed continuation", observed, e)
		}
		select {
		case <-requested:
			t.Fatal("readback started inference")
		default:
		}
		original, e := ledger.NativeHandoffTask(node, "owner", held.Task.ID)
		if e != nil {
			t.Fatal(e)
		}
		intent := observed.Snapshot.GoalResumeIntent()
		nativeGoal := plane.GoalResumeIntent{PausedTurnID: intent.PausedTurnID, ThreadID: intent.ThreadID, GoalID: intent.GoalID, Revision: intent.Revision, NativeInstance: intent.NativeInstance, ObjectiveSHA256: intent.ObjectiveSHA256, TokenBudget: intent.TokenBudget}
		accountingRaw, _ := json.Marshal(observed.Accounting)
		accountingSHA := sha256.Sum256(accountingRaw)
		continuation := plane.HandoffContinuation{PriorTokens: observed.Accounting.PriorTokens, PriorSeconds: observed.Accounting.PriorSeconds, OriginalBudget: observed.Accounting.Original.Budget, Ref: plane.Ref{Node: original.Handoff.Destination.Node, Owner: "owner", Session: "codex:" + thread.ID, Incarnation: observed.Snapshot.NativeInstance[:32]}, Domain: dest.Peer().Domain, Goal: nativeGoal, Generation: observed.Accounting.Generation, Accounting: hex.EncodeToString(accountingSHA[:])}
		if withJournal {
			peer := dest.Peer()
			destinationClaim = plane.ManagedExecution{Owner: "owner", Thread: thread.ID, ThreadCreated: observed.Snapshot.Thread.CreatedAt, NativeInstance: observed.Snapshot.NativeInstance, Socket: retainedSocket, Directory: observed.Snapshot.Thread.Cwd, NativeHome: destHome, SupervisorID: destTicket.ID, SupervisorDirectory: destTicket.Directory, PID: peer.PID, StartTicks: peer.StartTicks, BinarySHA256: peer.BinarySHA256, Domain: peer.Domain}
			destinationRecord, e = destinationLedger.RecordDestinationPrepared(destinationNode, "owner", destinationRecord.ID, destinationRecord.Revision, destinationClaim, continuation)
			if e != nil || destinationRecord.Published() || destinationLedger.ManagedExecutionWritable(destinationClaim) == nil {
				t.Fatal("prepared destination exposed ordinary input", e)
			}
		}
		ready, e := ledger.RecordHandoffDestinationReady(node, "owner", plane.HandoffDestinationReady{Request: "actual-native-destination-ready", Task: original.ID, ID: original.Handoff.ID, Revision: original.Revision, Fence: original.Fence, Destination: original.Handoff.Destination, Checkpoint: original.Handoff.Checkpoint, SourceAccounting: original.Handoff.GoalAccounting, Continuation: continuation})
		if e != nil || ready.Task.Custodian != original.Custodian {
			t.Fatal("readiness changed custody", ready, e)
		}
		startCommand := plane.HandoffDestinationCommand{Request: "actual-native-destination-start", Task: original.ID, ID: original.Handoff.ID, Revision: ready.Task.Revision, Fence: ready.Task.Fence, Continuation: continuation.Digest()}
		permit, e := ledger.AuthorizeHandoffDestinationStart(node, "owner", startCommand)
		if e != nil || permit.Status != "start-once" || permit.Task.Custodian != continuation.Ref {
			t.Fatal("destination start permit", permit, e)
		}
		if withJournal && !withController {
			var once bool
			destinationRecord, once, e = destinationLedger.RetainDestinationStart(destinationNode, "owner", destinationRecord.ID, destinationRecord.Revision, permit.Task)
			if e != nil || !once {
				t.Fatal("retain native start before send", e)
			}
		}
		destinationAuthorized.Store(true)
		startGuard := func() error {
			state, e := ledger.NativeHandoffTask(node, "owner", original.ID)
			if e != nil || state.Handoff.State != "destination-start-pending" || state.Handoff.Continuation == nil || state.Handoff.Continuation.Digest() != continuation.Digest() || state.Custodian != continuation.Ref || state.Handoff.Stop == nil {
				return plane.ErrTaskConflict
			}
			return dest.Check()
		}
		if withController {
			_, e = controller().Start(ctx, destinationRecord.ID)
			if !errors.Is(e, errDiscardControllerReport) {
				t.Fatal("controller did not retain uncertain running report", e)
			}
			destinationRecord, e = destinationLedger.DestinationHandoff("owner", destinationRecord.ID)
			if e != nil || destinationRecord.State != "start-pending" {
				t.Fatal("controller uncertain start lost", e)
			}
		} else {
			activated, e := target.ResumeGoal(ctx, "owner", observed.Snapshot, startGuard)
			if e != nil || activated.Outcome != "acknowledged" {
				t.Fatal("authorized destination activation", activated, e)
			}
		}
		select {
		case <-requested:
		case <-ctx.Done():
			t.Fatal("destination did not continue original goal")
		}
		if !destinationHistorySeen.Load() {
			t.Fatal("destination did not consume original partial history")
		}
		if continuation.PriorTokens <= 0 || continuation.Goal.TokenBudget == nil || *continuation.Goal.TokenBudget >= *continuation.OriginalBudget {
			t.Fatal("source usage did not reduce original budget", continuation)
		}
		// Discard the native acknowledgement before recording it, then replace
		// both controller ledger and destination observer. Only read back this one
		// admitted start; neither native preparation nor activation is replayed.
		if e = ledger.Close(); e != nil {
			t.Fatal(e)
		}
		ledger = plane.New(ledgerHome)
		retainedStart, e := ledger.AuthorizeHandoffDestinationStart(node, "owner", startCommand)
		if e != nil || retainedStart.Status != "handoff-retained" || retainedStart.Task.Handoff.State != "destination-start-pending" {
			t.Fatal("start replay minted permission", retainedStart, e)
		}
		if withJournal {
			if e = destinationLedger.Close(); e != nil {
				t.Fatal(e)
			}
			destinationLedger = plane.New(destinationLedgerHome)
			var once bool
			destinationRecord, once, e = destinationLedger.RetainDestinationStart(destinationNode, "owner", destinationRecord.ID, destinationRecord.Revision, permit.Task)
			if e != nil || once || destinationLedger.ManagedExecutionWritable(destinationClaim) == nil {
				t.Fatal("destination restart replayed permit or removed fence", e)
			}
		}
		dest.Close()
		dest, e = native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: retainedPeer, Socket: retainedSocket, NativeHome: destHome, Supervisor: destTicket})
		if e != nil {
			t.Fatal(e)
		}
		defer dest.Close()
		target, e = native.NewAuthorizedCatalog(dest.NativeClient(), enroll)
		if e != nil {
			t.Fatal(e)
		}
		confirmed, e := target.GoalResumeReadback(ctx, "owner", observed.Snapshot.Thread, intent, startGuard)
		if e != nil || confirmed.Outcome != "postcondition_observed" {
			t.Fatal("lost native start acknowledgement did not reconcile", confirmed, e)
		}
		select {
		case <-requested:
			t.Fatal("start reconciliation repeated inference")
		default:
		}
		var running plane.TaskResult
		if withController {
			discardController.Store(false)
			recovered, err := controller().Start(ctx, destinationRecord.ID)
			if err != nil {
				t.Fatal("controller readonly start recovery", err)
			}
			if !reflect.DeepEqual(recovered.Accounting, observed.Accounting) {
				t.Fatal("controller lost prepared accounting across restart")
			}
			observed.Accounting = recovered.Accounting
			destinationRecord = recovered.Record
			recovered.Close()
			running = plane.TaskResult{Status: "destination-running", Task: destinationRecord.Source}
		} else {
			running, e = ledger.RecordHandoffDestinationStarted(node, "owner", plane.HandoffDestinationStarted{HandoffDestinationCommand: plane.HandoffDestinationCommand{Request: "actual-native-destination-started", Task: original.ID, ID: original.Handoff.ID, Revision: permit.Task.Revision, Fence: permit.Task.Fence, Continuation: continuation.Digest()}, Outcome: confirmed.Outcome, Intent: nativeGoal})
		}
		if e != nil || running.Task.ID != held.Task.ID || !reflect.DeepEqual(running.Task.Spec, held.Task.Spec) || running.Task.Handoff.State != "destination-running" {
			t.Fatal("continuation replaced original task", running, e)
		}
		if withJournal {
			destinationRecord, e = destinationLedger.ObserveDestinationAuthority(destinationNode, "owner", destinationRecord.ID, destinationRecord.Revision, running.Task)
			if e != nil || !destinationRecord.Published() || destinationLedger.ManagedExecutionWritable(destinationClaim) != nil {
				t.Fatal("authoritative running state did not publish owned native input", e)
			}
			spec := original.Spec
			spec.Original = continuation.Ref
			spec.NativeIncarnation = continuation.Goal.NativeInstance
			spec.NativeTask = continuation.Goal.GoalID
			spec.NativeRevision = continuation.Goal.Revision
			alias, _, e := destinationLedger.NativeTaskRecord(destinationNode, "owner", project.ID, spec, "")
			if e != nil || alias.ID != original.ID || alias.Authority != node || !reflect.DeepEqual(alias.Spec, original.Spec) {
				t.Fatal("actual continuation lost original task authority", e)
			}
		}
		if withJournal {
			exported, file, e := OpenExport(ctx, ledger, node, "owner", held.Task.ID, func() error { return nil })
			if e != nil || exported.Task.Handoff.State != "destination-running" {
				t.Fatal("source export failed after custody transfer", e)
			}
			file.Close()
		}
		sourceSupervisor, e := workersupervisor.Open(ticket)
		if e != nil {
			t.Fatal(e)
		}
		sourceState, e := sourceSupervisor.State(ctx)
		sourceSupervisor.Close()
		if e != nil || sourceState.Phase != "stopped" || sourceState.Receipt == nil {
			t.Fatal("source not independently stopped during destination execution", sourceState, e)
		}
		if withCompletion {
			close(completeAllowed)
			permission := func() error {
				state, e := ledger.NativeHandoffTask(node, "owner", original.ID)
				if e != nil || state.Handoff.Continuation == nil || state.Handoff.Continuation.Digest() != continuation.Digest() || state.Custodian != continuation.Ref || (state.Handoff.State != "destination-running" && state.Handoff.State != "result-ready" && state.Handoff.State != "complete") {
					return plane.ErrTaskConflict
				}
				return nil
			}
			timer := time.NewTicker(20 * time.Millisecond)
			defer timer.Stop()
			for {
				completed, e := target.Task(ctx, "owner", observed.Snapshot.Thread, permission)
				if e != nil {
					t.Fatal("native completion observation", e)
				}
				if completed.CompletedManagedWork() {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("official native goal never completed", completed)
				case <-timer.C:
				}
			}
			if withController {
				recovered, e := controller().Observe(ctx, destinationRecord.ID)
				if e != nil || !recovered.Snapshot.CompletedManagedWork() || !reflect.DeepEqual(recovered.Accounting, observed.Accounting) {
					t.Fatal("completed live workspace prevented accounting recovery", e)
				}
				observed.Accounting = recovered.Accounting
				recovered.Close()
				t.Log("receiver controller performed fresh preparation; recovered paused admission without replay; retained start before native activation; discarded running report across ledger restart; readback resumed no new inference; recovered pinned accounting after actual workspace mutation")
			}

			if withController {
				sealed, e := controller().Finalize(ctx, destinationRecord.ID)
				if e != nil || sealed.State != "result-sealed" || sealed.Final == nil || sealed.Published() || destinationLedger.ManagedExecutionWritable(destinationClaim) == nil {
					t.Fatal("controller finalization did not seal/fence", e)
				}
				destinationRecord = sealed
				if e = destinationLedger.Close(); e != nil {
					t.Fatal(e)
				}
				destinationLedger = plane.New(destinationLedgerHome)
				again, e := controller().Finalize(ctx, sealed.ID)
				if e != nil || !reflect.DeepEqual(again, sealed) {
					t.Fatal("finalization replay", e)
				}
				exported, file, e := handoffresult.OpenExport(ctx, again, permission)
				if e != nil {
					t.Fatal("read-only final result export", e)
				}
				file.Close()
				resultStore, validationRun := filepath.Join(root, "controller-result-import"), filepath.Join(root, "controller-validation")
				for _, dir := range []string{resultStore, validationRun} {
					if e = os.Mkdir(dir, 0700); e != nil {
						t.Fatal(e)
					}
				}
				stopBeforeAcceptance := true
				fetches, imports := 0, 0
				acceptor := func() handoffresult.Acceptor {
					return handoffresult.Acceptor{Ledger: ledger, Node: node, Owner: "owner", Policy: validationPolicy, Run: validationRun, Assert: func() error {
						if e := permission(); e != nil {
							return e
						}
						if _, e := os.Stat(filepath.Join(validationRun, "validation.json")); e == nil && stopBeforeAcceptance {
							return plane.ErrUnauthorized
						}
						return nil
					}, Fetch: func(context.Context, plane.CoordinatorTask) (plane.HandoffFinalSnapshot, error) {
						fetches++
						return exported, nil
					},
						Import: func(ctx context.Context, task plane.CoordinatorTask, final plane.HandoffFinalSnapshot) (checkpoint.Imported, error) {
							imports++
							_, file, e := handoffresult.OpenExport(ctx, again, permission)
							if e != nil {
								return checkpoint.Imported{}, e
							}
							defer file.Close()
							return checkpoint.Import(ctx, resultStore, final.Capsule, file, checkpoint.Limits{}, permission)
						}}
				}
				if _, e = acceptor().Accept(ctx, original.ID); e == nil {
					t.Fatal("simulated lost acceptance did not interrupt")
				}
				pending, e := ledger.NativeHandoffTask(node, "owner", original.ID)
				if e != nil || pending.Handoff.State != "result-ready" || fetches != 1 || imports != 1 {
					t.Fatal("result controller bypassed required validation or lost result", e)
				}
				if e = ledger.Close(); e != nil {
					t.Fatal(e)
				}
				ledger = plane.New(ledgerHome)
				stopBeforeAcceptance = false
				accepted, e := acceptor().Accept(ctx, original.ID)
				if e != nil || accepted.Handoff.State != "complete" || accepted.ID != original.ID || !reflect.DeepEqual(accepted.Spec, original.Spec) || accepted.Handoff.Result.TotalTokens <= continuation.PriorTokens || fetches != 1 || imports != 1 {
					t.Fatal("cached positive validation did not close unchanged original without peer/replay", e)
				}
				replay, e := acceptor().Accept(ctx, original.ID)
				if e != nil || !reflect.DeepEqual(replay, accepted) || fetches != 1 || imports != 1 {
					t.Fatal("completed result replay", e)
				}
				destinationRecord, e = destinationLedger.ObserveDestinationAuthority(destinationNode, "owner", again.ID, again.Revision, accepted)
				if e != nil || destinationRecord.State != "closed" || destinationRecord.Final == nil {
					t.Fatal("final result closure mirror", e)
				}
				_, file, e = handoffresult.OpenExport(ctx, destinationRecord, permission)
				if e != nil {
					t.Fatal("closed retained export", e)
				}
				file.Close()
				originalData, e := os.ReadFile(filepath.Join(work, "unfinished.txt"))
				if e != nil || string(originalData) != "original progress and required validation remain unfinished\n" {
					t.Fatal("source progress changed", e)
				}
				t.Log("receiver controller fenced input, captured completed native work once, sealed/verified final stop; receiver ledger restart reconciled without native replay; read-only result export imported on original authority; owner-pinned independent validation passed; simulated lost acceptance and source restart reused positive receipt without fetch/import/test replay; exactly one original task completed with unchanged scope and cumulative accounting; ONE physical host, peer transport/multi-host still unqualified")
				return
			}
			finalized, e := (handoffresult.Finalizer{Task: running.Task, Worker: dest, Catalog: target, Thread: observed.Snapshot.Thread, Accounting: observed.Accounting, Assert: permission}).Capture(ctx)
			if e != nil {
				t.Fatal("completed destination finalization", e)
			}
			resultRecord := plane.HandoffResultRecord{HandoffDestinationCommand: plane.HandoffDestinationCommand{Request: "record-native-completed-result", Task: original.ID, ID: original.Handoff.ID, Revision: running.Task.Revision, Fence: running.Task.Fence, Continuation: continuation.Digest()}, Result: finalized.Result}
			resultReady, e := ledger.RecordHandoffResult(node, "owner", resultRecord)
			if e != nil || resultReady.Task.Handoff.Acceptance != nil {
				t.Fatal("native declaration bypassed acceptance", resultReady, e)
			}
			if withJournal {
				destinationRecord, e = destinationLedger.ObserveDestinationAuthority(destinationNode, "owner", destinationRecord.ID, destinationRecord.Revision, resultReady.Task)
				if e != nil || destinationRecord.Published() || destinationLedger.ManagedExecutionWritable(destinationClaim) == nil {
					t.Fatal("completed destination input not retired", e)
				}
			}
			if e = ledger.Close(); e != nil {
				t.Fatal(e)
			}
			ledger = plane.New(ledgerHome)
			replay, e := ledger.RecordHandoffResult(node, "owner", resultRecord)
			if e != nil || replay.Status != "handoff-retained" {
				t.Fatal("result acknowledgement replay", replay, e)
			}
			recovered, e := handoffresult.Reconcile(ctx, destTicket, resultReady.Task, permission)
			if e != nil || !reflect.DeepEqual(recovered, finalized) {
				t.Fatal("final result restart reconciliation", recovered, e)
			}
			resultStore, validationRun := filepath.Join(root, "completed-import"), filepath.Join(root, "validation-run")
			for _, dir := range []string{resultStore, validationRun} {
				if e = os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
			}
			resultFile, e := os.Open(finalized.Capsule.Path)
			if e != nil {
				t.Fatal(e)
			}
			resultImport, e := checkpoint.Import(ctx, resultStore, finalized.Capsule.Receipt, resultFile, checkpoint.Limits{}, permission)
			resultFile.Close()
			if e != nil {
				t.Fatal("sealed result import", e)
			}
			validation, e := handoffresult.Validate(ctx, resultReady.Task, finalized, resultImport, validationPolicy, validationRun, permission)
			if e != nil {
				t.Fatal("independent required validation", e)
			}
			revalidated, e := handoffresult.Validate(ctx, resultReady.Task, finalized, resultImport, validationPolicy, validationRun, permission)
			if e != nil || !reflect.DeepEqual(revalidated, validation) {
				t.Fatal("validation reply reconciliation", revalidated, e)
			}
			accepted, e := ledger.AcceptHandoffResult(node, "owner", plane.HandoffResultAcceptance{HandoffDestinationCommand: plane.HandoffDestinationCommand{Request: "accept-native-original-task", Task: original.ID, ID: original.Handoff.ID, Revision: resultReady.Task.Revision, Fence: resultReady.Task.Fence, Continuation: continuation.Digest()}, Result: finalized.Result.Digest(), Policy: validationPolicy.Digest(), Validation: validation.Digest()})
			if e != nil || accepted.Status != "original-task-complete" || accepted.Task.ID != held.Task.ID || !reflect.DeepEqual(accepted.Task.Spec, held.Task.Spec) || accepted.Task.Handoff.Result.TotalTokens <= continuation.PriorTokens {
				t.Fatal("accepted original completion", accepted, e)
			}
			if withJournal {
				destinationRecord, e = destinationLedger.ObserveDestinationAuthority(destinationNode, "owner", destinationRecord.ID, destinationRecord.Revision, accepted.Task)
				if e != nil || destinationRecord.Source.Handoff.State != "complete" || destinationRecord.State != "closed" {
					t.Fatal("accepted original result not mirrored", e)
				}
				t.Log("separate durable receiver ledger reserved conversation BEFORE import; actual native paused claim/alias stayed quarantined; source custody permit retained BEFORE send; destination restart refused a second permit; source running confirmation published input; result retired it and accepted original completion mirrored; one physical host, no authenticated peer transport")
			}
			inventory, e := ledger.TaskInventory(node, "owner", project.ID, "", 100)
			if e != nil || len(inventory.Tasks) != 1 || inventory.Tasks[0].ID != original.ID {
				t.Fatal("completion replaced original task", inventory, e)
			}
			originalData, e := os.ReadFile(filepath.Join(work, "unfinished.txt"))
			if e != nil || string(originalData) != "original progress and required validation remain unfinished\n" {
				t.Fatal("source progress changed after migration", e)
			}
			t.Log("native tools executed original destination file work and goal completion; frozen final result and verified destination termination sealed; owner-pinned independent validation passed; lost result/validation acknowledgements reconciled; ONE accepted result closed unchanged original task with cumulative usage and source changes intact; one physical host, no peer transport/production activation")
		}
		t.Log("actual native destination inference started only after durable original-task custody transfer; original Spec/ID unchanged, distinct destination incarnation, cumulative accounting linked, independently verified source remained stopped; discarded start acknowledgement recovered after ledger/observer restart without another inference; one-host lifecycle fixture; multi-host transport remains unqualified; accepted completion covered by completion variant")
		t.Log("same native thread/history installed in separate destination home; exact original objective and remaining budget restored PAUSED with explicit cumulative generation; no provider/approval overrides, no inference before custody, observer restart reconciled without mutation; then activated only by the separate custody/start transaction")
	}
	t.Log("official active goal/turn paused and interrupted; exact original ledger fenced; dirty Git workspace, selected rollout and original goal/accounting captured; independent supervisor sealed/stopped; new ledger instance recovered identical task/capsule/custody; import preserved unfinished progress; source lifecycle complete, optional destination checks reported separately; no production credentials or existing user session")
}

func fixtureNativePausedGoal(t *testing.T, ctx context.Context, socket, thread string, objectives ...string) {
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
	objective := "Retain the exact paused controller goal and all required validation."
	if len(objectives) > 0 {
		objective = objectives[0]
	}
	rpc(2, "thread/goal/set", map[string]any{"threadId": thread, "objective": objective, "tokenBudget": 10000, "status": "paused", "origin": "user"})
}
