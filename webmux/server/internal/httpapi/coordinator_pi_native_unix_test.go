//go:build darwin || linux

package httpapi

import (
	"context"
	"encoding/json"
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

type piNativeTestProvider struct {
	*terminal.Process
	session, key    string
	dropAdviceReply bool
	adviceCalls     *atomic.Int32
}

func (p *piNativeTestProvider) RecoveryRPC(ctx context.Context, r recovery.RPCRequest) recovery.RPCResponse {
	r.Protocol, r.SessionID, r.Key = 1, p.session, p.key
	reply := recovery.HostRPC(ctx, r)
	if r.Operation == "pi-advice-v1" {
		p.adviceCalls.Add(1)
		if p.dropAdviceReply {
			// The real native worker accepted the operation, but its response
			// was lost before the broker could authenticate it.
			return recovery.RPCResponse{Protocol: 1, Error: "fixture lost reply"}
		}
	}
	return reply
}

func TestOfficialPiCoordinatorEndToEnd(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(fmt.Sprintf("lost_reply=%t", lost), func(t *testing.T) { officialPiCoordinatorEndToEnd(t, lost, false) })
	}
	t.Run("platform_launcher", func(t *testing.T) { officialPiCoordinatorEndToEnd(t, false, true) })
}

func officialPiCoordinatorEndToEnd(t *testing.T, lost, platformLauncher bool) {
	if os.Getenv("WEBMUX_TEST_NATIVE_PI") != "1" {
		t.Skip("requires opt-in official Pi and a freshly built WebMux helper")
	}
	helper := os.Getenv("WEBMUX_PI_HELPER_BINARY")
	if !filepath.IsAbs(helper) {
		t.Fatal("absolute WEBMUX_PI_HELPER_BINARY required")
	}
	root, err := os.MkdirTemp("/tmp", "wmpi-api-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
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
	agentDir := filepath.Join(root, "pi")
	repo := filepath.Join(root, "repo")
	for _, p := range []string{agentDir, repo} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	t.Setenv("PI_OFFLINE", "1")
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("WEBMUX_COORDINATION_CACHE_HOME", filepath.Join(root, "cache"))
	coordinationGit(t, repo, "init")
	coordinationGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "fixture")
	coordinationGit(t, repo, "remote", "add", "origin", "https://example.test/fixture/pi-controller.git")
	gate := make(chan struct{})
	var release sync.Once
	var nativeCalls atomic.Int32
	var adviceCalls atomic.Int32
	requests := make(chan string, 8)
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		n := nativeCalls.Add(1)
		requests <- string(raw)
		if n == 2 {
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Fixture response.\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(native.Close)
	models := fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture-only","models":[{"id":"fixture","reasoning":false,"contextWindow":32000,"maxTokens":1000}]}}}`, native.URL+"/v1")
	if err := os.WriteFile(filepath.Join(agentDir, "models.json"), []byte(models), 0600); err != nil {
		t.Fatal(err)
	}
	aliasDir := filepath.Join(root, "pi-wrapper")
	if err := os.Mkdir(aliasDir, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(aliasDir, "pi")
	if err := os.Symlink(helper, alias); err != nil {
		t.Fatal(err)
	}
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	admin := token(t, s, "owner")
	if err := s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	nativeArgs := []string{"--offline", "--no-context-files", "--no-skills", "--no-prompt-templates", "--no-themes", "--provider", "fixture", "--model", "fixture", "--session-id", "a2530ae1-5803-4d2b-83f3-bdbfa19e022b", "--session-dir", filepath.Join(root, "sessions"), "--no-tools", "Reply briefly for the original qualification task."}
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
		env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TERM=xterm-256color", "PI_CODING_AGENT_DIR=" + agentDir, "PI_OFFLINE=1", "WEBMUX_RECOVERY_CACHE_HOME=" + filepath.Join(root, "cache"), "WEBMUX_COORDINATION_CACHE_HOME=" + filepath.Join(root, "cache"), "WEBMUX_RECOVERY_INSTANCE=" + instance, "WEBMUX_RECOVERY_SESSION=" + launch.SessionID, "WEBMUX_RECOVERY_KEY=" + launch.RecoveryKey, "WEBMUX_RECOVERY_HELPER=" + helper, "WEBMUX_COORDINATION_FILE=" + launch.Coordination.File, "WEBMUX_COORDINATION_EXPECTED_SESSION=" + launch.SessionID, "WEBMUX_BROWSER_ORIGINAL_PATH=" + os.Getenv("PATH")}
		p, e := terminal.Start(terminal.Command{Path: alias, Args: nativeArgs, Dir: repo, Env: env, Cols: 80, Rows: 24})
		if e != nil {
			return nil, e
		}
		return &piNativeTestProvider{Process: p, session: launch.SessionID, key: launch.RecoveryKey, dropAdviceReply: lost, adviceCalls: &adviceCalls}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if platformLauncher {
		if err := broker.Close(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("WEBMUX_PI_PLATFORM_LAUNCHER", "1")
		t.Setenv("HOME", root)
		t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", "")
		t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
		tmuxRoot, err := os.MkdirTemp("/tmp", "wmpi-tmux-")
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
	listener := httptest.NewServer(s.CoordinationAgentHandler())
	t.Cleanup(listener.Close)
	s.EnableSessionCoordination(listener.URL)
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	const sid = "a2530ae1-5803-4d2b-83f3-bdbfa19e022b"
	value, err := s.sessions.Create("owner", session.CreateRequest{Transport: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if platformLauncher {
		quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
		argv := []string{"pi"}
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
			if check() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		text, _ := s.sessions.Scrollback("owner", value.ID)
		live, _ := s.sessions.Get("owner", value.ID)
		details, _ := json.Marshal(live)
		t.Fatalf("native fixture deadline (calls=%d): %s; session=%s", nativeCalls.Load(), text, details)
	}
	wait(func() bool {
		rows, _ := s.piSources(ctx, "owner")
		return len(rows) == 1 && rows[0].Native.Pi.Phase == "idle"
	})
	// This is fixture user input to begin an active native run. The evaluator
	// advice below goes only through private typed RPC, never terminal input.
	if err := s.sessions.Input("owner", value.ID, "Continue the original qualification task.\r"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return nativeCalls.Load() == 2 })
	pin, _ := json.Marshal(map[string]string{"session_id": "pi:" + sid, "authority_server_id": "local"})
	requireStatus(t, request(h, "POST", "/api/coordinator/task-authorities", string(pin), admin), 200)
	const finding = "The owned Pi fixture is awaiting its local provider; preserve the original task."
	var reviews atomic.Int32
	reviewer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reviews.Add(1)
		io.Copy(io.Discard, r.Body)
		decision, _ := json.Marshal(evaluator.Decision{Summary: "Keep the original native task scope.", Actions: []evaluator.Action{{Target: "pi:" + sid, Intervention: "event_wait", Reason: finding}}})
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
		t.Fatal("independent reviewer did not evaluate native Pi", engine.View())
	}
	node, _ := s.coordinationNode()
	inventory, err := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Tasks) != 1 || inventory.Tasks[0].Pending == nil || inventory.Tasks[0].Pending.Pi == nil {
		t.Fatal("Pi dispatch was not durably admitted", inventory, err, engine.View())
	}
	initial := inventory.Tasks[0]
	dispatch := *initial.Pending
	if initial.Spec.ScopeKind != "conversation_advice" || dispatch.NativeTurn != "" {
		t.Fatal("Pi advice claimed task execution", initial)
	}
	accessRaw, err := os.ReadFile(filepath.Join(s.store.Home, "data", "coordination", "access", value.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var access coordinationclient.Access
	if json.Unmarshal(accessRaw, &access) != nil {
		t.Fatal("invalid private fixture capability")
	}
	permit := plane.PiDispatchPermit{Operation: "steer", Binding: *dispatch.Pi, InputDigest: dispatch.InputDigest, Command: plane.TaskCommand{ID: dispatch.BeginRequest, Record: dispatch.ID, Task: initial.ID, Project: initial.Project, Revision: initial.Revision, Fence: dispatch.Fence, Lease: initial.Lease.ID, Holder: initial.Lease.Holder}}
	probePermit := func(p plane.PiDispatchPermit, credential, invocation string) int {
		raw, _ := json.Marshal(p)
		req := httptest.NewRequest("POST", "/pi/permit", strings.NewReader(string(raw)))
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set(coordinationclient.WorkerInstanceHeader, invocation)
		w := httptest.NewRecorder()
		s.CoordinationAgentHandler().ServeHTTP(w, req)
		return w.Code
	}
	if got := probePermit(permit, access.Capability, permit.Binding.Invocation); got != 200 {
		t.Fatal("live exact claim refused", got)
	}
	for _, kind := range []string{"no-capability", "admin-token", "wrong-provider", "wrong-invocation", "wrong-run", "wrong-input"} {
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
		case "wrong-run":
			p.Binding.Run = p.Binding.Session
		case "wrong-input":
			p.InputDigest = strings.Repeat("f", 64)
		}
		if got := probePermit(p, credential, invocation); got == 200 {
			t.Fatal("unbound native write permit accepted", kind)
		}
	}
	other := request(h, "GET", "/api/coordinator/pi/sessions", "", token(t, s, "other"))
	requireStatus(t, other, 200)
	if strings.Contains(other.Body.String(), sid) {
		t.Fatal("another account discovered the native Pi conversation")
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
	inventory, err = s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || inventory.Tasks[0].Custodian != initial.Custodian || inventory.Tasks[0].ExecutionState != "conversation advice only; execution is not controlled" {
		t.Fatal("receipt changed execution custody", inventory, err)
	}
	instruction := strings.TrimPrefix(dispatch.AdviceText, "WebMux independent evaluator: ")
	if _, err = s.steerNativeCoordinatorSubject(ctx, "owner", "pi", sid, instruction, dispatch.ID); err != nil {
		t.Fatal("retained request did not resolve without replay", err)
	}
	if nativeCalls.Load() != 3 || reviews.Load() != 1 || !platformLauncher && adviceCalls.Load() != 1 {
		t.Fatal("native advice or model decision replayed")
	}
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	requireStatus(t, request(h, "GET", "/api/coordinator/pi/sessions", "", admin), 409)
	if _, err = s.piCoordinatorSource(ctx, "owner", sid); err == nil {
		t.Fatal("Terminal mode retained Pi authority")
	}
	if live, e := s.sessions.Get("owner", value.ID); e != nil || live.State != "connected" {
		t.Fatal("Terminal mode stopped the native UI", e)
	}
	if platformLauncher {
		if err := s.sessions.Input("owner", value.ID, "/quit\r"); err != nil {
			t.Fatal(err)
		}
		wait(func() bool {
			rows, _, e := s.sessions.ObservePiSources(ctx, "owner", value.ID)
			return e == nil && len(rows) == 0
		})
	}
	t.Logf("official Pi controller: one review, one retained advice, native next-request and receipt proof, no replay, original custody/UI retained")
}
