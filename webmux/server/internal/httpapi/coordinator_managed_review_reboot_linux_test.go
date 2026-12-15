//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/operatingmode"
	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

// Run seed and reopen on consecutive boots of a disposable Linux guest. Use
// same-boot after killing only the original fixture worker with its supervisor
// still running, or lost-supervisor after stopping both. The real supervisor
// entry point is served by TestMain.
func TestManagedReviewAcrossLinuxReboot(t *testing.T) {
	phase := os.Getenv("WEBMUX_MANAGED_REVIEW_REBOOT")
	if phase == "" {
		t.Skip("two-boot disposable managed recovery fixture")
	}
	root, binary, digest := os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT"), os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MANAGED_BINARY_SHA256")
	lostSupervisor := phase == "lost-supervisor"
	if (phase != "seed" && phase != "reopen" && phase != "same-boot" && !lostSupervisor) || !filepath.IsAbs(root) || !filepath.IsAbs(binary) || len(digest) != 64 {
		t.Fatal("expected an explicit phase, absolute private paths and pinned native executable")
	}
	activeControl := os.Getenv("WEBMUX_MANAGED_REVIEW_ACTIVE") == "1"
	const fixtureOrigin = "https://example.test/team/managed-review.git"
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var requests atomic.Int64
	var allowSeedRequest atomic.Bool
	seedRequested := make(chan struct{}, 1)
	listener, err := net.Listen("tcp", "127.0.0.1:27711")
	if err != nil {
		t.Fatal(err)
	}
	provider := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !allowSeedRequest.Load() {
			http.Error(w, "review fixture must not submit inference", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp-held-active-fixture\"}}\n\n")
		w.(http.Flusher).Flush()
		select {
		case seedRequested <- struct{}{}:
		default:
		}
		select {
		case <-ctx.Done():
		case <-r.Context().Done():
		}
	})}
	go provider.Serve(listener)
	defer provider.Close()
	for _, dir := range []string{"defaults", "work/original", "work/original/native", "work/original/checkout", "work/original/supervisor", "run"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	workRoot, runRoot := filepath.Join(root, "work"), filepath.Join(root, "run")
	home, work, supervisor := filepath.Join(workRoot, "original/native"), filepath.Join(workRoot, "original/checkout"), filepath.Join(workRoot, "original/supervisor")
	if phase == "seed" {
		if err := os.WriteFile(filepath.Join(root, "defaults/auth.yaml"), []byte("auth:\n  mode: local\n  users: []\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	store, err := storage.Open(filepath.Join(root, "webmux"), filepath.Join(root, "defaults"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := operatingmode.Save(store, operatingmode.Coordinator, nil); err != nil {
		t.Fatal(err)
	}
	s, err := New(store, Options{Name: "managed-review-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h := s.Handler()
	if phase == "seed" {
		const config = `model = "fixture-model"
model_provider = "fixture"
approval_policy = "never"
sandbox_mode = "read-only"
check_for_update_on_startup = false
[model_providers.fixture]
name = "Managed review fixture"
base_url = "http://127.0.0.1:27711/v1"
wire_api = "responses"
requires_openai_auth = false
[features]
goals = true
[analytics]
enabled = false
`
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		coordinationGit(t, work, "init")
		coordinationGit(t, work, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "root")
		coordinationGit(t, work, "remote", "add", "origin", fixtureOrigin)
		admin := responseToken(t, request(h, "POST", "/api/auth/bootstrap", `{"username":"owner","password":"managed-review-fixture-password"}`, ""))
		launch := native.ManagedLaunch{Binary: binary, BinarySHA256: digest, AccountHome: home, NativeHome: home, Directory: work, RuntimeBase: runRoot}
		worker, _, err := native.StartSupervisedManagedWorker(ctx, launch, supervisor)
		if err != nil {
			t.Fatal(err)
		}
		defer worker.Close()
		path := filepath.Join(root, "reservations.json")
		raw, _ := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: "review-fixture", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}})
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		uid := uint32(os.Geteuid())
		profile := codexRuntimeProfile{Version: 3, ManagedExecutions: true, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: strings.TrimPrefix(worker.RemoteArguments()[1], "unix://"), Reservations: []codexReservationProfile{{Path: path, ApplicationID: "review-fixture"}}}
		if err := store.WriteConfig("codex-runtime.yaml", profile); err != nil {
			t.Fatal(err)
		}
		policy, err := handoffpolicy.Load(store, "owner")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := handoffpolicy.Update(store, "owner", policy.Revision, handoffpolicy.Policy{Worker: &handoffpolicy.Worker{
			Binary: binary, BinarySHA256: digest, AccountHome: home, TemplateHome: home, WorkRoot: workRoot, RuntimeRoot: runRoot,
		}}); err != nil {
			t.Fatal(err)
		}
		catalog, err := native.NewAuthorizedCatalog(worker.NativeClient(), native.Enrollment{WebMuxOwner: "owner", NativeUID: uid, Reservations: []native.ReservationSource{{Path: path, ApplicationID: "review-fixture"}}})
		if err != nil {
			t.Fatal(err)
		}
		thread, paused, err := catalog.CreateManagedGoal(ctx, "owner", work, "Original paused recovery fixture goal.", nil, nil, worker.Check)
		if err != nil {
			t.Fatal(err)
		}
		claim, err := s.registerManagedCodex(ctx, "owner", worker, thread, "", false, worker.Check)
		if err != nil {
			t.Fatal(err)
		}
		repository, err := plane.InspectRepository(ctx, work)
		if err != nil {
			t.Fatal(err)
		}
		node, err := s.coordinationNode()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.sessionCoord.service.PinTaskAuthority(node, "owner", repository.ID, node); err != nil {
			t.Fatal(err)
		}
		adapter := &codexCatalogAdapter{catalog: catalog}
		task := adapter.coordinatorTask(paused, "owner", worker.Check)
		spec := nativeCoordinatorSpec(node, "owner", thread.ID, task)
		subject := plane.NativeTaskInput{
			MemberInput: plane.MemberInput{Ref: spec.Original, Active: true, ExecutionHost: node, Transport: spec.Transport, Project: repository},
			Runtime:     spec.Runtime, NativeSession: spec.NativeSession, NativeTask: spec.NativeTask,
			NativeRevision: spec.NativeRevision, NativeIncarnation: spec.NativeIncarnation,
		}
		if _, err := s.sessionCoord.service.ExecuteNativeTask(node, "owner", subject, plane.TaskCommand{
			ID: "register-review-fixture", Action: "register", Project: repository.ID, Spec: &spec,
		}); err != nil {
			t.Fatal(err)
		}
		if claim.Project != "" || s.sessionCoord.service.IdleManagedReplacementAllowed(claim, "") == nil {
			t.Fatal("fixture must exercise an unscoped claim with a repository task")
		}
		reply := request(h, "POST", "/api/coordinator/managed-threads/"+thread.ID+"/attach", "{}", admin)
		requireStatus(t, reply, 200)
		var pane session.Session
		if err := json.Unmarshal(reply.Body.Bytes(), &pane); err != nil || pane.ID == "" {
			t.Fatal("initial viewer unavailable", err)
		}
		if requests.Load() != 0 {
			t.Fatal("paused setup reached the model")
		}
		raw, _ = json.Marshal(managedReviewBootReceipt{Pane: pane.ID, Claim: claim})
		if err := os.WriteFile(filepath.Join(root, "before.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		if activeControl {
			allowSeedRequest.Store(true)
			outcome, err := catalog.ResumeGoal(ctx, "owner", paused, worker.Check)
			if err != nil || outcome.Outcome != "acknowledged" {
				t.Fatal("could not arm the fixture's active goal", err)
			}
			select {
			case <-seedRequested:
			case <-ctx.Done():
				t.Fatal("the active fixture goal never reached the loopback provider")
			}
			active, err := catalog.Task(ctx, "owner", thread, worker.Check)
			if err != nil || active.Goal == nil || active.Goal.Status != "active" ||
				active.Turn == nil || active.Turn.Status != "inProgress" {
				t.Fatal("fixture did not retain a native active goal and turn", err)
			}
			if err := exec.CommandContext(ctx, "sync").Run(); err != nil {
				t.Fatal(err)
			}
			fmt.Println("WEBMUX_REVIEW_ACTIVE_ARMED")
			<-ctx.Done()
			t.Fatal("fixture guest must power off while the active request remains held")
		}
		return
	}
	raw, err := os.ReadFile(filepath.Join(root, "before.json"))
	if err != nil {
		t.Fatal(err)
	}
	var seed managedReviewBootReceipt
	if err := json.Unmarshal(raw, &seed); err != nil {
		t.Fatal(err)
	}
	admin := responseToken(t, request(h, "POST", "/api/auth/login", `{"username":"owner","password":"managed-review-fixture-password"}`, ""))
	if activeControl || lostSupervisor {
		for attempt := 0; attempt < 2; attempt++ {
			reply := request(h, "POST", fmt.Sprintf("/api/sessions/%s/reconnect", seed.Pane), `{"onlyIfInactive":true}`, admin)
			if lostSupervisor {
				requireStatus(t, reply, http.StatusServiceUnavailable)
			} else {
				requireStatus(t, reply, http.StatusConflict)
				if !strings.Contains(reply.Body.String(), "active or queued work") {
					t.Fatal("recovery did not report the active goal refusal")
				}
			}
		}
		replacement := filepath.Join(filepath.Dir(seed.Claim.SupervisorDirectory), "review-"+seed.Claim.Revision()[:24])
		if _, err := os.Lstat(replacement); !os.IsNotExist(err) {
			t.Fatal("refused recovery created a replacement supervisor directory", err)
		}
		claims, err := s.sessionCoord.service.ManagedExecutions("owner")
		if err != nil || len(claims) != 1 || claims[0] != seed.Claim {
			t.Fatal("refused recovery replaced the original claim", err)
		}
		pane, err := s.sessions.Get("owner", seed.Pane)
		if err != nil || pane.State != "disconnected" || pane.ManagedThread != seed.Claim.Thread {
			t.Fatal("refused recovery changed the original pane", err)
		}
		time.Sleep(2 * time.Second)
		if requests.Load() != 0 {
			t.Fatal("refused recovery reached the model", requests.Load())
		}
		t.Logf("recovery refused before supervisor launch; original pane and claim retained; zero inference requests in %s", phase)
		return
	}
	coordinationGit(t, work, "remote", "set-url", "origin", "https://example.test/team/different.git")
	reply := request(h, "POST", fmt.Sprintf("/api/sessions/%s/reconnect", seed.Pane), `{"onlyIfInactive":true}`, admin)
	requireStatus(t, reply, http.StatusConflict)
	replacement := filepath.Join(filepath.Dir(seed.Claim.SupervisorDirectory), "review-"+seed.Claim.Revision()[:24])
	if _, err := os.Lstat(replacement); !os.IsNotExist(err) {
		t.Fatal("a different repository started a replacement supervisor", err)
	}
	coordinationGit(t, work, "remote", "set-url", "origin", fixtureOrigin)
	if os.Getenv("WEBMUX_MANAGED_REVIEW_MISSING") == "1" {
		rollouts := filepath.Join(home, "sessions")
		matches := 0
		if err := filepath.WalkDir(rollouts, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && strings.HasSuffix(path, seed.Claim.Thread+".jsonl") {
				matches++
			}
			return err
		}); err != nil || matches != 1 {
			t.Fatal("expected the original rollout before the missing journal control", matches, err)
		}
		if err := os.Rename(rollouts, filepath.Join(root, "held-rollouts")); err != nil {
			t.Fatal(err)
		}
		for attempt := 0; attempt < 2; attempt++ {
			reply := request(h, "POST", "/api/sessions/"+seed.Pane+"/reconnect", `{"onlyIfInactive":true}`, admin)
			if reply.Code != http.StatusServiceUnavailable && reply.Code != http.StatusConflict {
				t.Fatalf("missing rollout recovery returned %d, body %s", reply.Code, reply.Body.String())
			}
		}
		claims, err := s.sessionCoord.service.ManagedExecutions("owner")
		if err != nil || len(claims) != 1 || claims[0] != seed.Claim || requests.Load() != 0 {
			t.Fatal("missing rollout changed ownership or reached the model", err)
		}
		pane, err := s.sessions.Get("owner", seed.Pane)
		if err != nil || pane.State != "disconnected" || pane.ManagedThread != seed.Claim.Thread {
			t.Fatal("missing rollout changed the original pane", err)
		}
		data, err := os.ReadFile(filepath.Join(replacement, "state.json"))
		if os.IsNotExist(err) {
			t.Log("missing rollout refused before provider startup")
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var state struct {
			Domain struct {
				Unit string `json:"unit"`
			} `json:"domain"`
		}
		if err := json.Unmarshal(data, &state); err != nil || !strings.HasPrefix(state.Domain.Unit, "webmux-work-") {
			t.Fatal("replacement identity is unavailable", err)
		}
		status, err := exec.CommandContext(ctx, "systemctl", "--user", "show", state.Domain.Unit, "-p", "ActiveState", "--value").Output()
		if err != nil {
			t.Fatal(err)
		}
		switch strings.TrimSpace(string(status)) {
		case "failed", "inactive":
			t.Log("failed replacement stopped without changing pane, custody, or model state")
		default:
			t.Fatalf("missing rollout left a replacement worker in %s state", strings.TrimSpace(string(status)))
		}
		return
	}
	for attempt := 0; attempt < 2; attempt++ {
		reply := request(h, "POST", fmt.Sprintf("/api/sessions/%s/reconnect", seed.Pane), `{"onlyIfInactive":true}`, admin)
		requireStatus(t, reply, 200)
		var pane session.Session
		if err := json.Unmarshal(reply.Body.Bytes(), &pane); err != nil || pane.ID != seed.Pane || pane.ManagedThread != seed.Claim.Thread {
			t.Fatal("recovery changed the original pane or conversation", err)
		}
	}
	claims, err := s.sessionCoord.service.ManagedExecutions("owner")
	if err != nil || len(claims) != 1 || claims[0].Domain == seed.Claim.Domain ||
		(claims[0].Domain.Boot == seed.Claim.Domain.Boot) != (phase == "same-boot") ||
		claims[0].Thread != seed.Claim.Thread || claims[0].Project != "" {
		t.Fatal("one replacement was not registered on the expected boot", err)
	}
	before, err := s.sessionCoord.service.ManagedReviewPredecessors(claims[0])
	if err != nil || len(before) != 1 || before[0] != seed.Claim {
		t.Fatal("original custody was not retained", err)
	}
	time.Sleep(2 * time.Second)
	if requests.Load() != 0 {
		t.Fatal("recovery reached the model", requests.Load())
	}
	t.Logf("verified original repository, pane and thread; one unscoped replacement and zero inference requests in %s", phase)
}

type managedReviewBootReceipt struct {
	Pane  string
	Claim plane.ManagedExecution
}
