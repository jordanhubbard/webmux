package coordination

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

func finalProjection(task CoordinatorTask) HandoffFinalSnapshot {
	h := task.Handoff
	c := h.Continuation
	goal := c.Goal
	goal.PausedTurnID = "final-turn"
	result := HandoffResult{Goal: goal, GoalStatus: "complete", NativeStatus: "idle", TurnStatus: "completed", NativeObservedAt: task.Updated, Tokens: 44, Seconds: 7, TotalTokens: c.PriorTokens + 44, TotalSeconds: c.PriorSeconds + 7, Checkpoint: strings.Repeat("4", 64), Accounting: strings.Repeat("5", 64), Stop: executiondomain.StopReceipt{Source: c.Domain, Frozen: true, VerifiedAt: task.Updated.Add(time.Second), Verification: "pinned-cgroup-empty-after-manager-stop"}}
	return HandoffFinalSnapshot{Contract: HandoffFinalContract, Task: task.ID, Handoff: h.ID, Fence: task.Fence, Node: h.Destination.Node, Owner: task.Owner, SourceCheckpoint: h.Checkpoint, Continuation: c.Digest(), Result: result, Capsule: checkpoint.Receipt{Contract: checkpoint.Contract, SHA256: result.Checkpoint, AccountingSHA256: result.Accounting, ManifestSHA256: strings.Repeat("6", 64), Bytes: 10240, Entries: 5, Binding: checkpoint.Binding{Purpose: checkpoint.ResultPurpose, Task: task.ID, Owner: task.Owner, SourceNode: h.Destination.Node, Thread: task.Spec.NativeSession, OriginalGoal: task.Spec.NativeTask, CurrentGoal: goal.GoalID, NativeRevision: goal.Revision, NativeIncarnation: goal.NativeInstance, ScopeSHA256: task.Spec.NativeRevision}}}
}
func TestFinalProjectionRejectsForeignResultAndResetAccounting(t *testing.T) {
	h, original, _ := handoffResultFixture(t)
	task, err := h.s.NativeHandoffTask(testNode, "owner", original.ID)
	if err != nil {
		t.Fatal(err)
	}
	good := finalProjection(task)
	if !good.Valid(task) {
		t.Fatal("valid final projection rejected")
	}
	for _, kind := range []string{"authority", "task", "handoff", "fence", "source-checkpoint", "continuation", "scope", "purpose", "accounting", "total", "budget", "native", "stop", "size", "entries", "retained-result"} {
		t.Run(kind, func(t *testing.T) {
			bad := good
			switch kind {
			case "authority":
				bad.Node = testNode
			case "task":
				bad.Task = strings.Repeat("a", 64)
			case "handoff":
				bad.Handoff += "other"
			case "fence":
				bad.Fence++
			case "source-checkpoint":
				bad.SourceCheckpoint = strings.Repeat("a", 64)
			case "continuation":
				bad.Continuation = strings.Repeat("a", 64)
			case "scope":
				bad.Capsule.Binding.ScopeSHA256 = strings.Repeat("a", 64)
			case "purpose":
				bad.Capsule.Binding.Purpose = ""
			case "accounting":
				bad.Capsule.AccountingSHA256 = strings.Repeat("a", 64)
			case "total":
				bad.Result.TotalTokens = bad.Result.Tokens
			case "budget":
				budget := int64(999)
				bad.Result.Goal.TokenBudget = &budget
			case "native":
				bad.Result.Goal.NativeInstance = strings.Repeat("a", 64)
			case "stop":
				bad.Result.Stop.Frozen = false
			case "size":
				bad.Capsule.Bytes = 2<<30 + 1
			case "entries":
				bad.Capsule.Entries = 65537
			case "retained-result":
				other := good.Result
				other.Tokens++
				task.Handoff.Result = &other
				defer func() { task.Handoff.Result = nil }()
			}
			if bad.Valid(task) {
				t.Fatal("changed final projection accepted")
			}
		})
	}
}
func TestDestinationFinalizationFencesBeforeOnceCaptureAndNeverReopens(t *testing.T) {
	h, d, source, ready, r, m := destinationJournalFixture(t)
	r, _, err := d.BeginDestinationPreparation(r.Node, r.Owner, r.ID, r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	r, err = d.RecordDestinationPrepared(r.Node, r.Owner, r.ID, r.Revision, m, ready.Continuation)
	if err != nil {
		t.Fatal(err)
	}
	sr, err := h.s.RecordHandoffDestinationReady(testNode, "owner", ready)
	if err != nil {
		t.Fatal(err)
	}
	start, err := h.s.AuthorizeHandoffDestinationStart(testNode, "owner", HandoffDestinationCommand{Request: "final-start", Task: source.ID, ID: source.Handoff.ID, Revision: sr.Task.Revision, Fence: source.Fence, Continuation: ready.Continuation.Digest()})
	if err != nil {
		t.Fatal(err)
	}
	r, _, err = d.RetainDestinationStart(r.Node, r.Owner, r.ID, r.Revision, start.Task)
	if err != nil {
		t.Fatal(err)
	}
	// Complete-before-running-ack is legitimate; no fabricated start report.
	final := finalProjection(start.Task)
	if _, err = d.RecordDestinationFinal(r.Node, r.Owner, r.ID, r.Revision, final); err == nil {
		t.Fatal("capture bypassed durable fence/permit")
	}
	r, err = d.BeginDestinationFinalization(r.Node, r.Owner, r.ID, r.Revision)
	if err != nil || r.Published() || d.ManagedExecutionWritable(m) == nil {
		t.Fatal("routing not fenced", err)
	}
	if _, err = d.RecordDestinationFinal(r.Node, r.Owner, r.ID, r.Revision, final); err == nil {
		t.Fatal("capture without once permit")
	}
	r, once, err := d.ClaimDestinationFinalCapture(r.Node, r.Owner, r.ID, r.Revision)
	if err != nil || !once {
		t.Fatal("capture permit", err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d = New(d.home)
	t.Cleanup(func() { d.Close() })
	if _, once, err = d.ClaimDestinationFinalCapture(r.Node, r.Owner, r.ID, r.Revision); err != nil || once {
		t.Fatal("capture permit replayed after restart", err)
	}
	r, err = d.RecordDestinationFinal(r.Node, r.Owner, r.ID, r.Revision, final)
	if err != nil || r.State != "result-sealed" {
		t.Fatal("sealed result", err)
	}
	again, err := d.RecordDestinationFinal(r.Node, r.Owner, r.ID, 1, final)
	if err != nil || !reflect.DeepEqual(again, r) {
		t.Fatal("lost final reply", err)
	}
	changed := final
	changed.Result.TotalTokens++
	if _, err = d.RecordDestinationFinal(r.Node, r.Owner, r.ID, r.Revision, changed); err == nil {
		t.Fatal("replaced sealed result")
	}
	recorded, err := h.s.RecordHandoffResult(testNode, "owner", HandoffResultRecord{HandoffDestinationCommand: HandoffDestinationCommand{Request: "final-pending-result", Task: source.ID, ID: source.Handoff.ID, Revision: start.Task.Revision, Fence: source.Fence, Continuation: ready.Continuation.Digest()}, Result: final.Result})
	if err != nil {
		t.Fatal(err)
	}
	r, err = d.ObserveDestinationAuthority(r.Node, r.Owner, r.ID, r.Revision, recorded.Task)
	if err != nil || r.State != "closed" || r.Final == nil {
		t.Fatal("closed result", err)
	}
	if _, once, err = d.ClaimDestinationFinalCapture(r.Node, r.Owner, r.ID, r.Revision); err != nil || once {
		t.Fatal("closed capture replay", err)
	}
	reopened := recorded.Task
	next := *recorded.Task.Handoff
	reopened.Handoff = &next
	reopened.Revision++
	reopened.Handoff.State = "destination-running"
	reopened.Handoff.Result = nil
	if _, err = d.ObserveDestinationAuthority(r.Node, r.Owner, r.ID, r.Revision, reopened); err == nil {
		t.Fatal("finalized worker reopened")
	}
}
