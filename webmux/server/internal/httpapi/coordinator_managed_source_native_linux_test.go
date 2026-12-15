//go:build linux

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/handoffadmission"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"io"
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
	runOfficialManagedSourceCreationAndRestart(t, false, false, nil)
}

func TestOfficialManagedSourceCreationCrashRecovery(t *testing.T) {
	runOfficialManagedSourceCreationAndRestart(t, true, false, nil)
}

func TestOfficialManagedSourceRespectsDisabledCoordination(t *testing.T) {
	runOfficialManagedSourceCreationAndRestart(t, false, true, nil)
}

func runOfficialManagedSourceCreationAndRestart(t *testing.T, crash, disabled bool, check func(*Server, plane.ManagedExecution, string, func() *Server)) {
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
	withTools := make(chan bool, 1)
	toolReply := make(chan string, 1)
	const viewCall = "managed-source-first-view"
	shutdown := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if output, ok := intakeFixtureToolOutput(payload, viewCall); ok {
			select {
			case toolReply <- output:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-shutdown:
			}
			return
		}
		var viewTool string
		if err == nil && bytes.Contains(payload, []byte("Retain the exact explicit user goal for this new supervised source")) {
			viewTool = intakeFixtureToolName(payload, "webmux_coordination_view")
			select {
			case withTools <- viewTool != "":
			default:
			}
		}
		select {
		case requested <- struct{}{}:
		default:
		}
		if !crash && !disabled && viewTool != "" {
			// The Responses tool catalog groups MCP tools by namespace. The
			// function-call item selects its namespace and tool separately.
			namespace, tool, _ := strings.Cut(viewTool, ".")
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range []map[string]any{
				{"type": "response.created", "response": map[string]any{"id": viewCall}},
				{"type": "response.output_item.done", "item": map[string]any{"type": "function_call", "id": viewCall, "call_id": viewCall, "namespace": namespace, "name": tool, "arguments": "{}"}},
				{"type": "response.completed", "response": map[string]any{"id": viewCall, "usage": map[string]int{"input_tokens": 17, "output_tokens": 5, "total_tokens": 22}}},
			} {
				raw, _ := json.Marshal(event)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
			}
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
	startAgent := func(server *Server) {
		listener := httptest.NewServer(server.CoordinationAgentHandler())
		t.Cleanup(listener.Close)
		server.EnableSessionCoordination(listener.URL)
	}
	if !crash {
		startAgent(s)
	}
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
	restart := func() *Server {
		if err := current.Close(); err != nil {
			t.Fatal(err)
		}
		fresh, err := New(current.store, Options{Name: "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		current = fresh
		startAgent(fresh)
		return fresh
	}
	scope, e := s.managedSourceScope("owner")
	if e != nil {
		t.Fatal(e)
	}
	configWorker := handoffpolicy.Worker{Binary: binary, BinarySHA256: sum, AccountHome: account, TemplateHome: template, WorkRoot: workers, RuntimeRoot: runtime}
	admission := evaluatorDigest(scope + "\n" + requestID)
	layout := handoffadmission.SourcePaths(configWorker, admission)
	if disabled {
		config += fmt.Sprintf("\n[mcp_servers.webmux_%s]\nenabled = false\ncommand = \"/bin/true\"\n", admission[:12])
		if err := os.WriteFile(filepath.Join(template, "config.toml"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if current != s {
			_ = current.Close()
		}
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
	})
	var crashedClaim plane.ManagedExecution
	var oldAccess coordinationclient.Access
	if crash {
		if e = s.Close(); e != nil {
			t.Fatal(e)
		}
		crashedClaim = fixtureCrashManagedCreation(t, ctx, s.store.Home, root, body)
		t.Setenv("WEBMUX_COORDINATION_FILE", managedAccessPath(crashedClaim.NativeHome))
		oldAccess, e = coordinationclient.Load()
		if e != nil {
			t.Fatal(e)
		}
		s, e = New(s.store, Options{Name: "fixture"})
		if e != nil {
			t.Fatal(e)
		}
		h, current = s.Handler(), s
		t.Cleanup(func() { s.Close() })
		startAgent(s)
	}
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
	originalProject, err := plane.InspectRepository(ctx, source)
	if err != nil || claim.Project != originalProject.ID {
		t.Fatalf("source claim did not retain the original project: %v", err)
	}
	if crash && claim != crashedClaim {
		t.Fatal("abrupt controller death recreated the native execution")
	}
	if check != nil {
		check(s, claim, "webmux_"+admission[:12], restart)
		return
	}
	requireManagedSourcePeer(t, ctx, s, claim)
	if !disabled {
		requireManagedSourceGrant(t, ctx, s, claim)
		if !crash {
			oldAccess, e = coordinationclient.Load()
			if e != nil {
				t.Fatal(e)
			}
		}
	} else {
		if _, err := os.Stat(managedAccessPath(claim.NativeHome)); claim.Coordination || !os.IsNotExist(err) {
			t.Fatalf("disabled native MCP received a grant: %v", err)
		}
	}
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
	ownedCatalog, snapshot, e := worker.CatalogForThread(ctx, native.Enrollment{WebMuxOwner: "owner", NativeUID: uid, Reservations: []native.ReservationSource{{Path: reservations, ApplicationID: "managed-source-api"}}}, thread, worker.Check)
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

	if !crash {
		select {
		case ok := <-withTools:
			if ok == disabled {
				t.Fatalf("first native goal advertised coordination=%t with operator disabled=%t", ok, disabled)
			}
		case <-ctx.Done():
			t.Fatal("no initial native goal request was observed")
		}
		if !disabled {
			select {
			case output := <-toolReply:
				if !strings.Contains(output, "codex:"+claim.Thread) || !strings.Contains(output, claim.Project) {
					t.Fatalf("first native tool call did not return its scoped conversation and project: %s", output)
				}
			case <-ctx.Done():
				t.Fatal("native goal never returned the first MCP tool result")
			}
		}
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
	attached := request(h, "POST", "/api/coordinator/managed-threads/"+claim.Thread+"/attach", "{}", token(t, s, "owner"))
	requireStatus(t, attached, 200)
	var pane session.Session
	if json.Unmarshal(attached.Body.Bytes(), &pane) != nil || pane.ManagedThread != claim.Thread || pane.Persistent || pane.ID == "" {
		t.Fatal("owned grid pane missing", attached.Body.String())
	}
	awaitManagedGridTUI(t, s, pane.ID)
	repeated := request(h, "POST", "/api/coordinator/managed-threads/"+claim.Thread+"/attach", "{}", token(t, s, "owner"))
	requireStatus(t, repeated, 200)
	var samePane session.Session
	json.Unmarshal(repeated.Body.Bytes(), &samePane)
	if samePane.ID != pane.ID || len(s.sessions.List("owner")) != 1 {
		t.Fatal("attachment created duplicate panes")
	}
	fresh := restart()
	requireManagedSourcePeer(t, ctx, fresh, claim)
	if !disabled {
		requireManagedSourceGrant(t, ctx, fresh, claim)
		oldAccess.Endpoint = fresh.sessionCoord.endpoint
		originalCaller := coordinationclient.WithNativeCandidate(ctx, claim.Thread)
		if err := coordinationclient.Request(originalCaller, oldAccess, "GET", "/view", nil, io.Discard); err == nil {
			t.Fatal("a credential from the stopped controller could be replayed")
		}
		origin, err := sourceGit(ctx, claim.Directory, "remote", "get-url", "origin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sourceGit(ctx, claim.Directory, "remote", "set-url", "origin", "https://replacement.invalid/project/repo.git"); err != nil {
			t.Fatal(err)
		}
		access, err := coordinationclient.Load()
		if err != nil {
			t.Fatal(err)
		}
		var result bytes.Buffer
		agent := coordinationclient.WithNativeCandidate(ctx, claim.Thread)
		refused := coordinationclient.Request(agent, access, "GET", "/view", nil, &result)
		if _, err := sourceGit(ctx, claim.Directory, "remote", "set-url", "origin", origin); err != nil {
			t.Fatal(err)
		}
		if refused == nil {
			t.Fatal("the retained capability accepted a changed project")
		}
	}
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
	recoveredPane := request(fresh.Handler(), "POST", "/api/sessions/"+pane.ID+"/reconnect", "{}", token(t, fresh, "owner"))
	requireStatus(t, recoveredPane, 200)
	json.Unmarshal(recoveredPane.Body.Bytes(), &samePane)
	if samePane.ID != pane.ID {
		t.Fatal("managed recovery changed pane identity")
	}
	awaitManagedGridTUI(t, fresh, pane.ID)
	qualifyManagedRemoteTUI(t, created.Binary, created.Arguments, account, claim.NativeHome, claim.Directory)
	afterTUI, e := ownedCatalog.Task(ctx, "owner", thread, worker.Check)
	if e != nil || afterTUI.TaskID != snapshot.TaskID || afterTUI.Revision != snapshot.Revision || afterTUI.NativeInstance != snapshot.NativeInstance || afterTUI.Goal == nil || afterTUI.Goal.Objective != snapshot.Goal.Objective || afterTUI.Goal.Status != "active" || afterTUI.Goal.TokensUsed < snapshot.Goal.TokensUsed || afterTUI.Goal.TimeUsedSeconds < snapshot.Goal.TimeUsedSeconds {
		t.Fatal("remote TUI replaced goal, accounting or execution", e)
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
	if e = fresh.sessions.RetireManagedAttachments("owner", claim.Thread); e != nil {
		t.Fatal(e)
	}
	if fresh.sessions.InputIfConnected("owner", pane.ID, "must not reach fenced job") == nil {
		t.Fatal("retired grid pane retained writable client")
	}
	refused := request(fresh.Handler(), "POST", "/api/sessions/"+pane.ID+"/reconnect", "{}", token(t, fresh, "owner"))
	if refused.Code < 400 {
		t.Fatal("fenced pane reattached", refused.Body.String())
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

// This uses the actual official interactive client, not --help or a fake RPC
// client. A PTY supplies terminal-query replies; no task input is injected.
func qualifyManagedRemoteTUI(t *testing.T, binary string, args []string, home, nativeHome, directory string) {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = directory
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "HOME=") && !strings.HasPrefix(v, "CODEX_HOME=") && !strings.HasPrefix(v, "TERM=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+home, "CODEX_HOME="+nativeHome, "TERM=xterm-256color")
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 160, Rows: 48})
	if err != nil {
		t.Fatal("official remote TUI launch", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	output := make(chan string, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		var captured bytes.Buffer
		buf := make([]byte, 8192)
		for {
			n, e := terminal.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				if bytes.Contains(chunk, []byte("\x1b[6n")) {
					_, _ = terminal.Write([]byte("\x1b[1;1R"))
				}
				if bytes.Contains(chunk, []byte("\x1b[c")) {
					_, _ = terminal.Write([]byte("\x1b[?1;2c"))
				}
				if captured.Len() < 1<<20 {
					_, _ = captured.Write(chunk)
				}
				text := ansi.Strip(captured.String())
				select {
				case output <- text:
				default:
				}
			}
			if e != nil {
				return
			}
		}
	}()
	defer func() {
		_ = cmd.Process.Kill()
		_ = terminal.Close()
		select {
		case <-readerDone:
		case <-time.After(time.Second):
		}
		select {
		case <-exited:
		case <-time.After(time.Second):
		}
	}()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	last := ""
	for {
		select {
		case text := <-output:
			last = text
			if strings.Contains(text, "Pursuing goal") && strings.Contains(text, "Ask Codex") && strings.Contains(text, "OpenAI Codex") {
				t.Log("official interactive remote TUI reached the input prompt and pursuing-goal state through supervisor input socket; original goal identity is checked separately")
				return
			}
		case e := <-exited:
			if len(last) > 3000 {
				last = last[len(last)-3000:]
			}
			t.Fatalf("official remote TUI exited before reaching the managed goal UI: %v output=%q", e, last)
		case <-timeout.C:
			if len(last) > 3000 {
				last = last[len(last)-3000:]
			}
			t.Fatalf("official remote TUI did not reach the managed goal UI: %q", last)
		}
	}
}

func awaitManagedGridTUI(t *testing.T, s *Server, id string) {
	t.Helper()
	viewer, err := s.sessions.Join("owner", id)
	if err != nil {
		t.Fatal(err)
	}
	defer s.sessions.Leave("owner", id, viewer.ID)
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()
	var captured strings.Builder
	for {
		select {
		case <-viewer.Ready():
			event := viewer.Take()
			data, _ := event["data"].(string)
			if data == "" {
				continue
			}
			if strings.Contains(data, "\x1b[6n") {
				_ = s.sessions.Input("owner", id, "\x1b[1;1R")
			}
			if strings.Contains(data, "\x1b[c") {
				_ = s.sessions.Input("owner", id, "\x1b[?1;2c")
			}
			if captured.Len() < 1<<20 {
				captured.WriteString(data)
			}
			text := ansi.Strip(captured.String())
			if strings.Contains(text, "Pursuing goal") && strings.Contains(text, "Ask Codex") {
				return
			}
		case <-viewer.Done():
			t.Fatal("grid viewer closed before managed TUI became ready")
		case <-timeout.C:
			text := ansi.Strip(captured.String())
			if len(text) > 2000 {
				text = text[len(text)-2000:]
			}
			t.Fatalf("managed grid TUI did not become ready: %q", text)
		}
	}
}

func requireManagedSourcePeer(t *testing.T, ctx context.Context, s *Server, claim plane.ManagedExecution) {
	t.Helper()
	node, err := s.coordinationNode()
	if err != nil {
		t.Fatal(err)
	}
	s.refreshManagedCoordination(ctx, node)
	inputs := s.coordinationInputs(node, nil)
	if len(inputs) != 1 || inputs[0].Ref.Session != "codex:"+claim.Thread ||
		inputs[0].Project == nil || inputs[0].Project.ID != claim.Project ||
		inputs[0].Transport != plane.ManagedCodexTransport || !inputs[0].Active {
		t.Fatalf("managed source peer was absent or unverified: %#v", inputs)
	}
	ordinary := inputs[0]
	ordinary.Transport = "local"
	ordinary.Ref.Session = "fixture-terminal-" + filepath.Base(t.TempDir())
	ordinary.Ref.Incarnation = strings.Repeat("d", 32)
	inputs = append(inputs, ordinary)
	if err := s.sessionCoord.service.Sync(node, inputs); err != nil {
		t.Fatal(err)
	}
	capability, err := s.sessionCoord.service.Provision(node, ordinary)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.sessionCoord.service.AgentView(node, capability, inputs, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range view.Members {
		if member.Ref == inputs[0].Ref && member.Active {
			return
		}
	}
	t.Fatal("ordinary peer did not discover the managed source")
}

func requireManagedSourceGrant(t *testing.T, ctx context.Context, s *Server, claim plane.ManagedExecution) {
	t.Helper()
	t.Setenv("WEBMUX_COORDINATION_FILE", managedAccessPath(claim.NativeHome))
	access, err := coordinationclient.Load()
	if err != nil || !claim.Coordination || access.Endpoint != s.sessionCoord.endpoint {
		t.Fatalf("expected a current managed grant: %v", err)
	}
	var output bytes.Buffer
	agent := coordinationclient.WithNativeCandidate(ctx, claim.Thread)
	if err := coordinationclient.Request(agent, access, "GET", "/view", nil, &output); err != nil {
		t.Fatalf("native thread could not use its grant: %v", err)
	}
	var view plane.View
	if err := json.Unmarshal(output.Bytes(), &view); err != nil || view.Self == nil || view.Self.Ref != access.Subject ||
		view.Self.Project == nil || view.Self.Project.ID != claim.Project {
		t.Fatalf("managed grant had incorrect scope: %v", err)
	}
	other := coordinationclient.WithNativeCandidate(ctx, "00000000-0000-4000-8000-000000000001")
	if err := coordinationclient.Request(other, access, "GET", "/view", nil, &output); err == nil {
		t.Fatal("another native thread used the original capability")
	}
}
