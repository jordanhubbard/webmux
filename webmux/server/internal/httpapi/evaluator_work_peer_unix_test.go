//go:build darwin || linux

package httpapi

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func peerPlacementFixture(t *testing.T) (*nativeCodexHTTPFixture, *peerAdmissionHTTPFixture, plane.WorkAssignment, evaluator.Observation) {
	t.Helper()
	src := newNativeCodexHTTPFixture(t)
	node, _ := src.s.coordinationNode()
	dest := newPeerAdmissionHTTPFixture(t, node)
	directory := filepath.Join(t.TempDir(), "source")
	coordinationGit(t, dest.process.repo, "worktree", "add", "--detach", directory, "HEAD")
	src.taskCwd.Store(directory)
	src.profile.AllowMessages = true
	if err := src.s.store.WriteConfig("codex-runtime.yaml", src.profile); err != nil {
		t.Fatal(err)
	}
	admin := token(t, src.s, "owner")
	requireStatus(t, request(src.handler, "POST", "/api/coordinator/task-authorities", `{"session_id":"codex:public-one","authority_server_id":"local"}`, admin), 200)
	proposal := coordinatorWorkProposal{Session: "codex:public-one", Key: "peer-independent-case", Scope: "Inspect this independent committed case and preserve all original validation.", Needs: plane.WorkNeeds{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUMillis: 1, MemoryBytes: 1}}
	w := request(src.handler, "POST", "/api/coordinator/assignments", directoryJSON(proposal), admin)
	requireStatus(t, w, 200)
	var a plane.WorkAssignment
	if json.Unmarshal(w.Body.Bytes(), &a) != nil {
		t.Fatal(w.Body.String())
	}
	if _, err := dest.f.s.sessionCoord.service.PinTaskAuthority(dest.node, "owner", a.Project, node); err != nil {
		t.Fatal(err)
	}
	d, err := dest.f.s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	for i := range d.Grants {
		if d.Grants[i].ID == "work-source" {
			d.Grants[i].SourceNode = node
			d.Grants[i].SourceOwner = "owner"
		}
	}
	federationConfig(t, dest.f.s, d)
	src.s.peerRoots = x509.NewCertPool()
	src.s.peerRoots.AddCert(dest.tls.Certificate())
	d, err = src.s.serverDirectory()
	if err != nil {
		t.Fatal(err)
	}
	d.Servers = append(d.Servers, serverPeer{ID: "destination", Name: "Destination", URL: dest.tls.URL, Credential: dest.secret})
	federationConfig(t, src.s, d)
	requireStatus(t, request(src.handler, "POST", "/api/servers/destination/verify-identity", "{}", admin), 204)
	requireStatus(t, request(src.handler, "PUT", "/api/servers/destination", directoryJSON(map[string]any{"name": "Destination", "url": dest.tls.URL, "coordination_owner": "owner", "coordination_work": true}), admin), 204)
	hw := dest.f.s.hardware.Sample(context.Background(), dest.f.s.store.Home)
	if hw.CPU.Utilization.Value == nil {
		time.Sleep(10100 * time.Millisecond)
		hw = dest.f.s.hardware.Sample(context.Background(), dest.f.s.store.Home)
	}
	if !hw.Fresh(time.Now()) || hw.CPU.Utilization.Value == nil {
		t.Fatal("fresh destination hardware unavailable")
	}
	if err = src.s.maintainSessionCoordination(context.Background()); err != nil {
		t.Fatal(err)
	}
	obs := src.s.workPlacementObservations(context.Background(), "owner", map[string]uint64{})
	if len(obs) != 1 || !obs[0].CanSteer {
		t.Fatalf("eligible peer missing: %d observations", len(obs))
	}
	for _, private := range []string{dest.nativeID, dest.invocation, dest.secret, dest.process.repo} {
		if strings.Contains(obs[0].Evidence, private) || strings.Contains(obs[0].Binding, private) {
			t.Fatal("remote candidate leaked private worker context")
		}
	}
	return src, dest, a, obs[0]
}

func placePeerFixture(t *testing.T, src *nativeCodexHTTPFixture, o evaluator.Observation) (string, error) {
	t.Helper()
	src.s.operation.effects.RLock()
	defer src.s.operation.effects.RUnlock()
	return src.s.placeObservedWork(context.Background(), "owner", o, func() error { return nil })
}

func TestObservedPeerPlacementAdmitsDeliversAndReturnsOriginalSourceNotice(t *testing.T) {
	src, dest, a, o := peerPlacementFixture(t)
	// Ordinary metric/snapshot refresh must not invalidate unchanged opt-in.
	if err := src.s.maintainSessionCoordination(context.Background()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.SourceWorktree, "in-progress.txt")
	if err := os.WriteFile(path, []byte("source edits remain local"), 0600); err != nil {
		t.Fatal(err)
	}
	detail, err := placePeerFixture(t, src, o)
	if err != nil {
		t.Fatal(detail, err)
	}
	node, _ := src.s.coordinationNode()
	selected, err := src.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
	if err != nil || selected.State != "admitted" || selected.PeerExecution == nil || selected.Native != nil {
		t.Fatal(selected, err)
	}
	destination, err := dest.f.s.sessionCoord.service.WorkAssignment(dest.node, "owner", selected.PeerExecution.Envelope.DestinationID())
	if err != nil || destination.State != "admitted" || destination.PeerOrigin == nil || destination.Native == nil {
		t.Fatal(destination, err)
	}
	dest.f.steerThreadID.Store(destination.Native.Session)
	dest.f.s.maintainPeerWorkDeliveries(context.Background())
	destination, err = dest.f.s.sessionCoord.service.WorkAssignment(dest.node, "owner", destination.ID)
	if err != nil || destination.DeliveryState != "acknowledged" || destination.DeliveryInput != o.ActionInput {
		t.Fatal("native delivery differed from model-bound input", destination, err)
	}
	for _, action := range []string{"acknowledge", "running", "result"} {
		r := plane.WorkReport{Request: "peer-observed-" + action, Assignment: destination.ID, Fence: destination.Fence, Action: action}
		if action == "result" {
			r.Text = "Untrusted candidate result; original source must independently validate."
		}
		requireStatus(t, dest.callAgent("/assignments/report", r), 200)
	}
	dest.f.taskGoalStatus.Store("complete")
	dest.f.taskTurnStatus.Store("completed")
	dest.f.statusType.Store("idle")
	dest.f.s.maintainWorkCompletion(context.Background())
	src.taskGoalStatus.Store("blocked")
	src.statusType.Store("idle")
	src.s.maintainPeerWorkReceipts(context.Background())
	selected, err = src.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
	if err != nil || selected.State != "completed" || selected.StopEvidence == "" || selected.Acceptance != nil {
		t.Fatal(selected, err)
	}
	src.s.maintainWorkResultNotices(context.Background())
	src.queuedMu.Lock()
	count := len(src.steered)
	src.queuedMu.Unlock()
	if count != 0 {
		t.Fatal("result notice resumed blocked source")
	}
	src.taskGoalStatus.Store("active")
	src.statusType.Store("active")
	src.s.maintainWorkResultNotices(context.Background())
	src.s.maintainWorkResultNotices(context.Background())
	selected, err = src.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
	if err != nil || selected.SourceNotice == nil || selected.SourceNotice.State != "acknowledged" || selected.Acceptance != nil || strings.Contains(selected.SourceNotice.Input, selected.Result) {
		t.Fatal(selected, err)
	}
	src.queuedMu.Lock()
	count = len(src.steered)
	src.queuedMu.Unlock()
	if count != 1 {
		t.Fatal("original source notification replayed", count)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "source edits remain local" {
		t.Fatal("delegation changed original worktree", err)
	}
	for _, method := range append(src.methods(), dest.f.methods()...) {
		if method == "turn/start" || method == "thread/goal/set" || method == "thread/resume" {
			t.Fatal("delegation started or replaced a native goal", method)
		}
	}
	tasks, err := dest.f.s.sessionCoord.service.TaskInventory(dest.node, "owner", a.Project, "", 100)
	if err != nil || len(tasks.Tasks) != 0 || len(tasks.Authorities) != 1 || tasks.Authorities[0].Node != node {
		t.Fatal("destination took source project authority", tasks, err)
	}
	if dest.process.inputs.Load() != 0 {
		t.Fatal("remote work used terminal paste")
	}
}

func TestObservedPeerPlacementRefusesInvalidatedChoiceBeforeOutboxOrAdmission(t *testing.T) {
	for _, reason := range []string{"legacy-delivery", "stale-view", "replaced-offer", "withdraw-and-restore", "changed-source-goal", "changed-source-commit", "altered-native-input", "different-owner", "terminal"} {
		t.Run(reason, func(t *testing.T) {
			src, dest, a, o := peerPlacementFixture(t)
			owner := "owner"
			switch reason {
			case "legacy-delivery", "stale-view", "replaced-offer":
				cache := &src.s.sessionCoord.peers
				cache.mu.Lock()
				for key, view := range cache.values {
					if view.Project != a.Project || view.Snapshot == nil || view.Snapshot.Work == nil {
						continue
					}
					p := *view.Snapshot
					work := *p.Work
					work.Offers = append([]plane.PeerWorkOffer{}, work.Offers...)
					p.Work = &work
					view.Snapshot = &p
					switch reason {
					case "legacy-delivery":
						work.NativeDelivery = ""
					case "stale-view":
						view.State = "stale"
					case "replaced-offer":
						work.Offers[0].Revision++
					}
					cache.values[key] = view
				}
				cache.mu.Unlock()
			case "withdraw-and-restore":
				for _, enabled := range []bool{false, true} {
					requireStatus(t, request(src.handler, "PUT", "/api/servers/destination", directoryJSON(map[string]any{"name": "Destination", "url": dest.tls.URL, "coordination_owner": "owner", "coordination_work": enabled}), token(t, src.s, "owner")), 204)
				}
				if err := src.s.maintainSessionCoordination(context.Background()); err != nil {
					t.Fatal(err)
				}
			case "changed-source-goal":
				src.taskGoalCreation.Store(200)
			case "changed-source-commit":
				path := filepath.Join(a.SourceWorktree, "next-commit.txt")
				if err := os.WriteFile(path, []byte("new committed baseline"), 0600); err != nil {
					t.Fatal(err)
				}
				coordinationGit(t, a.SourceWorktree, "add", "next-commit.txt")
				coordinationGit(t, a.SourceWorktree, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-m", "new input baseline")
			case "altered-native-input":
				o.ActionInput += "\nUnbound instruction."
			case "different-owner":
				owner = "other"
			case "terminal":
				requireStatus(t, request(src.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, token(t, src.s, "owner")), 200)
			}
			before := dest.reads.Load()
			src.s.operation.effects.RLock()
			_, err := src.s.placeObservedWork(context.Background(), owner, o, func() error { return nil })
			src.s.operation.effects.RUnlock()
			if err == nil {
				t.Fatal("invalidated choice selected a destination", reason)
			}
			if reason == "terminal" {
				requireStatus(t, request(src.handler, "PUT", "/api/operation-mode", `{"mode":"coordinator"}`, token(t, src.s, "owner")), 200)
			}
			node, _ := src.s.coordinationNode()
			current, e := src.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
			if e != nil || current.State != "proposed" || current.PeerExecution != nil {
				t.Fatal("refusal created a retained route", current, e)
			}
			view, e := dest.f.s.sessionCoord.service.WorkInventory(dest.node, "owner", "", "", 100)
			if e != nil || len(view.Assignments) != 0 || dest.reads.Load() != before || dest.process.inputs.Load() != 0 {
				t.Fatal("refusal reached destination worker/admission", view, e)
			}
		})
	}
}

func TestObservedPeerPlacementLostAdmissionReplyRecoversWithoutNewSelection(t *testing.T) {
	src, dest, a, o := peerPlacementFixture(t)
	var admits atomic.Int64
	var lose atomic.Bool
	lose.Store(true)
	dest.exchangeHook.Store(func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 32769))
		if err != nil {
			t.Error(err)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		var input peerWorkExchange
		if json.Unmarshal(data, &input) != nil {
			t.Error("invalid fixture exchange")
			return
		}
		if input.Operation != "admit" {
			next.ServeHTTP(w, r)
			return
		}
		admits.Add(1)
		recorded := httptest.NewRecorder()
		next.ServeHTTP(recorded, r)
		if recorded.Code == 200 && lose.CompareAndSwap(true, false) {
			connection, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = connection.Close()
			return
		}
		for k, vs := range recorded.Header() {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(recorded.Code)
		_, _ = w.Write(recorded.Body.Bytes())
	})
	_, err := placePeerFixture(t, src, o)
	if err == nil {
		t.Fatal("lost admission reply was claimed successful")
	}
	node, _ := src.s.coordinationNode()
	pending, err := src.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
	if err != nil || pending.PeerExecution == nil || !pending.PeerExecution.Attempted || pending.PeerExecution.Transport != "uncertain" {
		t.Fatal(pending, err)
	}
	if err = src.s.sessionCoord.service.Close(); err != nil {
		t.Fatal(err)
	}
	src.s.sessionCoord.service = plane.New(src.s.store.Home)
	src.s.sessionCoord.service.Policy = src.s.coordinatorEnabled
	src.taskGoalStatus.Store("blocked")
	src.statusType.Store("idle")
	before := dest.reads.Load()
	for i := 0; i < 2; i++ {
		src.s.maintainPeerWorkReceipts(context.Background())
	}
	recovered, err := src.s.sessionCoord.service.WorkAssignment(node, "owner", a.ID)
	if err != nil || recovered.State != "admitted" || recovered.PeerExecution.Envelope != pending.PeerExecution.Envelope || recovered.PeerExecution.Route != pending.PeerExecution.Route {
		t.Fatal(recovered, err)
	}
	if admits.Load() != 1 || dest.reads.Load() != before {
		t.Fatal("readback repeated admission or worker probing", admits.Load(), dest.reads.Load(), before)
	}
	view, err := dest.f.s.sessionCoord.service.WorkInventory(dest.node, "owner", "", "", 100)
	if err != nil || len(view.Assignments) != 1 || view.Assignments[0].ID != pending.PeerExecution.Envelope.DestinationID() {
		t.Fatal(view, err)
	}
	for _, m := range src.methods() {
		if m == "turn/start" || m == "thread/goal/set" || m == "turn/steer" {
			t.Fatal("recovery steered or resumed blocked source", m)
		}
	}
}
