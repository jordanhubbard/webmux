package coordination

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	bolt "go.etcd.io/bbolt"
)

func handoffDestinationFixture(t *testing.T, stopped bool) (*harness, CoordinatorTask, HandoffDestinationReady) {
	t.Helper()
	h, proof, task := nativeRestartFixture(t)
	objective := strings.Repeat("e", 64)
	proof.NativeRevision = digest(marshalTaskScope(proof.NativeSession, proof.NativeTask, objective))
	task.Spec.NativeRevision = proof.NativeRevision
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Update(func(tx *bolt.Tx) error { return put(bucket(tx, "tasks"), task.ID, task) }); err != nil {
		t.Fatal(err)
	}
	begin := handoffInput(task)
	begin.AcceptancePolicy = strings.Repeat("a", 64)
	begun, err := h.s.BeginNativeHandoff(testNode, "owner", proof, begin)
	if err != nil {
		t.Fatal(err)
	}
	task = begun.Task
	sealed, err := h.s.RecordHandoffCheckpoint(testNode, "owner", HandoffCheckpoint{Request: "seal-destination-fixture", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Fence, Checkpoint: strings.Repeat("1", 64), GoalAccounting: strings.Repeat("2", 64)})
	if err != nil {
		t.Fatal(err)
	}
	task = sealed.Task
	if stopped {
		stopped, err := h.s.RecordHandoffStop(testNode, "owner", HandoffStop{Request: "stop-destination-fixture", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Fence, Checkpoint: task.Handoff.Checkpoint, Receipt: executiondomain.StopReceipt{Source: task.Handoff.Domain, VerifiedAt: h.now, Frozen: true, Verification: "pinned-cgroup-empty-after-manager-stop"}})
		if err != nil {
			t.Fatal(err)
		}
		task = stopped.Task
	}
	instance := strings.Repeat("f", 64)
	budget := int64(880)
	originalBudget := int64(1000)
	domain := task.Handoff.Domain
	domain.Unit = "webmux-work-" + strings.Repeat("8", 32) + ".service"
	domain.Group = "/private/" + domain.Unit
	domain.Invocation = strings.Repeat("9", 32)
	domain.Inode++
	c := HandoffContinuation{PriorTokens: 120, PriorSeconds: 30, OriginalBudget: &originalBudget, Ref: Ref{Node: task.Handoff.Destination.Node, Owner: "owner", Session: "codex:" + proof.NativeSession, Incarnation: instance[:32]}, Domain: domain, Goal: GoalResumeIntent{ThreadID: proof.NativeSession, GoalID: "goal:200", Revision: digest(marshalTaskScope(proof.NativeSession, "goal:200", objective)), NativeInstance: instance, ObjectiveSHA256: objective, TokenBudget: &budget}, Generation: 1, Accounting: strings.Repeat("3", 64)}
	return h, task, HandoffDestinationReady{Request: "ready-original-destination", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Fence, Destination: task.Handoff.Destination, Checkpoint: task.Handoff.Checkpoint, SourceAccounting: task.Handoff.GoalAccounting, Continuation: c}
}
func TestHandoffDestinationCustodyAndLostStartReplyRetainOriginalJob(t *testing.T) {
	h, original, in := handoffDestinationFixture(t, true)
	ready, err := h.s.RecordHandoffDestinationReady(testNode, "owner", in)
	if err != nil || ready.Status != "destination-ready" || ready.Task.Custodian != original.Custodian {
		t.Fatal("readiness moved custody", ready, err)
	}
	command := HandoffDestinationCommand{Request: "start-original-destination", Task: original.ID, ID: in.ID, Revision: ready.Task.Revision, Fence: ready.Task.Fence, Continuation: in.Continuation.Digest()}
	started, err := h.s.AuthorizeHandoffDestinationStart(testNode, "owner", command)
	if err != nil || started.Status != "start-once" || started.Task.Custodian != in.Continuation.Ref || !reflect.DeepEqual(started.Task.Spec, original.Spec) {
		t.Fatal("start replaced original job", started, err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	again, err := h.s.AuthorizeHandoffDestinationStart(testNode, "owner", command)
	if err != nil || again.Status != "handoff-retained" || !reflect.DeepEqual(again.Task, started.Task) {
		t.Fatal("lost start acknowledgement minted permit", again, err)
	}
	// Another request cannot issue a second start, even after its revision is fresh.
	changed := command
	changed.Request = "duplicate-native-start"
	changed.Revision = started.Task.Revision
	if _, err = h.s.AuthorizeHandoffDestinationStart(testNode, "owner", changed); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("new start request bypassed once guard", err)
	}
	state, err := h.s.NativeHandoffTask(testNode, "owner", original.ID)
	if err != nil || state.Handoff.State != "destination-start-pending" || state.Custodian != in.Continuation.Ref {
		t.Fatal("restart reverted execution custody", state, err)
	}
	proof := HandoffDestinationStarted{HandoffDestinationCommand: HandoffDestinationCommand{Request: "observe-original-start", Task: original.ID, ID: in.ID, Revision: state.Revision, Fence: state.Fence, Continuation: in.Continuation.Digest()}, Outcome: "postcondition_observed", Intent: in.Continuation.Goal}
	running, err := h.s.RecordHandoffDestinationStarted(testNode, "owner", proof)
	if err != nil || running.Task.Handoff.State != "destination-running" || running.Task.ID != original.ID || !reflect.DeepEqual(running.Task.Spec, original.Spec) {
		t.Fatal("native readback lost original scope", running, err)
	}
	rows, err := h.s.TaskInventory(testNode, "owner", original.Project, "", 100)
	if err != nil || len(rows.Tasks) != 1 {
		t.Fatal("continuation created another job", rows, err)
	}
}
func TestHandoffDestinationRefusesUnverifiedStopAndChangedReadiness(t *testing.T) {
	for _, kind := range []string{"no-stop", "checkpoint", "accounting", "receiver", "node", "owner", "thread", "incarnation", "source-domain", "objective", "revision", "generation", "fence", "budget", "negative-usage"} {
		t.Run(kind, func(t *testing.T) {
			h, original, in := handoffDestinationFixture(t, kind != "no-stop")
			switch kind {
			case "checkpoint":
				in.Checkpoint = strings.Repeat("4", 64)
			case "accounting":
				in.SourceAccounting = strings.Repeat("4", 64)
			case "receiver":
				in.Destination.Incarnation = strings.Repeat("4", 32)
			case "node":
				in.Continuation.Ref.Node = strings.Repeat("4", 32)
			case "owner":
				in.Continuation.Ref.Owner = "other"
			case "thread":
				in.Continuation.Goal.ThreadID = "another-thread"
			case "incarnation":
				in.Continuation.Goal.NativeInstance = original.Spec.NativeIncarnation
				in.Continuation.Ref.Incarnation = original.Spec.NativeIncarnation[:32]
			case "source-domain":
				in.Continuation.Domain = original.Handoff.Domain
			case "objective":
				in.Continuation.Goal.ObjectiveSHA256 = strings.Repeat("4", 64)
			case "revision":
				in.Continuation.Goal.Revision = strings.Repeat("4", 64)
			case "generation":
				in.Continuation.Generation = 0
			case "fence":
				in.Fence++
			case "budget":
				n := int64(1000)
				in.Continuation.Goal.TokenBudget = &n
			case "negative-usage":
				in.Continuation.PriorTokens = -1
			}
			if _, err := h.s.RecordHandoffDestinationReady(testNode, "owner", in); err == nil {
				t.Fatal("invalid destination proof accepted", kind)
			}
			retained, err := h.s.NativeHandoffTask(testNode, "owner", original.ID)
			if err != nil || retained.Custodian != original.Custodian || retained.Handoff.Continuation != nil {
				t.Fatal("failed readiness changed custody", retained, err)
			}
		})
	}
}

func TestHandoffDestinationCannotStartExhaustedOriginalBudget(t *testing.T) {
	h, original, in := handoffDestinationFixture(t, true)
	zero := int64(0)
	in.Continuation.PriorTokens = *in.Continuation.OriginalBudget
	in.Continuation.Goal.TokenBudget = &zero
	ready, err := h.s.RecordHandoffDestinationReady(testNode, "owner", in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.s.AuthorizeHandoffDestinationStart(testNode, "owner", HandoffDestinationCommand{Request: "exhausted-destination-start", Task: original.ID, ID: in.ID, Revision: ready.Task.Revision, Fence: ready.Task.Fence, Continuation: in.Continuation.Digest()})
	if !errors.Is(err, ErrTaskConflict) {
		t.Fatal("exhausted original budget admitted inference", err)
	}
	retained, err := h.s.NativeHandoffTask(testNode, "owner", original.ID)
	if err != nil || retained.Custodian != original.Custodian || retained.Handoff.State != "destination-ready" {
		t.Fatal("refused start moved custody", retained, err)
	}
}
