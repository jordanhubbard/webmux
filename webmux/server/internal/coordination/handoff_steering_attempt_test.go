package coordination

import (
	"encoding/json"
	"testing"
)

func TestHandoffSteeringReceiverClaimSurvivesRestartAndRetainsOneOutcome(t *testing.T) {
	h, d, source, ready, r, m := destinationJournalFixture(t)
	r, _, err := d.BeginDestinationPreparation(r.Node, r.Owner, r.ID, r.Revision)
	if err != nil {
		t.Fatal(err)
	}
	r, err = d.RecordDestinationPrepared(r.Node, r.Owner, r.ID, r.Revision, m, ready.Continuation)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := h.s.RecordHandoffDestinationReady(testNode, "owner", ready)
	if err != nil {
		t.Fatal(err)
	}
	start, err := h.s.AuthorizeHandoffDestinationStart(testNode, "owner", HandoffDestinationCommand{Request: "receiver-claim-start", Task: source.ID, ID: source.Handoff.ID, Revision: prepared.Task.Revision, Fence: source.Handoff.Fence, Continuation: ready.Continuation.Digest()})
	if err != nil {
		t.Fatal(err)
	}
	r, _, err = d.RetainDestinationStart(r.Node, r.Owner, r.ID, r.Revision, start.Task)
	if err != nil {
		t.Fatal(err)
	}
	running, err := h.s.RecordHandoffDestinationStarted(testNode, "owner", HandoffDestinationStarted{HandoffDestinationCommand: HandoffDestinationCommand{Request: "receiver-claim-running", Task: source.ID, ID: source.Handoff.ID, Revision: start.Task.Revision, Fence: source.Handoff.Fence, Continuation: ready.Continuation.Digest()}, Outcome: "postcondition_observed", Intent: ready.Continuation.Goal})
	if err != nil {
		t.Fatal(err)
	}
	task := running.Task
	o := HandoffNativeObservation{Task: task.ID, Handoff: task.Handoff.ID, ExecutionFence: task.Handoff.Fence, Continuation: ready.Continuation.Digest(), Goal: ready.Continuation.Goal, NativeStatus: "active", GoalStatus: "active", TurnStatus: "inProgress", ObservedAt: h.now}
	o.Goal.PausedTurnID = "turn-at-destination"
	lease := taskCommand(task, "receiver-claim-lease", "acquire")
	lease.Holder.Node = r.Node
	task = executeHandoffSteering(t, h, o, lease).Task
	p := taskCommand(task, "receiver-claim-prepare", "prepare")
	p.Dispatch = &TaskDispatch{ID: "receiver-one-attempt", Action: "steer", Target: task.Custodian, InputDigest: source.Spec.NativeRevision, NativeTurn: o.Goal.PausedTurnID}
	task = executeHandoffSteering(t, h, o, p).Task
	b := taskCommand(task, "receiver-claim-begin", "begin-dispatch")
	b.Record = task.Pending.ID
	task = executeHandoffSteering(t, h, o, b).Task
	r, err = d.ObserveDestinationAuthority(r.Node, r.Owner, r.ID, r.Revision, task)
	if err != nil {
		t.Fatal(err)
	}
	attempt, once, err := d.ClaimHandoffSteeringAttempt(r.Node, r.Owner, r.ID, r.Revision, task)
	if err != nil || !once {
		t.Fatal("first attempt", err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d = New(d.home)
	t.Cleanup(func() { d.Close() })
	retained, once, err := d.ClaimHandoffSteeringAttempt(r.Node, r.Owner, r.ID, r.Revision, task)
	if err != nil || once || len(retained.Evidence) != 0 {
		t.Fatal("restart replayed uncertain native input", err)
	}
	evidence := json.RawMessage(`{"outcome":"acknowledged","native_operation_id":"fixture-operation"}`)
	if err = d.RecordHandoffSteeringEvidence(r.Node, r.Owner, attempt, evidence); err != nil {
		t.Fatal(err)
	}
	if err = d.RecordHandoffSteeringEvidence(r.Node, r.Owner, attempt, json.RawMessage(`{"outcome":"not_attempted"}`)); err == nil {
		t.Fatal("later caller replaced native outcome")
	}
	saved, err := d.HandoffSteeringAttempt(r.Node, r.Owner, task.ID, task.Pending.ID)
	if err != nil || string(saved.Evidence) != string(evidence) {
		t.Fatal("lost retained outcome", err)
	}
	if _, err = d.HandoffSteeringAttempt(r.Node, "foreign-owner", task.ID, task.Pending.ID); err == nil {
		t.Fatal("foreign owner read attempt")
	}
}
