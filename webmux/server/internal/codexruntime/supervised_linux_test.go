//go:build linux

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

var supervisorDirectory = flag.String("execution-supervisor", "", "private test supervisor process")

func TestMain(m *testing.M) {
	flag.Parse()
	if *supervisorDirectory != "" {
		if workersupervisor.Run(context.Background(), []string{*supervisorDirectory}) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSupervisedOfficialCodexWitnessSurvivesObserverRestart(t *testing.T) {
	if os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("requires explicitly qualified independent official native fixture")
	}
	binary, sum, base := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MANAGED_BINARY_SHA256"), os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(base) {
		t.Fatal("pin official native executable and fixture root")
	}
	root, err := os.MkdirTemp(base, "supervised-native-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			os.RemoveAll(root)
		} else {
			t.Log("retained supervised native fixture:", root)
		}
	})
	home, work, run, supervisor := filepath.Join(root, "home"), filepath.Join(root, "work"), filepath.Join(root, "run"), filepath.Join(root, "supervisor")
	for _, dir := range []string{home, work, run, supervisor} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	config := `model = "gpt-5.2"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "danger-full-access"
check_for_update_on_startup = false
[model_providers.fixture]
name = "No-inference supervised native qualification"
base_url = "http://127.0.0.1:1/v1"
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
`
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(work, "unfinished.txt"), []byte("original unfinished workspace content\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	worker, ticket, err := StartSupervisedManagedWorker(ctx, ManagedLaunch{Binary: binary, BinarySHA256: sum, AccountHome: home, NativeHome: home, Directory: work, RuntimeBase: run}, supervisor)
	if worker != nil {
		defer worker.Close()
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		if worker != nil {
			exec.CommandContext(cleanup, "systemctl", "--user", "stop", worker.Peer().Domain.Unit).Run()
		}
		if ticket.ID != "" {
			exec.CommandContext(cleanup, "systemctl", "--user", "stop", "webmux-supervisor-"+ticket.ID+".service").Run()
		}
	})
	if err != nil {
		t.Fatal("supervised official native launch", ticket.ID, err)
	}
	if worker.ExecutionDomain() != nil {
		t.Fatal("HTTP observer owns the supervisor's lifetime witness")
	}
	reservation := producer(t, "supervised-native-fixture", []string{}, []string{})
	catalog, err := NewAuthorizedCatalog(worker.NativeClient(), Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{reservation}})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := catalog.CreateIndependent(ctx, "fixture-owner", work, worker.Check)
	if err != nil {
		t.Fatal(err)
	}
	setIsolatedFixtureGoal(t, ctx, worker.socket, map[string]any{"threadId": thread.ID, "objective": "Preserve the exact original supervised task and all required validation.", "status": "paused", "tokenBudget": 10000, "origin": "user"})
	before, err := catalog.Task(ctx, "fixture-owner", thread, worker.Check)
	if err != nil {
		t.Fatal(err)
	}
	peer, socket := worker.Peer(), worker.socket
	worker.Close() // The old WebMux observer and every one of its FDs are gone.
	worker, err = ReattachManagedWorker(ctx, ManagedAttachment{Peer: peer, Socket: socket, NativeHome: home, Supervisor: ticket})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	if worker.Supervision() != ticket {
		t.Fatal("observer restart lost independent supervisor routing")
	}
	catalog, again, err := worker.CatalogForThread(ctx, Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{reservation}}, thread, worker.Check)
	if err != nil || again.NativeInstance != before.NativeInstance || again.TaskID != before.TaskID || again.Revision != before.Revision {
		t.Fatal("native observer restart replaced task", again, err)
	}
	_ = catalog
	client, err := workersupervisor.Open(ticket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	binding := workersupervisor.Binding{Handoff: "supervised-native-checkpoint", Task: strings.Repeat("a", 64), Scope: before.Revision, NativeInstance: before.NativeInstance, Fence: 1}
	if _, err := client.Freeze(ctx, binding); !errors.Is(err, workersupervisor.ErrRetained) {
		t.Fatal("freeze without a drained native input fence was not refused", err)
	}
	fenced, err := client.FenceInput(ctx, binding)
	if err != nil || !fenced.InputFenced || !fenced.InputDrained || fenced.Binding == nil || *fenced.Binding != binding || fenced.Domain != peer.Domain {
		t.Fatal("could not fence and drain the original worker input", fenced, err)
	}
	frozen, err := client.Freeze(ctx, binding)
	if err != nil || frozen.Domain != peer.Domain {
		t.Fatal("original witness lost with HTTP observer", frozen, err)
	}
	worker.Close()
	guard, err := executiondomain.ObserveFrozen(ctx, peer.Domain)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	rollout := ""
	if err = filepath.WalkDir(filepath.Join(home, "sessions"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), thread.ID+".jsonl") {
			relative, e := filepath.Rel(home, path)
			if e != nil {
				return e
			}
			rollout = filepath.ToSlash(relative)
		}
		return nil
	}); err != nil || rollout == "" {
		t.Fatal("selected native rollout unavailable", err)
	}
	goal := handoffcheckpoint.Goal{Thread: thread.ID, Created: before.Goal.CreatedAt, Objective: before.Goal.Objective, Status: before.Goal.Status, Tokens: before.Goal.TokensUsed, Seconds: before.Goal.TimeUsedSeconds, Budget: before.Goal.TokenBudget}
	info, err := os.Stat(work)
	if err != nil {
		t.Fatal(err)
	}
	capsule, err := handoffcheckpoint.Capture(ctx, filepath.Join(supervisor, "capsules"), handoffcheckpoint.Source{Binding: handoffcheckpoint.Binding{Task: binding.Task, Owner: "fixture-owner", SourceNode: strings.Repeat("b", 32), Thread: thread.ID, OriginalGoal: before.TaskID, CurrentGoal: before.TaskID, NativeRevision: before.Revision, NativeIncarnation: before.NativeInstance, ScopeSHA256: binding.Scope}, Accounting: handoffcheckpoint.Accounting{Original: goal, Current: goal}, Directory: work, ExpectedDirectory: info, NativeHome: home, Rollout: rollout}, guard.CheckFrozen)
	if err != nil {
		t.Fatal("actual official native checkpoint", err)
	}
	sealed, err := client.Seal(ctx, binding, capsule.Receipt.SHA256, capsule.Receipt.AccountingSHA256)
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := client.Stop(ctx, binding, sealed.Checkpoint, sealed.Accounting)
	if err != nil || stopped.Receipt == nil || stopped.Receipt.Source != peer.Domain || !stopped.Receipt.Frozen {
		t.Fatal("independent native stop proof", stopped, err)
	}
	raw, _ := json.Marshal(stopped)
	if strings.Contains(string(raw), goal.Objective) || strings.Contains(string(raw), home) {
		t.Fatal("private context leaked into supervisor status")
	}
	t.Log("official Codex observer closed and reattached without losing independent original cgroup witness; selected native rollout, original goal/accounting and unfinished workspace captured, sealed and stopped with durable proof; no model turn or destination migration")
}
