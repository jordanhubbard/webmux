//go:build linux

package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"io"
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

// Two actual servers/HTTPS routes and official native execution peers on ONE
// Linux host. The provider is deterministic; this is not multi-host acceptance.
func TestOfficialMigrationIntakeDriver(t *testing.T) {
	runOfficialMigrationIntakeDriver(t, false, "")
}
func TestOfficialMigrationEvaluator(t *testing.T) { runOfficialMigrationIntakeDriver(t, true, "") }
func TestOfficialMigrationContinuationSteering(t *testing.T) {
	runOfficialMigrationIntakeDriver(t, false, "normal")
}
func TestOfficialMigrationContinuationReceiptLoss(t *testing.T) {
	runOfficialMigrationIntakeDriver(t, false, "lost-receipt")
}
func runOfficialMigrationIntakeDriver(t *testing.T, automatic bool, steering string) {
	if os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("explicit private official-native fixture")
	}
	binary, sum, base := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MANAGED_BINARY_SHA256"), os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(base) || len(sum) != 64 {
		t.Fatal("pin official executable and private fixture root")
	}
	root, err := os.MkdirTemp(base, "intake-driver-")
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
	var destinationPhase, warmupDone, destinationHistorySeen atomic.Bool
	var checkDestination func()
	var completionStep atomic.Int64
	completeAllowed := make(chan struct{})
	steeringDone := make(chan struct{})
	steered := false
	withCompletion, withDestination := true, true
	provider := intakeProviderServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if destinationPhase.Load() {
			checkDestination()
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
			if steering != "" {
				select {
				case <-steeringDone:
				case <-r.Context().Done():
					return
				case <-shutdown:
					return
				}
			}
			if r.Context().Err() != nil {
				return
			}
			step := completionStep.Add(1)
			if steering != "" {
				// Steering can cancel an in-flight provider request. Drive the fixture
				// from actual returned tool evidence, not a count of requested responses.
				step = 1
				if output, ok := intakeFixtureToolOutput(body, "fixture-call-1"); ok && strings.Contains(output, "required original validation passed") {
					step = 2
				}
				if _, ok := intakeFixtureToolOutput(body, "fixture-call-2"); ok {
					step = 3
				}
			}
			intakeServeCompletionResponse(t, w, body, step)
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
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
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

	var droppedReceipt atomic.Bool
	traceHTTP := func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		loseReply := false
		if steering == "lost-receipt" && r.URL.Path == coordinationHandoffSteeringPath {
			raw, e := io.ReadAll(r.Body)
			if e != nil {
				t.Error(e)
				w.WriteHeader(500)
				return
			}
			r.Body = io.NopCloser(strings.NewReader(string(raw)))
			var q handoffSteeringRequest
			if json.Unmarshal(raw, &q) == nil && q.Operation == "reconcile" && !droppedReceipt.Swap(true) {
				loseReply = true
			}
		}
		rec := httptest.NewRecorder()
		next.ServeHTTP(rec, r)
		if loseReply && rec.Code == 200 {
			w.WriteHeader(503)
			return
		}
		if rec.Code >= 400 {
			t.Logf("native driver peer %s status=%d error=%s", r.URL.Path, rec.Code, rec.Body.String())
		}
		for k, vs := range rec.Header() {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	}
	if os.Getenv("WEBMUX_TWOHOST_DIR") != "" {
		runTwoHostMigrationSource(t, ctx, root, home, work, config, provider.URL, worker, ticket, thread, active, func(check func()) { checkDestination = check; destinationPhase.Store(true); close(completeAllowed) }, &destinationHistorySeen)
		return
	}
	p := peerPairHook(t, "owner", traceHTTP)
	t.Cleanup(func() {
		records, e := p.b.sessionCoord.service.DestinationHandoffs("owner")
		if e != nil {
			t.Error(e)
			return
		}
		for _, r := range records {
			if r.Claim != nil {
				cleanup, done := context.WithTimeout(context.Background(), 8*time.Second)
				exec.CommandContext(cleanup, "systemctl", "--user", "stop", r.Claim.Domain.Unit).Run()
				exec.CommandContext(cleanup, "systemctl", "--user", "stop", "webmux-supervisor-"+r.Claim.SupervisorID+".service").Run()
				done()
			}
		}
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": true}), token(t, p.a, "owner")), 204)
	sourceTLS := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { traceHTTP(p.ah, w, r) }))
	defer sourceTLS.Close()
	p.b.peerRoots = x509.NewCertPool()
	p.b.peerRoots.AddCert(sourceTLS.Certificate())
	sourceNode, _ := p.a.coordinationNode()
	receiverNode, _ := p.b.coordinationNode()
	reverseSecret := strings.Repeat("intake-reverse-fixture-", 3)
	d, _ := p.a.serverDirectory()
	d.Grants = []serverGrant{{ID: "receiver", Owner: "owner", Credential: reverseSecret, Coordination: true, CoordinationHandoff: true, SourceNode: receiverNode, SourceOwner: "owner"}}
	federationConfig(t, p.a, d)
	d, _ = p.b.serverDirectory()
	d.Servers = []serverPeer{{ID: "source", Name: "Source", URL: sourceTLS.URL, Credential: reverseSecret}}
	d.Grants[0].Coordination = true
	d.Grants[0].CoordinationHandoff = true
	d.Grants[0].SourceNode = sourceNode
	d.Grants[0].SourceOwner = "owner"
	federationConfig(t, p.b, d)
	requireStatus(t, request(p.bh, "POST", "/api/servers/source/verify-identity", "{}", token(t, p.b, "owner")), 204)
	requireStatus(t, request(p.bh, "PUT", "/api/servers/source", directoryJSON(map[string]any{"name": "Source", "url": sourceTLS.URL, "coordination_owner": "owner", "coordination_handoff": true}), token(t, p.b, "owner")), 204)
	uid := uint32(os.Geteuid())
	profile := codexRuntimeProfile{Version: 3, AllowMessages: steering != "", ManagedExecutions: true, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: strings.TrimPrefix(worker.RemoteArguments()[1], "unix://"), Reservations: []codexReservationProfile{{Path: reservations, ApplicationID: "source-controller-fixture"}}}
	for _, s := range []*Server{p.a, p.b} {
		if err = s.store.WriteConfig("codex-runtime.yaml", profile); err != nil {
			t.Fatal(err)
		}
	}
	project, err := plane.InspectRepository(ctx, work)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Server{p.a, p.b} {
		node, _ := s.coordinationNode()
		if _, err = s.sessionCoord.service.PinTaskAuthority(node, "owner", project.ID, sourceNode); err != nil {
			t.Fatal(err)
		}
	}
	peer := worker.Peer()
	claim := plane.ManagedExecution{Owner: "owner", Thread: thread.ID, ThreadCreated: thread.CreatedAt, NativeInstance: active.NativeInstance, Socket: profile.SocketPath, Directory: work, NativeHome: home, SupervisorID: ticket.ID, SupervisorDirectory: ticket.Directory, PID: peer.PID, StartTicks: peer.StartTicks, BinarySHA256: peer.BinarySHA256, Domain: peer.Domain}
	if err = p.a.sessionCoord.service.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	py, _ := os.ReadFile("/usr/bin/python3")
	pyHash := sha256.Sum256(py)
	validation := handoffresult.Policy{Contract: handoffresult.PolicyContract, Scope: active.Revision, Seconds: 10, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/python3", "-c", "from pathlib import Path; assert Path('result.txt').read_text() == 'original scope W1049 satisfied\\n'; assert Path('unfinished.txt').read_text() == 'original progress and required validation remain unfinished\\n'"}, BinarySHA256: hex.EncodeToString(pyHash[:])}}}
	template, workRoot, runtimeRoot := filepath.Join(root, "template"), filepath.Join(root, "receiver"), filepath.Join(root, "receiver-run")
	for _, dir := range []string{template, workRoot, runtimeRoot} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(template, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	settings, err := handoffpolicy.Load(p.a.store, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = handoffpolicy.Update(p.a.store, "owner", settings.Revision, handoffpolicy.Policy{Source: true, Automatic: automatic, Peers: []string{"remote"}, Validation: []handoffresult.Policy{validation}}); err != nil {
		t.Fatal(err)
	}
	settings, err = handoffpolicy.Load(p.b.store, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = handoffpolicy.Update(p.b.store, "owner", settings.Revision, handoffpolicy.Policy{Receive: true, Peers: []string{"source"}, Worker: &handoffpolicy.Worker{Binary: binary, BinarySHA256: sum, AccountHome: home, TemplateHome: template, WorkRoot: workRoot, RuntimeRoot: runtimeRoot}}); err != nil {
		t.Fatal(err)
	}
	sourcePaneReply := request(p.ah, "POST", "/api/coordinator/managed-threads/"+thread.ID+"/attach", "{}", token(t, p.a, "owner"))
	requireStatus(t, sourcePaneReply, 200)
	var sourcePane session.Session
	if json.Unmarshal(sourcePaneReply.Body.Bytes(), &sourcePane) != nil || sourcePane.ManagedThread != thread.ID {
		t.Fatal("managed source pane not attached", sourcePaneReply.Body.String())
	}
	awaitManagedGridTUI(t, p.a, sourcePane.ID)
	var plan plane.MigrationPlan
	if automatic {
		p.a.hardware = migrationHardwareFixture{busy: true}
		p.b.hardware = migrationHardwareFixture{}
		if e := p.a.refreshCoordinationPeers(ctx, nil); e != nil {
			t.Fatal("receiver discovery", e)
		}
		observations := p.a.migrationPlacementObservations(ctx, "owner", map[string]uint64{}, []evaluator.Observation{{ID: "codex:" + thread.ID, Kind: "codex", CanSteer: true}})
		if len(observations) != 1 {
			t.Fatal("eligible original job/idle receiver not offered", len(observations))
		}
		observation := observations[0]
		engine, e := evaluator.New(filepath.Join(root, "reviewer"), "owner", evaluator.Callbacks{
			Observe: func(context.Context) ([]evaluator.Observation, error) { return observations, nil },
			Complete: func(_ context.Context, mission, data string, _ evaluator.Settings) (string, error) {
				if !strings.Contains(mission, "migrate_work") || !strings.Contains(data, observation.ID) {
					t.Error("migration unavailable to actual evaluator decision")
				}
				raw, _ := json.Marshal(evaluator.Decision{Summary: "Use configured idle receiver", Actions: []evaluator.Action{{Target: observation.ID, Intervention: "migrate_work", Reason: "The fixture source is saturated and the approved equal-capacity receiver is idle; preserve this original goal"}}})
				return string(raw), nil
			},
			Steer: func(ctx context.Context, o evaluator.Observation, message, id string) (string, error) {
				if message != evaluator.Interventions["migrate_work"] {
					return "", fmt.Errorf("unexpected model-authored migration instruction")
				}
				return p.a.migrateObservedWork(ctx, "owner", o, id, func() error { return nil })
			},
		})
		if e != nil {
			t.Fatal(e)
		}
		engine.Tick(ctx)
		entries := engine.View().Entries
		last := entries[len(entries)-1]
		if last.Kind != "steering_receipt" || last.Input != observation.ActionInput || !strings.Contains(last.Receipt, "preflight is pending") {
			t.Fatal("actual evaluator proposal/audit failed", last)
		}

		plans, e := p.a.sessionCoord.service.MigrationPlans("owner")
		if e != nil || len(plans) != 1 || !plans[0].Proposal.Automatic {
			t.Fatal("automatic original plan not retained", e)
		}
		plan = plans[0]
		t.Log("actual original native job and configured empty receiver selected through migration observations/action; hardware load is a protocol fixture, not measured production benefit")
	} else {
		proposalResponse := request(p.ah, "POST", "/api/coordinator/migrations", directoryJSON(map[string]any{"request_id": "official-intake-driver", "session_id": "codex:" + thread.ID, "peer_id": "remote"}), token(t, p.a, "owner"))
		requireStatus(t, proposalResponse, 202)
		var view migrationView
		if err = json.Unmarshal(proposalResponse.Body.Bytes(), &view); err != nil || !view.Plan.Proposal.Valid() {
			t.Fatal("proposal response", proposalResponse.Body.String(), err)
		}
		plan = view.Plan
	}
	original, err := p.a.sessionCoord.service.MigrationTask(sourceNode, "owner", plan.Proposal.ID)
	if err != nil {
		t.Fatal(err)
	}
	checkDestination = func() {
		task, e := p.a.sessionCoord.service.MigrationTask(sourceNode, "owner", plan.Proposal.ID)
		if e != nil || task.Handoff == nil || (task.Handoff.State != "destination-start-pending" && task.Handoff.State != "destination-running") || task.Handoff.Continuation == nil || task.Custodian != task.Handoff.Continuation.Ref || task.Custodian.Node != plan.Proposal.Destination.Node || task.Custodian.Owner != plan.Proposal.Destination.Owner {
			t.Error("inference before custody", e)
		}
		witness, e := workersupervisor.Open(ticket)
		if e != nil {
			t.Error(e)
			return
		}
		defer witness.Close()
		state, e := witness.State(ctx)
		if e != nil || state.Phase != "stopped" || state.Receipt == nil {
			t.Error("destination inference without independently stopped source", e)
		}
	}
	// Drive the same durable source workflow as maintenance, without a background
	// test timer. Each call is one bounded production state-machine step.
	var task plane.CoordinatorTask
	for i := 0; i < 30; i++ {
		task, err = p.a.advanceSourceMigration(ctx, "owner", plan.Proposal.ID)
		if errors.Is(err, plane.ErrTaskBusy) {
			// Built-in maintenance can own this same plan gate. It is already doing
			// the bounded step; retain the original plan instead of racing another job.
			retained, e := p.a.sessionCoord.service.MigrationTask(sourceNode, "owner", plan.Proposal.ID)
			if e != nil || retained.ID != original.ID {
				t.Fatal("busy driver lost original plan", e)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
			i--
			continue
		}
		if err != nil {
			// The deliberately fast native goal can complete before the running
			// observation returns. Readback proves active only; the next retained
			// driver step must finalize, never repeat native resume.
			recovered := false
			records, _ := p.b.sessionCoord.service.DestinationHandoffs("owner")
			for _, record := range records {
				if record.State != "start-pending" {
					continue
				}
				c, e := p.b.destinationController(ctx, "owner", func() error { return nil })
				if e != nil {
					continue
				}
				h, e := c.Observe(ctx, record.ID)
				if e == nil {
					recovered = h.Snapshot.CompletedManagedWork()
					h.Close()
				}
			}
			if !recovered {
				t.Fatalf("advance %d state=%v: %v", i, task.Handoff, err)
			}
			t.Log("fast completion retained start; next step observes final work without repeating resume")
			continue
		}
		if task.Handoff != nil && task.Handoff.State == "source-stopped" && !destinationPhase.Swap(true) {
			close(completeAllowed)
		}
		if steering != "" && !steered && task.Handoff != nil && task.Handoff.State == "destination-running" {
			local, e := p.b.nativeTaskSource(ctx, "owner", thread.ID, false)
			if e != nil {
				t.Fatal("continuation steering source", e)
			}
			advice, allowed, reason := p.b.nativeCoordinatorAdvice(ctx, "owner", codexNativeThread{ID: thread.ID, Cwd: thread.Cwd, CreatedAt: thread.CreatedAt}, local.task, local.assert)
			if !allowed || advice["authority_node_id"] != sourceNode {
				t.Fatal("continuation reviewer lost original authority", advice, reason)
			}
			p.b.operation.effects.RLock()
			detail, e := p.b.steerNativeCoordinatorTask(ctx, "owner", thread.ID, "Continue the original goal, preserve unfinished.txt and required validation.", "native-continuation-steering")
			p.b.operation.effects.RUnlock()
			if (steering == "normal" && e != nil) || (steering == "lost-receipt" && (e == nil || !droppedReceipt.Load())) || !strings.Contains(detail, "original_authority="+sourceNode) {
				t.Fatal("remote original-authority steering", detail, e)
			}
			p.b.operation.effects.RLock()
			repeat, e := p.b.steerNativeCoordinatorTask(ctx, "owner", thread.ID, "Continue the original goal, preserve unfinished.txt and required validation.", "native-continuation-steering")
			p.b.operation.effects.RUnlock()
			if e != nil || !strings.Contains(repeat, "no resend") {
				t.Fatal("continuation steering replay", repeat, e)
			}
			retained, e := p.a.sessionCoord.service.NativeHandoffTask(sourceNode, "owner", task.ID)
			if e != nil || retained.Pending != nil || retained.Fence <= retained.Handoff.Fence || !reflect.DeepEqual(retained.Spec, original.Spec) {
				t.Fatal("steering lost task/control binding", e)
			}
			steered = true
			close(steeringDone)
		}
		if task.Handoff != nil && task.Handoff.State == "complete" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	if steering != "" && !steered {
		t.Fatal("no actual continuation steering occurred")
	}
	if task.Handoff == nil || task.Handoff.State != "complete" || task.ID != original.ID || !reflect.DeepEqual(task.Spec, original.Spec) || task.Handoff.Acceptance == nil || !destinationHistorySeen.Load() {
		t.Fatal("original work not accepted", task)
	}
	retired, err := p.a.sessions.Get("owner", sourcePane.ID)
	if err != nil || retired.State != "disconnected" || p.a.sessions.InputIfConnected("owner", sourcePane.ID, "must not reach old host") == nil {
		t.Fatal("source pane retained input after migration", retired, err)
	}
	if reconnect := request(p.ah, "POST", "/api/sessions/"+sourcePane.ID+"/reconnect", "{}", token(t, p.a, "owner")); reconnect.Code < 400 {
		t.Fatal("completed migration reopened original source pane")
	}
	if task.Handoff.Result.TotalTokens <= active.Goal.TokensUsed {
		t.Fatal("cumulative usage lost")
	}
	t.Log("actual official-native running source migrated through reciprocal pinned HTTPS intake/driver, preserved history, original task/Spec and cumulative accounting, independently validated and accepted; ONE physical host")
}

func intakeFixtureToolName(body []byte, wanted string) string {
	var request struct {
		Tools []map[string]any `json:"tools"`
	}
	if json.Unmarshal(body, &request) != nil {
		return ""
	}
	var walk func([]map[string]any, string) string
	walk = func(tools []map[string]any, prefix string) string {
		for _, tool := range tools {
			name, _ := tool["name"].(string)
			if name == wanted {
				return prefix + name
			}
			if nested, ok := tool["tools"].([]any); ok {
				children := []map[string]any{}
				for _, child := range nested {
					if row, ok := child.(map[string]any); ok {
						children = append(children, row)
					}
				}
				if got := walk(children, prefix+name+"."); got != "" {
					return got
				}
			}
		}
		return ""
	}
	return walk(request.Tools, "")
}
func intakeServeCompletionResponse(t *testing.T, w http.ResponseWriter, body []byte, step int64) {
	t.Helper()
	var item map[string]any
	if step == 1 || step == 2 {
		wanted := "exec_command"
		script := `from pathlib import Path; assert Path("unfinished.txt").read_text() == "original progress and required validation remain unfinished\n"; Path("result.txt").write_text("original scope W1049 satisfied\n"); print("required original validation passed")`
		argsRaw, _ := json.Marshal(map[string]any{"cmd": "python3 -c '" + script + "'", "yield_time_ms": 1000, "max_output_tokens": 1000})
		args := string(argsRaw)
		if step == 2 {
			if !strings.Contains(string(body), "required original validation passed") {
				t.Error("native validation tool did not succeed before goal completion")
			}
			wanted = "update_goal"
			args = `{"status":"complete"}`
		}
		name := intakeFixtureToolName(body, wanted)
		if name == "" {
			t.Errorf("official native fixture lacks required tool %s", wanted)
			http.Error(w, "missing fixture tool", 500)
			return
		}
		item = map[string]any{"type": "function_call", "id": fmt.Sprintf("fixture-item-%d", step), "call_id": fmt.Sprintf("fixture-call-%d", step), "name": name, "arguments": args}
	} else {
		item = map[string]any{"type": "message", "id": "fixture-final-message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "Original work and required validation complete."}}}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	events := []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": fmt.Sprintf("fixture-response-%d", step)}},
		{"type": "response.output_item.done", "item": item},
		{"type": "response.completed", "response": map[string]any{"id": fmt.Sprintf("fixture-response-%d", step), "usage": map[string]int{"input_tokens": 17, "output_tokens": 5, "total_tokens": 22}}},
	}
	for _, event := range events {
		raw, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	}
}

func intakeFixtureToolOutput(body []byte, call string) (string, bool) {
	var request struct {
		Input []map[string]any `json:"input"`
	}
	if json.Unmarshal(body, &request) != nil {
		return "", false
	}
	for _, item := range request.Input {
		if item["type"] == "function_call_output" && item["call_id"] == call {
			raw, _ := json.Marshal(item["output"])
			return string(raw), true
		}
	}
	return "", false
}
