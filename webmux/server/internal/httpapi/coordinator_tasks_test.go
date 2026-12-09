package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestCoordinatorTaskAPIsAreModeAccountAndProjectBound(t *testing.T) {
	s, h, _, records, access := coordinationAPI(t)
	admin := token(t, s, "owner")
	member := token(t, s, "other")
	requireStatus(t, request(h, "GET", "/api/coordinator/tasks", "", access[0].Capability), 401)
	requireStatus(t, request(h, "POST", "/api/coordinator/task-authorities", directoryJSON(map[string]any{"session_id": records[0].ID, "authority_server_id": "local"}), member), 403)
	body := directoryJSON(map[string]any{"session_id": records[0].ID, "authority_server_id": "local"})
	requireStatus(t, request(h, "POST", "/api/coordinator/task-authorities", body, admin), 200)
	view := request(h, "GET", "/api/coordinator/tasks", "", admin)
	requireStatus(t, view, 200)
	var inventory plane.TaskInventory
	if e := json.Unmarshal(view.Body.Bytes(), &inventory); e != nil || len(inventory.Authorities) != 1 || len(inventory.Tasks) != 0 {
		t.Fatal("pin did not preserve empty task inventory", e, view.Body.String())
	}
	other := request(h, "GET", "/api/coordinator/tasks", "", member)
	requireStatus(t, other, 200)
	if strings.Contains(other.Body.String(), inventory.Authorities[0].Project) {
		t.Fatal("project pin leaked to another account")
	}
	requireStatus(t, request(h, "POST", "/api/coordinator/tasks/adopt", directoryJSON(map[string]any{"session_id": records[0].ID, "request_id": "never-infer-task-from-cwd"}), admin), 409)
	requireStatus(t, request(h, "POST", "/api/coordinator/tasks/adopt", `{"session_id":"x","request_id":"forged-native-fields","native_task_id":"claimed"}`, admin), 400)
	requireStatus(t, request(h, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	for _, test := range []struct{ method, path, body string }{{"GET", "/api/coordinator/tasks", ""}, {"POST", "/api/coordinator/task-authorities", body}, {"POST", "/api/coordinator/tasks/adopt", `{}`}} {
		requireStatus(t, request(h, test.method, test.path, test.body, admin), 409)
	}
	if current, e := s.sessions.Get("owner", records[0].ID); e != nil || current.State != "connected" || current.CreatedAt != records[0].CreatedAt {
		t.Fatal("task controls changed the original terminal", current, e)
	}
}

type taskAdoptionProcess struct {
	workSourceHook func(recovery.WorkSourceSnapshot) recovery.WorkSourceSnapshot
	*openingProcess
	key, repo string
	calls     atomic.Int64
	taskState atomic.Int32
	inputs    atomic.Int64
}

func (p *taskAdoptionProcess) Write(data []byte) (int, error) { p.inputs.Add(1); return len(data), nil }
func (p *taskAdoptionProcess) RecoveryRPC(_ context.Context, r recovery.RPCRequest) recovery.RPCResponse {
	p.calls.Add(1)
	if r.Operation == "work-source" {
		source := recovery.WorkSourceSnapshot{Instance: strings.Repeat("a", 32), Nonce: strings.Repeat("b", 32), CLI: "codex", Version: "0.167.0", NativeSession: "cadc08a9-0d73-4b44-af10-084a60b44f5b", NativeEvidence: "process-state", Directory: p.repo, Platform: runtime.GOOS, ObservedAt: time.Now().UTC()}
		if p.workSourceHook != nil {
			source = p.workSourceHook(source)
		}
		raw, _ := json.Marshal(source)
		mac := hmac.New(sha256.New, []byte(p.key))
		_, _ = mac.Write(raw)
		source.MAC = hex.EncodeToString(mac.Sum(nil))
		return recovery.RPCResponse{Protocol: 1, WorkSource: &source}
	}
	if r.Operation != "snapshot" || !r.TaskEvidence || r.Recording != nil || r.Action != nil {
		return recovery.RPCResponse{Error: "read-only fixture refuses policy/actions"}
	}
	state := "in-progress"
	switch p.taskState.Load() {
	case 1:
		state = "blocked"
	case 2:
		state = "complete"
	}
	const nativeID = "cadc08a9-0d73-4b44-af10-084a60b44f5b"
	response := recovery.RPCResponse{Protocol: 1, Revision: 1}
	events := []recovery.Event{{Kind: "cli", Instance: "original-fixture-worker", CLI: "codex", Version: "0.167.0", NativeEvidence: "process-state", SessionID: nativeID, Cwd: p.repo}, {Kind: "task", Task: &recovery.TaskCheckpoint{Provider: "codex", NativeSessionID: nativeID, TaskID: "native-task-one", Scope: "turn", Status: state, SourceFile: filepath.Join(p.repo, "native.jsonl"), SourceBytes: 1, BoundaryOffset: 1, Sequence: 2, SourceDigest: strings.Repeat("0", 64)}}}
	for _, event := range events {
		packet, e := recovery.SignedPacket(event, p.key)
		if e != nil {
			return recovery.RPCResponse{Error: "fixture cannot sign event"}
		}
		var decoder recovery.Decoder
		_, signed := decoder.Feed(packet)
		response.Events = append(response.Events, signed...)
	}
	return response
}
func taskAdoptionFixture(t *testing.T) (*Server, http.Handler, *taskAdoptionProcess, session.Session, *atomic.Int64) {
	t.Helper()
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	repo := t.TempDir()
	coordinationGit(t, repo, "init")
	coordinationGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "root")
	coordinationGit(t, repo, "remote", "add", "origin", "https://example.test/team/task-adoption.git")
	if e := s.sessions.Close(); e != nil {
		t.Fatal(e)
	}
	p := &taskAdoptionProcess{openingProcess: newOpeningProcess(), repo: repo}
	launches := &atomic.Int64{}
	broker, e := session.NewWithLauncher(s.store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(r terminal.LaunchRequest, _ string) (session.Process, error) {
		launches.Add(1)
		p.key = r.RecoveryKey
		return p, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	s.sessions = broker
	original, e := broker.Create("owner", session.CreateRequest{Transport: "exec", Hostname: "localhost", Username: "owner", ExecCommand: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	if _, e := p.writer.Write([]byte("fixture ready\r\n")); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		current, _ := broker.Get("owner", original.ID)
		if current.State == "connected" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fixture provider did not become connected")
		}
		time.Sleep(time.Millisecond)
	}
	binding, e := plane.InspectRepository(context.Background(), repo)
	if e != nil {
		t.Fatal(e)
	}
	node, _ := s.coordinationNode()
	if _, e = s.sessionCoord.service.PinTaskAuthority(node, "owner", binding.ID, node); e != nil {
		t.Fatal(e)
	}
	return s, h, p, original, launches
}

func TestCoordinatorTaskAdoptionReadsRealBrokerChannelWithoutStartingDuplicate(t *testing.T) {
	s, h, p, original, launches := taskAdoptionFixture(t)
	body := directoryJSON(map[string]any{"session_id": original.ID, "request_id": "adopt-existing-native-task", "work_key": "issue:example/task-adoption#7"})
	admin := token(t, s, "owner")
	first := request(h, "POST", "/api/coordinator/tasks/adopt", body, admin)
	requireStatus(t, first, http.StatusOK)
	second := request(h, "POST", "/api/coordinator/tasks/adopt", body, admin)
	requireStatus(t, second, http.StatusOK)
	if first.Body.String() != second.Body.String() {
		t.Fatal("adoption retry changed retained identity", first.Body.String(), second.Body.String())
	}
	inventory := request(h, "GET", "/api/coordinator/tasks", "", admin)
	requireStatus(t, inventory, 200)
	var view plane.TaskInventory
	if e := json.Unmarshal(inventory.Body.Bytes(), &view); e != nil || len(view.Tasks) != 1 || view.Tasks[0].Spec.NativeTask != "native-task-one" || view.Tasks[0].Custodian.Session != original.ID {
		t.Fatal("native identity was not bound to its original broker", e, inventory.Body.String())
	}
	if launches.Load() != 1 || p.inputs.Load() != 0 || p.calls.Load() != 2 {
		t.Fatal("metadata adoption launched or messaged native work", launches.Load(), p.inputs.Load(), p.calls.Load())
	}
	for _, secret := range []string{p.key, p.repo} {
		if strings.Contains(inventory.Body.String(), secret) {
			t.Fatal("task inventory exposed a private key or source path")
		}
	}
}
