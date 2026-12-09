//go:build darwin || linux

package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

func TestPeerHandoffFinalResultBoundedPinnedVerifiedAndNonOverwriting(t *testing.T) {
	var mode atomic.Value
	mode.Store("valid")
	var projection atomic.Value
	var archive atomic.Value
	var calls atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationHandoffReceiverPath {
			next.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		var q handoffSourceRequest
		if r.TLS == nil || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("isolated-snapshot-grant-", 3) || json.NewDecoder(r.Body).Decode(&q) != nil || !q.valid() {
			w.WriteHeader(403)
			return
		}
		final := projection.Load().(plane.HandoffFinalSnapshot)
		if mode.Load().(string) == "forbidden" {
			w.WriteHeader(403)
			return
		}
		if q.Operation == "result" {
			switch mode.Load().(string) {
			case "owner":
				final.Owner = "foreign"
			case "task":
				final.Task = strings.Repeat("a", 64)
			case "accounting":
				final.Result.TotalTokens = final.Result.Tokens
			case "native":
				final.Result.Goal.NativeInstance = strings.Repeat("a", 64)
			case "purpose":
				final.Capsule.Binding.Purpose = ""
			case "oversized":
				w.Write([]byte(strings.Repeat(" ", (64<<10)+1)))
				return
			}
			json.NewEncoder(w).Encode(final)
			return
		}
		if q.Operation != "result-capsule" {
			w.WriteHeader(400)
			return
		}
		data := append([]byte(nil), archive.Load().([]byte)...)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("X-WebMux-Checkpoint-SHA256", final.Capsule.SHA256)
		switch mode.Load().(string) {
		case "hash":
			data[len(data)/2] ^= 1
		case "header":
			w.Header().Set("X-WebMux-Checkpoint-SHA256", strings.Repeat("a", 64))
		case "truncated":
			data = data[:len(data)/2]
		}
		w.Write(data)
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": true}), token(t, p.a, "owner")), 204)
	peer := pinnedPeer(t, p.a)
	local, _ := p.a.coordinationNode()
	fixture := plane.New(t.TempDir())
	defer fixture.Close()
	task := reserveRoutingDestination(t, fixture, "result-thread").Source
	task.Authority = local
	task.Spec.Original.Node = local
	task.Handoff.Source = task.Spec.Original
	h := task.Handoff
	h.Destination.Node = peer.Identity.NodeID
	h.DestinationRoute = plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}
	objective := "Complete the original task and preserve its validation."
	hash := func(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
	revision := func(goal string) string {
		raw, _ := json.Marshal([]any{task.Spec.NativeSession, goal, hash([]byte(objective))})
		return hash(raw)
	}
	task.Spec.NativeRevision = revision(task.Spec.NativeTask)
	domain := executiondomain.Identity{Unit: "webmux-work-" + strings.Repeat("9", 32) + ".service", Invocation: strings.Repeat("8", 32), Boot: "destination-boot", Device: 1, Inode: 2}
	domain.Group = "/private/" + domain.Unit
	c := plane.HandoffContinuation{PriorTokens: 22, PriorSeconds: 3, Ref: plane.Ref{Node: peer.Identity.NodeID, Owner: "owner", Session: "codex:" + task.Spec.NativeSession, Incarnation: strings.Repeat("7", 32)}, Domain: domain, Goal: plane.GoalResumeIntent{ThreadID: task.Spec.NativeSession, GoalID: "goal:200", Revision: revision("goal:200"), NativeInstance: strings.Repeat("7", 64), ObjectiveSHA256: hash([]byte(objective))}, Generation: 1, Accounting: strings.Repeat("6", 64)}
	h.Continuation = &c
	h.State = "destination-running"
	task.Custodian = c.Ref
	work, home, store, destination := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{work, home, store, destination} {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	rollout := "sessions/2026/12/08/rollout-final.jsonl"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(home, rollout)), 0700); err != nil {
		t.Fatal(err)
	}
	metadata, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]any{"id": task.Spec.NativeSession, "cwd": work}})
	if err := os.WriteFile(filepath.Join(home, rollout), append(metadata, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "result.txt"), []byte("original result\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(work)
	binding := checkpoint.Binding{Purpose: checkpoint.ResultPurpose, Task: task.ID, Owner: "owner", SourceNode: peer.Identity.NodeID, Thread: task.Spec.NativeSession, OriginalGoal: task.Spec.NativeTask, CurrentGoal: c.Goal.GoalID, NativeRevision: c.Goal.Revision, NativeIncarnation: c.Goal.NativeInstance, ScopeSHA256: task.Spec.NativeRevision}
	accounting := checkpoint.Accounting{Generation: 1, PreviousCheckpoint: h.Checkpoint, PriorTokens: 22, PriorSeconds: 3, Original: checkpoint.Goal{Thread: task.Spec.NativeSession, Created: 100, Objective: objective, Status: "paused", Tokens: 22, Seconds: 3}, Current: checkpoint.Goal{Thread: task.Spec.NativeSession, Created: 200, Objective: objective, Status: "complete", Tokens: 44, Seconds: 7}}
	allow := func() error { return nil }
	ctx := context.Background()
	capsule, err := checkpoint.Capture(ctx, store, checkpoint.Source{Directory: work, ExpectedDirectory: info, NativeHome: home, Rollout: rollout, Binding: binding, Accounting: accounting}, allow)
	if err != nil {
		t.Fatal(err)
	}
	goal := c.Goal
	goal.PausedTurnID = "completed-turn"
	result := plane.HandoffResult{Goal: goal, GoalStatus: "complete", NativeStatus: "idle", TurnStatus: "completed", NativeObservedAt: time.Now().UTC(), Tokens: 44, Seconds: 7, TotalTokens: 66, TotalSeconds: 10, Checkpoint: capsule.Receipt.SHA256, Accounting: capsule.Receipt.AccountingSHA256, Stop: executiondomain.StopReceipt{Source: domain, Frozen: true, VerifiedAt: time.Now().UTC(), Verification: "pinned-cgroup-empty-after-manager-stop"}}
	final := plane.HandoffFinalSnapshot{Contract: plane.HandoffFinalContract, Task: task.ID, Handoff: h.ID, Fence: task.Fence, Node: peer.Identity.NodeID, Owner: "owner", SourceCheckpoint: h.Checkpoint, Continuation: c.Digest(), Result: result, Capsule: capsule.Receipt}
	if !final.Valid(task) {
		t.Fatal("invalid final fixture")
	}
	data, err := os.ReadFile(capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	projection.Store(final)
	archive.Store(data)
	for _, m := range []string{"owner", "task", "accounting", "native", "purpose", "oversized", "forbidden"} {
		mode.Store(m)
		if _, err = p.a.fetchHandoffResult(ctx, "owner", task, allow); err == nil {
			t.Fatal("unsafe final snapshot", m)
		}
	}
	mode.Store("valid")
	if _, err = p.a.fetchHandoffResult(ctx, "owner", task, allow); err != nil {
		t.Fatal("valid final snapshot", err)
	}
	h.Result = &result
	h.State = "result-ready"
	for _, m := range []string{"hash", "header", "truncated", "forbidden"} {
		mode.Store(m)
		if _, err = p.a.importHandoffResult(ctx, "owner", task, final, destination, allow); err == nil {
			t.Fatal("unsafe result transfer", m)
		}
	}
	mode.Store("valid")
	imported, err := p.a.importHandoffResult(ctx, "owner", task, final, destination, allow)
	if err != nil {
		t.Fatal("valid result import", err)
	}
	before := calls.Load()
	if _, err = p.a.importHandoffResult(ctx, "owner", task, final, destination, allow); err != nil || calls.Load() != before {
		t.Fatal("lost import reply downloaded again", err)
	}
	if err = os.WriteFile(filepath.Join(imported.Workspace, "result.txt"), []byte("post-validation changes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = p.a.importHandoffResult(ctx, "owner", task, final, destination, allow); err == nil || calls.Load() != before {
		t.Fatal("changed result overwritten or re-fetched", err)
	}
	if _, err = p.a.fetchHandoffResult(ctx, "owner", task, func() error { return plane.ErrUnauthorized }); err == nil || calls.Load() != before {
		t.Fatal("revoked authority fetched result", err)
	}
}
