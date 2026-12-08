//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffadmission"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"log/slog"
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

func TestOfficialManagedSourceCreationAndRestart(t *testing.T) {
	if os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("explicit private official-native fixture")
	}
	binary, sum, base := os.Getenv("WEBMUX_CODEX_BINARY"), os.Getenv("WEBMUX_MANAGED_BINARY_SHA256"), os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(binary) || len(sum) != 64 || !filepath.IsAbs(base) {
		t.Fatal("pin official binary and private fixture root")
	}
	root, e := os.MkdirTemp(base, "managed-source-api-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			os.RemoveAll(root)
		} else {
			t.Log("retained fixture", root)
		}
	})
	source, account, template, workers, runtime := filepath.Join(root, "source"), filepath.Join(root, "account"), filepath.Join(root, "template"), filepath.Join(root, "workers"), filepath.Join(root, "runtime")
	for _, path := range []string{source, account, template, workers, runtime} {
		if e = os.Mkdir(path, 0700); e != nil {
			t.Fatal(e)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		out, e := exec.Command("git", append([]string{"-C", source}, args...)...).CombinedOutput()
		if e != nil {
			t.Fatalf("fixture git: %v %s", e, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--initial-branch=main")
	if e = os.WriteFile(filepath.Join(source, "committed.txt"), []byte("committed original\n"), 0600); e != nil {
		t.Fatal(e)
	}
	git("add", "committed.txt")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-m", "initial")
	git("remote", "add", "origin", "https://example.test/managed-source.git")
	if e = os.WriteFile(filepath.Join(source, "committed.txt"), []byte("uncommitted original progress\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(source, "private-progress.txt"), []byte("uncopied original progress\n"), 0600); e != nil {
		t.Fatal(e)
	}
	requested := make(chan struct{}, 1)
	shutdown := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
name = "No inference source launch fixture"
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
	if e = os.WriteFile(filepath.Join(template, "config.toml"), []byte(config), 0600); e != nil {
		t.Fatal(e)
	}
	reservations := filepath.Join(root, "reservations.json")
	raw, _ := json.Marshal(protocol.Reservations{Contract: protocol.ReservationsContract, ApplicationID: "managed-source-api", Catalog: "codex", Complete: true, ExcludedSessionIDs: []string{}, PrivateRoots: []string{}})
	if e = os.WriteFile(reservations, raw, 0600); e != nil {
		t.Fatal(e)
	}
	s, h := fixture(t, "local")
	s.logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	federationAccounts(t, s)
	uid := uint32(os.Geteuid())
	profile := codexRuntimeProfile{Version: 3, ManagedExecutions: true, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: filepath.Join(root, "no-shared-daemon.sock"), Reservations: []codexReservationProfile{{Path: reservations, ApplicationID: "managed-source-api"}}}
	if e = s.store.WriteConfig("codex-runtime.yaml", profile); e != nil {
		t.Fatal(e)
	}
	settings, e := handoffpolicy.Load(s.store, "owner")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = handoffpolicy.Update(s.store, "owner", settings.Revision, handoffpolicy.Policy{Worker: &handoffpolicy.Worker{Binary: binary, BinarySHA256: sum, AccountHome: account, TemplateHome: template, WorkRoot: workers, RuntimeRoot: runtime}}); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	requestID := "official-managed-source-create"
	body := directoryJSON(managedSourceRequest{Request: requestID, Directory: source, Goal: "Retain the exact explicit user goal for this new supervised source"})
	current := s
	scope, e := s.managedSourceScope("owner")
	if e != nil {
		t.Fatal(e)
	}
	configWorker := handoffpolicy.Worker{Binary: binary, BinarySHA256: sum, AccountHome: account, TemplateHome: template, WorkRoot: workers, RuntimeRoot: runtime}
	layout := handoffadmission.SourcePaths(configWorker, evaluatorDigest(scope+"\n"+requestID))
	t.Cleanup(func() {
		ticket, e := workersupervisor.Lookup(layout.SupervisorDirectory, executiondomain.Spec{Command: []string{binary, "app-server", "--listen", "unix://" + filepath.Join(layout.SupervisorDirectory, "native.sock")}, Dir: layout.Scratch, Environment: map[string]string{"HOME": account, "CODEX_HOME": layout.NativeHome}}, sum)
		if e == nil {
			if client, e := workersupervisor.Open(ticket); e == nil {
				cleanup, done := context.WithTimeout(context.Background(), 8*time.Second)
				state, _ := client.State(cleanup)
				client.Close()
				if state.Domain.Unit != "" {
					exec.CommandContext(cleanup, "systemctl", "--user", "stop", state.Domain.Unit).Run()
				}
				exec.CommandContext(cleanup, "systemctl", "--user", "stop", "webmux-supervisor-"+ticket.ID+".service").Run()
				done()
			}
		}
		if current != s {
			current.Close()
		}
	})
	response := request(h, "POST", "/api/coordinator/managed-sessions", body, token(t, s, "owner"))
	requireStatus(t, response, 202)
	var created managedSourceView
	if json.Unmarshal(response.Body.Bytes(), &created) != nil || created.State != "registered" || !strings.HasPrefix(created.Session, "codex:") || created.Directory == source || created.Binary != binary || len(created.Arguments) != 4 {
		t.Fatal("managed native source not published", response.Body.String())
	}
	claims, e := s.sessionCoord.service.ManagedExecutions("owner")
	if e != nil || len(claims) != 1 {
		t.Fatal("source claim missing", e)
	}
	claim := claims[0]
	copied, e := os.ReadFile(filepath.Join(created.Directory, "committed.txt"))
	if e != nil || string(copied) != "committed original\n" {
		t.Fatal("new checkout did not select committed input", e)
	}
	if _, e = os.Stat(filepath.Join(created.Directory, "private-progress.txt")); !os.IsNotExist(e) {
		t.Fatal("new job copied uncommitted progress", e)
	}
	original, e := os.ReadFile(filepath.Join(source, "committed.txt"))
	if e != nil || string(original) != "uncommitted original progress\n" {
		t.Fatal("source checkout changed", e)
	}
	before := claim
	duplicate := request(h, "POST", "/api/coordinator/managed-sessions", body, token(t, s, "owner"))
	requireStatus(t, duplicate, 202)
	var again managedSourceView
	json.Unmarshal(duplicate.Body.Bytes(), &again)
	if !reflect.DeepEqual(again, created) {
		t.Fatal("request replay changed native identity", again, created)
	}
	requireStatus(t, request(h, "POST", "/api/coordinator/managed-sessions", directoryJSON(managedSourceRequest{Request: requestID, Directory: root, Goal: "Retain the exact explicit user goal for this new supervised source"}), token(t, s, "owner")), 409)
	worker, e := native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome, Supervisor: workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory}})
	if e != nil {
		t.Fatal(e)
	}
	defer worker.Close()
	thread := native.Thread{ID: claim.Thread, CreatedAt: claim.ThreadCreated, Cwd: claim.Directory}
	_, snapshot, e := worker.CatalogForThread(ctx, native.Enrollment{WebMuxOwner: "owner", NativeUID: uid, Reservations: []native.ReservationSource{{Path: reservations, ApplicationID: "managed-source-api"}}}, thread, worker.Check)
	if e != nil || snapshot.Goal == nil || snapshot.Goal.Objective != "Retain the exact explicit user goal for this new supervised source" || snapshot.Goal.Status != "active" {
		diagnostic, ce := native.NewAuthorizedCatalog(worker.NativeClient(), native.Enrollment{WebMuxOwner: "owner", NativeUID: uid, Reservations: []native.ReservationSource{{Path: reservations, ApplicationID: "managed-source-api"}}})
		if ce == nil {
			actual, _, re := diagnostic.ReadThread(ctx, "owner", claim.Thread, worker.Check)
			t.Logf("new thread expected=%+v actual=%+v read=%v worker=%v", thread, actual, re, worker.Check())
		}
		t.Fatal("session creation started a goal or lost ownership", e)
	}
	select {
	case <-requested:
	case <-ctx.Done():
		t.Fatal("explicit user goal did not start native work")
	}

	observed, ok, e := s.coordinatorNativeReference(ctx, "owner", created.Session)
	if e != nil || !ok || !observed.task.Goal {
		t.Fatal("new private managed source not discoverable", e)
	}
	proxySocket := strings.TrimPrefix(created.Arguments[2], "unix://")
	if proxySocket == claim.Socket || len(proxySocket) > 100 {
		t.Fatal("viewer exposes controller socket or overlong path")
	}
	viewer, e := native.DialForOwnerReviews(ctx, proxySocket)
	if e != nil {
		t.Fatal("actual native input proxy connection", e)
	}
	defer viewer.Close()
	viewerCatalog, e := native.NewAuthorizedCatalog(viewer, native.Enrollment{WebMuxOwner: "owner", NativeUID: uid, Reservations: []native.ReservationSource{{Path: reservations, ApplicationID: "managed-source-api"}}})
	if e != nil {
		t.Fatal(e)
	}
	viewed, _, e := viewerCatalog.ReadThread(ctx, "owner", claim.Thread, func() error { return nil })
	if e != nil || viewed.ID != thread.ID || viewed.Cwd != thread.Cwd || viewed.CreatedAt != thread.CreatedAt {
		t.Fatal("proxy lost actual native thread", viewed, e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	fresh, e := New(s.store, Options{Name: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	current = fresh
	status := request(fresh.Handler(), "GET", "/api/coordinator/managed-sessions/"+requestID, "", token(t, fresh, "owner"))
	requireStatus(t, status, 200)
	json.Unmarshal(status.Body.Bytes(), &again)
	if !reflect.DeepEqual(again, created) {
		t.Fatal("server restart did not observe same owned source", again, created)
	}
	retained, e := fresh.sessionCoord.service.ManagedExecutions("owner")
	if e != nil || len(retained) != 1 || retained[0] != before {
		t.Fatal("restart recreated/adopted a worker", e)
	}
	viewed, _, e = viewerCatalog.ReadThread(ctx, "owner", claim.Thread, func() error { return nil })
	if e != nil || viewed.ID != thread.ID {
		t.Fatal("HTTP restart interrupted supervisor-owned input connection", e)
	}
	supervisorClient, e := workersupervisor.Open(worker.Supervision())
	if e != nil {
		t.Fatal(e)
	}
	defer supervisorClient.Close()
	fenced, e := supervisorClient.FenceInput(ctx, workersupervisor.Binding{Handoff: "source-input-fixture", Task: strings.Repeat("a", 64), Scope: strings.Repeat("b", 64), NativeInstance: claim.NativeInstance, Fence: 1})
	if e != nil || !fenced.InputFenced || !fenced.InputDrained || fenced.Phase != "running" || worker.Check() != nil {
		t.Fatal("input fence stopped worker or lacked drain", fenced, e)
	}
	if _, e = worker.InteractiveArguments(ctx); e == nil {
		t.Fatal("fenced worker exposed interactive arguments")
	}
	if reopened, err := native.DialForOwnerReviews(ctx, proxySocket); err == nil {
		reopened.Close()
		t.Fatal("fenced endpoint admitted a new viewer")
	}
	if _, _, e = viewerCatalog.ReadThread(ctx, "owner", claim.Thread, func() error { return nil }); e == nil {
		t.Fatal("old viewer connection survived fence")
	}
	t.Log("official managed-source API created one private supervised worker/conversation from captured committed input; preserved original dirty checkout; exact explicit user goal started once after owned registration; replay and server-instance restart retained exact thread/PID/kernel witness; fresh native task discovery works without shared daemon")
}
