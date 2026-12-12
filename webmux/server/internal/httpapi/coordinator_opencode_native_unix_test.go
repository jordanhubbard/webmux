//go:build darwin || linux

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

type openCodeNativeTestProvider struct {
	*terminal.Process
	session, key    string
	dropAdviceReply bool
	adviceCalls     *atomic.Int32
}

func (p *openCodeNativeTestProvider) RecoveryRPC(ctx context.Context, r recovery.RPCRequest) recovery.RPCResponse {
	r.Protocol, r.SessionID, r.Key = 1, p.session, p.key
	reply := recovery.HostRPC(ctx, r)
	if r.Operation == "opencode-advice-v1" {
		p.adviceCalls.Add(1)
		if p.dropAdviceReply {
			// The real native worker accepted the operation, but its response
			// was lost before the broker could authenticate it.
			return recovery.RPCResponse{Protocol: 1, Error: "fixture lost reply"}
		}
	}
	return reply
}

func TestOfficialOpenCodeCoordinatorEndToEnd(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("lost_reply=%t", lost), func(t *testing.T) { officialOpenCodeCoordinatorEndToEnd(t, lost, false, lost) })
	}
	t.Run("platform_launcher", func(t *testing.T) { officialOpenCodeCoordinatorEndToEnd(t, false, true, false) })
}

func officialOpenCodeCoordinatorEndToEnd(t *testing.T, lost, platformLauncher, stepFails bool) {
	if os.Getenv("WEBMUX_TEST_NATIVE_OPENCODE") != "1" {
		t.Skip("requires opt-in official OpenCode and a freshly built WebMux helper")
	}
	helper := os.Getenv("WEBMUX_OPENCODE_HELPER_BINARY")
	if !filepath.IsAbs(helper) {
		t.Fatal("absolute WEBMUX_OPENCODE_HELPER_BINARY required")
	}
	root, err := os.MkdirTemp("/tmp", "wmoc-api-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("retained isolated OpenCode failure evidence: %s", root)
			return
		}
		// The real provider completes its last locked cache write after tmux
		// exits. Wait for that bounded cleanup instead of racing TempDir removal.
		var err error
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
			err = os.RemoveAll(root)
			if err == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Errorf("private native fixture cleanup: %v", err)
	})
	agentDir := filepath.Join(root, "opencode")
	repo := filepath.Join(root, "repo")
	for _, p := range []string{agentDir, repo} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("OPENCODE_CONFIG_DIR", agentDir)
	for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(name, filepath.Join(root, name))
	}
	for _, name := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT", "OPENCODE_PERMISSION"} {
		t.Setenv(name, "") // Restore the caller's value at cleanup.
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("OPENCODE_DISABLE_MODELS_FETCH", "1")
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("WEBMUX_COORDINATION_CACHE_HOME", filepath.Join(root, "cache"))
	coordinationGit(t, repo, "init")
	coordinationGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "fixture")
	coordinationGit(t, repo, "remote", "add", "origin", "https://example.test/fixture/opencode-controller.git")
	gate := make(chan struct{})
	stepGate := make(chan struct{})
	var release, releaseStep sync.Once
	var nativeCalls atomic.Int32
	var providerRoutes sync.Map
	var adviceCalls atomic.Int32
	requests := make(chan string, 8)
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerRoutes.Store(r.Method+" "+r.URL.Path, true)
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		var request struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &request)
		title := len(request.Messages) > 0 && request.Messages[0].Role == "system" && strings.HasPrefix(fmt.Sprint(request.Messages[0].Content), "You name conversations")
		n := int32(0)
		if !title {
			n = nativeCalls.Add(1)
			requests <- string(raw)
		}
		var hold <-chan struct{}
		if n == 2 {
			hold = gate
		} else if n == 3 {
			hold = stepGate
		}
		if hold != nil {
			select {
			case <-hold:
			case <-time.After(15 * time.Second):
				return
			}
		}
		if n == 3 && stepFails {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"fixture model step failed","type":"invalid_request_error"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Fixture response.\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(native.Close)
	models := fmt.Sprintf(`{"model":"fixture/coder","providers":{"fixture":{"name":"WebMux fixture","package":"@opencode/ai/providers/openai-compatible","settings":{"baseURL":%q},"models":{"coder":{"modelID":"fixture","name":"WebMux fixture coder","capabilities":{"tools":false,"input":["text"],"output":["text"]},"limit":{"context":32768,"output":1024}}}}}}`, native.URL+"/v1")
	if err := os.WriteFile(filepath.Join(repo, "opencode.json"), []byte(models), 0600); err != nil {
		t.Fatal(err)
	}

	aliasDir := filepath.Join(root, "opencode-wrapper")
	if err := os.Mkdir(aliasDir, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(aliasDir, "opencode")
	if err := os.Symlink(helper, alias); err != nil {
		t.Fatal(err)
	}
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	admin := token(t, s, "owner")
	if err := s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	nativeArgs := []string{"--standalone"}

	broker, err := session.NewWithLauncher(s.store, s.logger, func(launch terminal.LaunchRequest, _ string) (session.Process, error) {
		if launch.Coordination == nil || launch.RecoveryKey == "" {
			return nil, fmt.Errorf("managed provider lacked scoped coordination/recovery identity")
		}
		instance, e := recovery.NewInstance()
		if e != nil {
			return nil, e
		}
		recording := false
		seed := recovery.HostRPC(context.Background(), recovery.RPCRequest{Protocol: 1, SessionID: launch.SessionID, Key: launch.RecoveryKey, Operation: "ensure", Recording: &recording})
		if seed.Error != "" {
			return nil, fmt.Errorf("private host state: %s", seed.Error)
		}
		env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TERM=xterm-256color", "OPENCODE_CONFIG_DIR=" + agentDir, "OPENCODE_DISABLE_MODELS_FETCH=1", "WEBMUX_RECOVERY_CACHE_HOME=" + filepath.Join(root, "cache"), "WEBMUX_COORDINATION_CACHE_HOME=" + filepath.Join(root, "cache"), "XDG_CONFIG_HOME=" + filepath.Join(root, "XDG_CONFIG_HOME"), "XDG_DATA_HOME=" + filepath.Join(root, "XDG_DATA_HOME"), "XDG_STATE_HOME=" + filepath.Join(root, "XDG_STATE_HOME"), "XDG_CACHE_HOME=" + filepath.Join(root, "XDG_CACHE_HOME"), "WEBMUX_RECOVERY_INSTANCE=" + instance, "WEBMUX_RECOVERY_SESSION=" + launch.SessionID, "WEBMUX_RECOVERY_KEY=" + launch.RecoveryKey, "WEBMUX_RECOVERY_HELPER=" + helper, "WEBMUX_COORDINATION_FILE=" + launch.Coordination.File, "WEBMUX_COORDINATION_EXPECTED_SESSION=" + launch.SessionID, "WEBMUX_BROWSER_ORIGINAL_PATH=" + os.Getenv("PATH")}
		p, e := terminal.Start(terminal.Command{Path: alias, Args: nativeArgs, Dir: repo, Env: env, Cols: 80, Rows: 24})
		if e != nil {
			return nil, e
		}
		return &openCodeNativeTestProvider{Process: p, session: launch.SessionID, key: launch.RecoveryKey, dropAdviceReply: lost, adviceCalls: &adviceCalls}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if platformLauncher {
		if err := broker.Close(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("WEBMUX_OPENCODE_PLATFORM_LAUNCHER", "1")
		t.Setenv("HOME", root)
		t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", "")
		t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
		tmuxRoot, err := os.MkdirTemp("/tmp", "wmoc-tmux-")
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("TMUX_TMPDIR", tmuxRoot)
		t.Cleanup(func() {
			_ = s.sessions.Close()
			list := exec.Command("tmux", "list-panes", "-a", "-F", "#{pane_pid}")
			list.Env = append(os.Environ(), "TMUX_TMPDIR="+tmuxRoot)
			pids, _ := list.Output()
			cmd := exec.Command("tmux", "kill-server")
			cmd.Env = list.Env
			_ = cmd.Run() // Only the fixture's private socket namespace.
			for _, field := range strings.Fields(string(pids)) {
				pid, err := strconv.Atoi(field)
				if err != nil || pid <= 1 {
					continue
				}
				for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
					if syscall.Kill(pid, 0) != nil {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			_ = os.RemoveAll(tmuxRoot)
		})
		broker, err = session.New(s.store, s.logger)
		if err != nil {
			t.Fatal(err)
		}
	}
	s.sessions = broker
	var readyCalls, readyStatus atomic.Int32
	var readyShape atomic.Value
	handler := s.CoordinationAgentHandler()
	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/runtime/ready" {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			readyShape.Store(fmt.Sprintf("bearer=%t version=%t length=%d", strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "), strings.HasPrefix(r.Header.Get("Authorization"), "Bearer wmc1."), len(r.Header.Get("Authorization"))))
			readyCalls.Add(1)
			readyStatus.Store(int32(rec.Code))
			for k, values := range rec.Header() {
				w.Header()[k] = values
			}
			w.WriteHeader(rec.Code)
			w.Write(rec.Body.Bytes())
			return
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(listener.Close)
	s.EnableSessionCoordination(listener.URL)
	t.Cleanup(func() {
		release.Do(func() { close(gate) })
		releaseStep.Do(func() { close(stepGate) })
	})
	var sid string
	value, err := s.sessions.Create("owner", session.CreateRequest{Transport: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if platformLauncher {
		quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
		// System login profiles may replace PATH. Pin the verified fixture
		// binary search path rather than accidentally qualifying a host CLI.
		nativeBinary, err := exec.LookPath("opencode")
		if err != nil {
			t.Fatal(err)
		}
		// Keep the bootstrap line short enough for a fresh PTY's canonical
		// input limit; an inherited developer PATH can exceed that limit.
		argv := []string{"env", "WEBMUX_BROWSER_ORIGINAL_PATH=" + quote(filepath.Dir(nativeBinary)+":/usr/bin:/bin"), quote(alias)}
		for _, arg := range nativeArgs {
			argv = append(argv, quote(arg))
		}
		if err := s.sessions.Input("owner", value.ID, "cd "+quote(repo)+" && "+strings.Join(argv, " ")+"\r"); err != nil {
			t.Fatal(err)
		}
	}
	ctx, stop := context.WithTimeout(t.Context(), 35*time.Second)
	defer stop()
	wait := func(check func() bool) {
		t.Helper()
		for ctx.Err() == nil {
			if readyStatus.Load() != 0 && readyStatus.Load() != 200 {
				t.Fatalf("native preflight refused: status=%d shape=%v", readyStatus.Load(), readyShape.Load())
			}
			if check() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		text, _ := s.sessions.Scrollback("owner", value.ID)
		live, _ := s.sessions.Get("owner", value.ID)
		details, _ := json.Marshal(live)
		routes := []string{}
		providerRoutes.Range(func(k, _ any) bool { routes = append(routes, k.(string)); return true })
		t.Fatalf("native fixture deadline (calls=%d ready_calls=%d ready_status=%d routes=%v): %s; session=%s", nativeCalls.Load(), readyCalls.Load(), readyStatus.Load(), routes, text[len(text)-min(8000, len(text)):], details)
	}
	wait(func() bool {
		rows, _ := s.openCodeSources(ctx, "owner")
		if len(rows) == 1 {
			sid = rows[0].Native.NativeSession
		}
		text, _ := s.sessions.Scrollback("owner", value.ID)
		// Never submit a fixture prompt until the real TUI displays the
		// configured local model. --prompt can race native model initialization.
		return len(rows) == 1 && rows[0].Native.OpenCode.Phase == "idle" && strings.Contains(terminalReviewText(text, false), "coder")
	})
	if err := s.sessions.Input("owner", value.ID, "Reply briefly for the original qualification task.\r"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		rows, _ := s.openCodeSources(ctx, "owner")
		return nativeCalls.Load() == 1 && len(rows) == 1 && rows[0].Native.OpenCode.Phase == "idle"
	})

	// This is fixture user input to begin an active native run. The evaluator
	// advice below goes only through private typed RPC, never terminal input.
	if err := s.sessions.Input("owner", value.ID, "Continue the original qualification task.\r"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return nativeCalls.Load() == 2 })
	pin, _ := json.Marshal(map[string]string{"session_id": "opencode:" + sid, "authority_server_id": "local"})
	requireStatus(t, request(h, "POST", "/api/coordinator/task-authorities", string(pin), admin), 200)
	const finding = "The owned OpenCode fixture is awaiting its local provider; preserve the original task."
	var reviews atomic.Int32
	reviewer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reviews.Add(1)
		io.Copy(io.Discard, r.Body)
		decision, _ := json.Marshal(evaluator.Decision{Summary: "Keep the original native task scope.", Actions: []evaluator.Action{{Target: "opencode:" + sid, Intervention: "event_wait", Reason: finding}}})
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(decision)}}}})
	}))
	t.Cleanup(reviewer.Close)
	settings, _ := json.Marshal(map[string]string{"provider": "openai-compatible", "base_url": reviewer.URL, "model": "fixture-reviewer"})
	requireStatus(t, request(h, "PUT", "/api/evaluator/config", string(settings), admin), 200)
	engine, err := s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	engine.Tick(ctx)
	if reviews.Load() != 1 {
		t.Fatal("independent reviewer did not evaluate native OpenCode", engine.View())
	}
	audit := request(h, "GET", "/api/evaluator", "", admin)
	requireStatus(t, audit, 200)
	var view evaluator.View
	if err := json.Unmarshal(audit.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	wantKind := "steering_queued"
	if lost {
		wantKind = "steering_uncertain"
	}
	gotKind := ""
	for _, entry := range view.Entries {
		if entry.Target == "opencode:"+sid && entry.Kind != "steering_intent" && strings.HasPrefix(entry.Kind, "steering_") {
			gotKind = entry.Kind
		}
	}
	if gotKind != wantKind {
		t.Fatalf("native advice audit: got %q, want %q", gotKind, wantKind)
	}
	node, _ := s.coordinationNode()
	inventory, err := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Tasks) != 1 || inventory.Tasks[0].Pending == nil || inventory.Tasks[0].Pending.OpenCode == nil {
		t.Fatal("OpenCode dispatch was not durably admitted", inventory, err, engine.View())
	}
	initial := inventory.Tasks[0]
	dispatch := *initial.Pending
	if initial.Spec.ScopeKind != "conversation_advice" || dispatch.NativeTurn != "" {
		t.Fatal("OpenCode advice claimed task execution", initial)
	}
	accessRaw, err := os.ReadFile(filepath.Join(s.store.Home, "data", "coordination", "access", value.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var access coordinationclient.Access
	if json.Unmarshal(accessRaw, &access) != nil {
		t.Fatal("invalid private fixture capability")
	}
	permit := plane.OpenCodeDispatchPermit{Operation: "steer", Binding: *dispatch.OpenCode, InputDigest: dispatch.InputDigest, Command: plane.TaskCommand{ID: dispatch.BeginRequest, Record: dispatch.ID, Task: initial.ID, Project: initial.Project, Revision: initial.Revision, Fence: dispatch.Fence, Lease: initial.Lease.ID, Holder: initial.Lease.Holder}}
	probePermit := func(p plane.OpenCodeDispatchPermit, credential, invocation string) int {
		raw, _ := json.Marshal(p)
		req := httptest.NewRequest("POST", "/opencode/permit", strings.NewReader(string(raw)))
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set(coordinationclient.WorkerInstanceHeader, invocation)
		w := httptest.NewRecorder()
		s.CoordinationAgentHandler().ServeHTTP(w, req)
		return w.Code
	}
	if got := probePermit(permit, access.Capability, permit.Binding.Invocation); got != 200 {
		t.Fatal("live exact claim refused", got)
	}
	for _, kind := range []string{"no-capability", "admin-token", "wrong-provider", "wrong-invocation", "wrong-generation", "wrong-input"} {
		p := permit
		credential, invocation := access.Capability, p.Binding.Invocation
		switch kind {
		case "no-capability":
			credential = ""
		case "admin-token":
			credential = admin
		case "wrong-provider":
			p.Binding.Provider.Session = "another-provider"
		case "wrong-invocation":
			invocation = strings.Repeat("f", 32)
		case "wrong-generation":
			p.Binding.Generation = strings.Repeat("f", 32)
		case "wrong-input":
			p.InputDigest = strings.Repeat("f", 64)
		}
		if got := probePermit(p, credential, invocation); got == 200 {
			t.Fatal("unbound native write permit accepted", kind)
		}
	}
	staleFence, staleRevision, wrongLease := permit, permit, permit
	staleFence.Command.Fence--
	staleRevision.Command.Revision--
	wrongLease.Command.Lease = "different-native-lease"
	for _, candidate := range []struct {
		name   string
		permit plane.OpenCodeDispatchPermit
	}{
		{"stale fence", staleFence},
		{"stale revision", staleRevision},
		{"wrong lease", wrongLease},
	} {
		if got := probePermit(candidate.permit, access.Capability, permit.Binding.Invocation); got != http.StatusServiceUnavailable {
			t.Fatalf("live worker permit with %s returned %d, want %d", candidate.name, got, http.StatusServiceUnavailable)
		}
	}
	other := request(h, "GET", "/api/coordinator/opencode/sessions", "", token(t, s, "other"))
	requireStatus(t, other, 200)
	if strings.Contains(other.Body.String(), sid) {
		t.Fatal("another account discovered the native OpenCode conversation")
	}
	if nativeCalls.Load() != 2 {
		t.Fatal("permission checks sent native input")
	}
	release.Do(func() { close(gate) })
	wait(func() bool { return nativeCalls.Load() == 3 })
	var last string
	for len(requests) > 0 {
		last = <-requests
	}
	if !strings.Contains(last, finding) {
		t.Fatal("actual native model request omitted reviewer finding")
	}
	wait(func() bool {
		s.maintainNativeTaskReceipts(ctx)
		v, e := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
		return e == nil && len(v.Tasks) == 1 && v.Tasks[0].Pending == nil
	})
	queue, err := s.sessionCoord.service.PendingOpenCodeSteps(node)
	if err != nil || len(queue) != 1 || queue[0].Dispatch.ID != dispatch.ID || queue[0].Dispatch.OpenCodeStep != "pending" {
		t.Fatal("delivery must be acknowledged while model step is held", len(queue), err)
	}
	readPermit := permit
	readPermit.Operation = "receipt"
	if got := probePermit(readPermit, access.Capability, permit.Binding.Invocation); got != http.StatusOK {
		t.Fatalf("delivered dispatch rejected exact readback: %d", got)
	}
	readPermit.Command.Fence++
	if got := probePermit(readPermit, access.Capability, permit.Binding.Invocation); got == http.StatusOK {
		t.Fatal("delivered dispatch accepted readback with another fence")
	}
	releaseStep.Do(func() { close(stepGate) })
	wantStep := "completed"
	if stepFails {
		wantStep = "failed"
	}
	wait(func() bool {
		s.maintainNativeTaskReceipts(ctx)
		for _, entry := range engine.View().Entries {
			if entry.Target == "opencode:"+sid && entry.Kind == "opencode_model_step" && strings.Contains(entry.Receipt, `"opencode_step":"`+wantStep+`"`) {
				return true
			}
		}
		return false
	})
	after, err := s.sessionCoord.service.PendingOpenCodeSteps(node)
	if err != nil || len(after) != 0 {
		t.Fatal("audited step retained its polling obligation", len(after), err)
	}
	wait(func() bool {
		text, _ := s.sessions.Scrollback("owner", value.ID)
		return strings.Contains(terminalReviewText(text, false), "WebMux independent evaluator")
	})
	inventory, err = s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || inventory.Tasks[0].Custodian != initial.Custodian || inventory.Tasks[0].ExecutionState != "conversation advice only; execution is not controlled" {
		t.Fatal("receipt changed execution custody", inventory, err)
	}
	if got := probePermit(permit, access.Capability, permit.Binding.Invocation); got != http.StatusServiceUnavailable {
		t.Fatalf("settled dispatch retained its native write permit: status %d", got)
	}
	instruction := strings.TrimPrefix(dispatch.AdviceText, "WebMux independent evaluator: ")
	if _, err = s.steerNativeCoordinatorSubject(ctx, "owner", "opencode", sid, instruction, dispatch.ID); err != nil {
		t.Fatal("retained request did not resolve without replay", err)
	}
	if nativeCalls.Load() != 3 || reviews.Load() != 1 || !platformLauncher && adviceCalls.Load() != 1 {
		t.Fatal("native advice or model decision replayed")
	}

	var idleSource coordinatorNativeSource
	wait(func() bool {
		rows, _ := s.openCodeSources(ctx, "owner")
		if len(rows) != 1 || rows[0].Native.NativeSession != sid || rows[0].Native.OpenCode.Phase != "idle" {
			return false
		}
		source, err := s.openCodeSource(ctx, "owner", rows[0])
		if err != nil {
			t.Fatal("could not bind the idle native conversation", err)
		}
		idleSource = source
		return true
	})
	const idleRequest = "refuse-idle-opencode-advice"
	_, err = s.steerNativeCoordinatorSubject(ctx, "owner", "opencode", sid, "Do not start another turn.", idleRequest)
	var refused *evaluator.SteeringRefused
	if !errors.As(err, &refused) || refused.Reason != "Native message policy or current task state forbids steering; observation continues." {
		t.Fatal("idle native advice did not reach the current-state refusal", err)
	}
	current, retained, err := s.sessionCoord.service.NativeTaskRecord(node, "owner", initial.Project, idleSource.spec, idleRequest)
	if err != nil || current.ID != initial.ID || current.Custodian != initial.Custodian || current.Pending != nil || retained != nil {
		t.Fatal("idle advice created a dispatch or changed task custody", current.ID, retained, err)
	}
	select {
	case <-requests:
		t.Fatal("idle advice started another native model request")
	case <-ctx.Done():
		t.Fatal("native fixture deadline during idle observation")
	case <-time.After(500 * time.Millisecond):
	}
	if nativeCalls.Load() != 3 || !platformLauncher && adviceCalls.Load() != 1 {
		t.Fatal("idle advice reached the native worker or provider")
	}

	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	requireStatus(t, request(h, "GET", "/api/coordinator/opencode/sessions", "", admin), 409)
	if _, err = s.openCodeCoordinatorSource(ctx, "owner", sid); err == nil {
		t.Fatal("Terminal mode retained OpenCode authority")
	}
	if live, e := s.sessions.Get("owner", value.ID); e != nil || live.State != "connected" {
		t.Fatal("Terminal mode stopped the native UI", e)
	}
	// Exit the real native UI in every fixture, including direct PTYs. Killing
	// only the wrapper skips its normal child-server cleanup.
	if err := s.sessions.Input("owner", value.ID, "\x03"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := s.sessions.Input("owner", value.ID, "\x03"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		if !platformLauncher {
			live, e := s.sessions.Get("owner", value.ID)
			if e == nil && live.State == "disconnected" {
				return true // The direct fixture PTY exits with its native process.
			}
		}
		rows, _, e := s.sessions.ObserveOpenCodeSources(ctx, "owner", value.ID)
		return e == nil && len(rows) == 0
	})

	t.Logf("official OpenCode controller: one review, one retained advice, native next-request, visible TUI advice and receipt proof, no replay or idle intervention, original custody/UI retained")
}
