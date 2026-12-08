package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeerHandoffCommandsPullReceiverEvidenceAndRetainCustodyAcrossLostReplies(t *testing.T) {
	var mode atomic.Value
	mode.Store("valid")
	var proof atomic.Value
	var calls atomic.Int64
	p := peerPairHook(t, "owner", func(next http.Handler, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationHandoffReceiverPath {
			next.ServeHTTP(w, r)
			return
		}
		calls.Add(1)
		var q handoffSourceRequest
		if r.TLS == nil || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("isolated-snapshot-grant-", 3) || r.Header.Get("X-WebMux-Owner") != "owner" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Operation != "status" {
			w.WriteHeader(400)
			return
		}
		reply := proof.Load().(plane.HandoffReceiverSnapshot)
		switch mode.Load().(string) {
		case "forbidden":
			w.WriteHeader(403)
			return
		case "malformed":
			w.Write([]byte("invalid"))
			return
		case "wrong-task":
			reply.Task = strings.Repeat("f", 64)
		case "wrong-owner":
			reply.Owner = "foreign"
		case "wrong-goal":
			reply.Continuation.Goal.ThreadID = "foreign-thread"
		case "early-start":
			reply.Started = true
		}
		json.NewEncoder(w).Encode(reply)
	})
	p.mapOwner(t, "owner")
	requireStatus(t, request(p.ah, "PUT", "/api/servers/remote", directoryJSON(map[string]any{"name": "Remote", "url": p.tls.URL, "coordination_handoff": true}), token(t, p.a, "owner")), 204)
	peer := pinnedPeer(t, p.a)
	node, _ := p.a.coordinationNode()
	service := p.a.sessionCoord.service
	hash := func(v []byte) string { sum := sha256.Sum256(v); return hex.EncodeToString(sum[:]) }
	objective := strings.Repeat("e", 64)
	revision := func(goal string) string {
		raw, _ := json.Marshal([]any{"original-thread", goal, objective})
		return hash(raw)
	}
	binding := &plane.Binding{ID: "repository:handoff-command", Repository: "https://example.test/team/original.git", Worktree: "/work/original", Branch: "main", Source: "verified-git"}
	if _, err := service.PinTaskAuthority(node, "owner", binding.ID, node); err != nil {
		t.Fatal(err)
	}
	input := plane.NativeTaskInput{MemberInput: plane.MemberInput{Ref: plane.Ref{Node: node, Owner: "owner", Session: "codex:original-thread", Incarnation: strings.Repeat("a", 32)}, Active: true, ExecutionHost: node, Transport: "native-codex", Project: binding}, Runtime: "codex", NativeSession: "original-thread", NativeTask: "goal:100", NativeRevision: revision("goal:100"), NativeIncarnation: strings.Repeat("a", 64)}
	spec := plane.TaskSpec{Key: "original-task", Scope: "Retain original unfinished work and mandatory validation", Original: input.Ref, ExecutionHost: node, Transport: "native-codex", Runtime: "codex", NativeSession: input.NativeSession, NativeTask: input.NativeTask, NativeRevision: input.NativeRevision, NativeIncarnation: input.NativeIncarnation}
	registered, err := service.ExecuteNativeTask(node, "owner", input, plane.TaskCommand{ID: "register-peer-controller", Action: "register", Project: binding.ID, Spec: &spec})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := service.ExecuteNativeTask(node, "owner", input, plane.TaskCommand{ID: "lease-peer-controller", Action: "acquire", Project: binding.ID, Task: registered.Task.ID, Revision: registered.Task.Revision, Holder: plane.SteeringHolder{Node: node, Instance: "peer-handoff-controller"}, Seconds: 120})
	if err != nil {
		t.Fatal(err)
	}
	domain := executiondomain.Identity{Unit: "webmux-work-" + strings.Repeat("b", 32) + ".service", Invocation: strings.Repeat("c", 32), Boot: "source-boot", Device: 1, Inode: 2}
	domain.Group = "/private/" + domain.Unit
	route := plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}
	begin, err := service.BeginNativeHandoff(node, "owner", input, plane.HandoffBegin{DestinationRoute: route, AcceptancePolicy: strings.Repeat("d", 64), Command: plane.TaskCommand{ID: "begin-peer-controller", Action: "handoff", Project: binding.ID, Task: lease.Task.ID, Revision: lease.Task.Revision, Holder: lease.Task.Lease.Holder, Lease: lease.Task.Lease.ID, Fence: lease.Task.Fence}, ID: "peer-controller-original", Destination: plane.Ref{Node: peer.Identity.NodeID, Owner: "owner", Session: "reserved-receiver", Incarnation: strings.Repeat("d", 32)}, Domain: domain})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := service.RecordHandoffCheckpoint(node, "owner", plane.HandoffCheckpoint{Request: "seal-peer-controller", Task: begin.Task.ID, ID: begin.Task.Handoff.ID, Revision: begin.Task.Revision, Fence: begin.Task.Fence, Checkpoint: strings.Repeat("1", 64), GoalAccounting: strings.Repeat("2", 64)})
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := service.RecordHandoffStop(node, "owner", plane.HandoffStop{Request: "stop-peer-controller", Task: sealed.Task.ID, ID: sealed.Task.Handoff.ID, Revision: sealed.Task.Revision, Fence: sealed.Task.Fence, Checkpoint: sealed.Task.Handoff.Checkpoint, Receipt: executiondomain.StopReceipt{Source: domain, Frozen: true, VerifiedAt: time.Now().UTC(), Verification: "pinned-cgroup-empty-after-manager-stop"}})
	if err != nil {
		t.Fatal(err)
	}
	task := stopped.Task
	receipt := checkpoint.Receipt{Contract: checkpoint.Contract, SHA256: task.Handoff.Checkpoint, ManifestSHA256: strings.Repeat("3", 64), AccountingSHA256: task.Handoff.GoalAccounting, Bytes: 1024, Entries: 3, Binding: checkpoint.Binding{Task: task.ID, Owner: "owner", SourceNode: node, Thread: input.NativeSession, OriginalGoal: input.NativeTask, CurrentGoal: input.NativeTask, NativeRevision: input.NativeRevision, ScopeSHA256: input.NativeRevision, NativeIncarnation: input.NativeIncarnation}}
	snapshot := plane.HandoffSnapshot{Contract: plane.HandoffSnapshotContract, Task: task, Checkpoint: receipt}
	budget, originalBudget := int64(880), int64(1000)
	destDomain := domain
	destDomain.Unit = "webmux-work-" + strings.Repeat("f", 32) + ".service"
	destDomain.Group = "/private/" + destDomain.Unit
	destDomain.Invocation = strings.Repeat("e", 32)
	destDomain.Inode++
	c := plane.HandoffContinuation{PriorTokens: 120, PriorSeconds: 30, OriginalBudget: &originalBudget, Ref: plane.Ref{Node: peer.Identity.NodeID, Owner: "owner", Session: "codex:original-thread", Incarnation: strings.Repeat("f", 32)}, Domain: destDomain, Goal: plane.GoalResumeIntent{ThreadID: input.NativeSession, GoalID: "goal:200", Revision: revision("goal:200"), NativeInstance: strings.Repeat("f", 64), ObjectiveSHA256: objective, TokenBudget: &budget}, Generation: 1, Accounting: strings.Repeat("4", 64)}
	receiver := plane.HandoffReceiverSnapshot{Contract: plane.HandoffReceiverContract, Task: task.ID, Handoff: task.Handoff.ID, Fence: task.Fence, Node: peer.Identity.NodeID, Owner: "owner", State: "prepared", Checkpoint: receipt.SHA256, Accounting: receipt.AccountingSHA256, Continuation: c}
	if !receiver.Valid(task) {
		t.Fatal("invalid receiver fixture")
	}
	proof.Store(receiver)
	q := handoffSourceRequest{Operation: "ready", Task: task.ID, Handoff: task.Handoff.ID, Fence: task.Fence, Checkpoint: receipt.SHA256}
	settings, e := handoffpolicy.Load(p.a.store, "owner")
	if e != nil {
		t.Fatal(e)
	}
	_, e = handoffpolicy.Update(p.a.store, "owner", settings.Revision, handoffpolicy.Policy{Source: true, Peers: []string{peer.ID}, Validation: []handoffresult.Policy{{Contract: handoffresult.PolicyContract, Scope: task.Spec.NativeRevision, Seconds: 5, Checks: []handoffresult.Check{{Command: []string{"/usr/bin/true"}, BinarySHA256: strings.Repeat("a", 64)}}}}})
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	allow := func() error { return nil }
	for _, m := range []string{"forbidden", "malformed", "wrong-task", "wrong-owner", "wrong-goal", "early-start"} {
		mode.Store(m)
		if _, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow); err == nil {
			t.Fatal("unsafe readiness accepted", m)
		}
		fresh, err := service.NativeHandoffTask(node, "owner", task.ID)
		if err != nil || fresh.Handoff.State != "source-stopped" || fresh.Custodian != task.Custodian {
			t.Fatal("failed observation changed custody", m, err)
		}
	}
	mode.Store("valid")
	snapshot, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow)
	if err != nil || snapshot.Task.Handoff.State != "destination-ready" || snapshot.Task.Custodian != task.Custodian {
		t.Fatal("ready transition", err)
	}
	baseline := calls.Load()
	readyRevision := snapshot.Task.Revision
	snapshot, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow)
	if err != nil || snapshot.Task.Revision != readyRevision || calls.Load() != baseline {
		t.Fatal("lost ready reply replayed work", err)
	}
	q.Operation = "authorize"
	snapshot, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow)
	if err != nil || snapshot.Task.Handoff.State != "destination-start-pending" || snapshot.Task.Custodian != c.Ref || !reflect.DeepEqual(snapshot.Task.Spec, task.Spec) {
		t.Fatal("original custody transfer", err)
	}
	// Drop the reply and reconstruct the request from durable source state.
	durable, err := service.NativeHandoffTask(node, "owner", task.ID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Task = durable
	baseline = calls.Load()
	again, err := p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow)
	if err != nil || again.Task.Revision != snapshot.Task.Revision || calls.Load() != baseline {
		t.Fatal("lost authorization reply issued another transition", err)
	}
	q.Operation = "running"
	receiver.State = "start-pending"
	receiver.Started = false
	proof.Store(receiver)
	if _, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow); err == nil {
		t.Fatal("unobserved native start accepted")
	}
	receiver.Started = true
	proof.Store(receiver)
	snapshot, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow)
	if err != nil || snapshot.Task.Handoff.State != "destination-running" {
		t.Fatal("observed start", err)
	}
	baseline = calls.Load()
	revisionBefore := snapshot.Task.Revision
	snapshot, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, allow)
	if err != nil || snapshot.Task.Revision != revisionBefore || calls.Load() != baseline {
		t.Fatal("running replay changed original task", err)
	}
	if _, err = p.a.advancePeerHandoff(ctx, "owner", snapshot, q, func() error { return plane.ErrUnauthorized }); err == nil {
		t.Fatal("revoked command read retained authority")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	proven := map[string]bool{}
	for _, v := range p.paths {
		if v.path == nodeIdentityPath && !v.bearer {
			proven[v.address] = true
		}
		if v.path == coordinationHandoffReceiverPath && v.bearer && !proven[v.address] {
			t.Fatal("receiver proof request exposed credential before same-channel identity")
		}
	}

}
