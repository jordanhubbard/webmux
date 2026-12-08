package coordination

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func handoffSteeringFixture(t *testing.T) (*harness, CoordinatorTask, HandoffNativeObservation) {
	t.Helper()
	h, original, _ := handoffResultFixture(t)
	task, err := h.s.NativeHandoffTask(testNode, "owner", original.ID)
	if err != nil {
		t.Fatal(err)
	}
	started, err := h.s.RecordHandoffDestinationStarted(testNode, "owner", HandoffDestinationStarted{HandoffDestinationCommand: HandoffDestinationCommand{Request: "running-steering-fixture", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Handoff.Fence, Continuation: task.Handoff.Continuation.Digest()}, Outcome: "postcondition_observed", Intent: task.Handoff.Continuation.Goal})
	if err != nil {
		t.Fatal(err)
	}
	task = started.Task
	goal := task.Handoff.Continuation.Goal
	goal.PausedTurnID = "continuation-turn-one"
	o := HandoffNativeObservation{Task: task.ID, Handoff: task.Handoff.ID, ExecutionFence: task.Handoff.Fence, Continuation: task.Handoff.Continuation.Digest(), Goal: goal, NativeStatus: "active", GoalStatus: "active", TurnStatus: "inProgress", ObservedAt: h.now}
	if !o.ValidFor(task) {
		t.Fatal("fixture invalid")
	}
	return h, task, o
}
func executeHandoffSteering(t *testing.T, h *harness, o HandoffNativeObservation, c TaskCommand) TaskResult {
	t.Helper()
	r, e := h.s.ExecuteHandoffSteering(testNode, "owner", o, c)
	if e != nil {
		t.Fatal(c.Action, e)
	}
	return r
}
func TestHandoffSteeringKeepsOriginalAuthorityAndExecutionReceipts(t *testing.T) {
	h, original, o := handoffSteeringFixture(t)
	task := original
	acquire := taskCommand(task, "continuation-review-lease", "acquire")
	acquire.Holder.Node = task.Custodian.Node
	acquired := executeHandoffSteering(t, h, o, acquire)
	task = acquired.Task
	if !reflect.DeepEqual(task.Spec, original.Spec) || task.Authority != testNode || task.Custodian != original.Custodian || task.Fence <= original.Handoff.Fence || task.Handoff.Fence != original.Handoff.Fence {
		t.Fatal("reviewer replaced custody/spec/execution fence")
	}
	prepare := taskCommand(task, "continuation-prepare", "prepare")
	prepare.Dispatch = &TaskDispatch{ID: "continuation-dispatch", Action: "steer", Target: task.Custodian, InputDigest: strings.Repeat("a", 64), NativeTurn: o.Goal.PausedTurnID}
	task = executeHandoffSteering(t, h, o, prepare).Task
	begin := taskCommand(task, "continuation-begin", "begin-dispatch")
	begin.Record = task.Pending.ID
	dispatched := executeHandoffSteering(t, h, o, begin)
	task = dispatched.Task
	if dispatched.Status != "dispatch-once" {
		t.Fatal(dispatched.Status)
	}
	begin.Revision = task.Revision
	if _, err := h.s.CheckTaskDispatch(testNode, "owner", task.ID, begin); err != nil {
		t.Fatal("continuation permit", err)
	}
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	// Original command replay has its original pre-claim revision and never emits
	// another one-attempt permit after authority restart.
	begin.Revision--
	replay := executeHandoffSteering(t, h, o, begin)
	if replay.Status != "dispatch-uncertain" {
		t.Fatal("lost reply reissued native send", replay.Status)
	}
	wrong := TaskNativeReceipt{Dispatch: task.Pending.ID, Target: task.Custodian, InputDigest: task.Pending.InputDigest, NativeTurn: task.Pending.NativeTurn, Operation: "native-steering-message", NativeSession: task.Spec.NativeSession, NativeTask: task.Spec.NativeTask, NativeRevision: task.Spec.NativeRevision, State: "acknowledged", EvidenceDigest: strings.Repeat("b", 64)}
	if _, err := h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, wrong); err == nil {
		t.Fatal("stopped source goal supplied continuation receipt")
	}
	wrong.NativeTask = o.Goal.GoalID
	wrong.NativeRevision = o.Goal.Revision
	acknowledged, err := h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, wrong)
	if err != nil || acknowledged.Pending != nil || !reflect.DeepEqual(acknowledged.Spec, original.Spec) || acknowledged.Custodian != original.Custodian {
		t.Fatal("receipt changed original execution", err)
	}
	again, err := h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, wrong)
	if err != nil || !reflect.DeepEqual(again, acknowledged) {
		t.Fatal("receipt replay", err)
	}
}
func TestHandoffSteeringRejectsUnboundOrUnreadyObservations(t *testing.T) {
	for _, kind := range []string{"task", "handoff", "execution-fence", "continuation", "goal", "budget", "instance", "scope", "old", "future", "blocked", "complete", "idle", "inconsistent-turn", "wrong-authority", "register"} {
		t.Run(kind, func(t *testing.T) {
			h, task, o := handoffSteeringFixture(t)
			c := taskCommand(task, "refused-continuation-review", "acquire")
			node := testNode
			switch kind {
			case "task":
				o.Task = strings.Repeat("a", 64)
			case "handoff":
				o.Handoff += "other"
			case "execution-fence":
				o.ExecutionFence++
			case "continuation":
				o.Continuation = strings.Repeat("a", 64)
			case "goal":
				o.Goal.GoalID = "goal:foreign"
			case "budget":
				n := int64(1000)
				o.Goal.TokenBudget = &n
			case "instance":
				o.Goal.NativeInstance = strings.Repeat("a", 64)
			case "scope":
				o.Goal.ObjectiveSHA256 = strings.Repeat("a", 64)
			case "old":
				o.ObservedAt = h.now.Add(-31 * time.Second)
			case "future":
				o.ObservedAt = h.now.Add(6 * time.Second)
			case "blocked":
				o.GoalStatus = "blocked"
			case "complete":
				o.GoalStatus = "complete"
			case "idle":
				o.NativeStatus = "idle"
			case "inconsistent-turn":
				o.TurnStatus = ""
			case "wrong-authority":
				node = task.Custodian.Node
			case "register":
				c.Action = "register"
			}
			if _, err := h.s.ExecuteHandoffSteering(node, "owner", o, c); err == nil {
				t.Fatal("unbound/unready observation admitted")
			}
			saved, err := h.s.NativeHandoffTask(testNode, "owner", task.ID)
			if err != nil || saved.Lease != nil || saved.Fence != task.Fence || saved.Pending != nil {
				t.Fatal("refusal changed control or execution", err)
			}
		})
	}
}
func TestHandoffSteeringExactTurnResumeAndReviewerExclusion(t *testing.T) {
	h, task, o := handoffSteeringFixture(t)
	task = executeHandoffSteering(t, h, o, taskCommand(task, "first-continuation-reviewer", "acquire")).Task
	other := taskCommand(task, "other-continuation-reviewer", "acquire")
	other.Holder.Instance = "other-reviewer"
	if _, err := h.s.ExecuteHandoffSteering(testNode, "owner", o, other); !errors.Is(err, ErrTaskBusy) {
		t.Fatal("concurrent reviewer admitted", err)
	}
	p := taskCommand(task, "prepare-foreign-turn", "prepare")
	p.Dispatch = &TaskDispatch{ID: "foreign-turn-dispatch", Action: "steer", Target: task.Custodian, InputDigest: strings.Repeat("a", 64), NativeTurn: "other-turn"}
	if _, err := h.s.ExecuteHandoffSteering(testNode, "owner", o, p); err == nil {
		t.Fatal("foreign turn admitted")
	}
	o.NativeStatus = "idle"
	o.GoalStatus = "paused"
	o.TurnStatus = "completed"
	p.ID = "prepare-continuation-resume"
	p.Dispatch = &TaskDispatch{ID: "continuation-resume", Action: "resume_goal", Target: task.Custodian, InputDigest: o.Goal.Digest(), GoalResume: &o.Goal}
	task = executeHandoffSteering(t, h, o, p).Task
	b := taskCommand(task, "begin-continuation-resume", "begin-dispatch")
	b.Record = task.Pending.ID
	changed := o
	changed.Goal.PausedTurnID = "different-finished-turn"
	if _, err := h.s.ExecuteHandoffSteering(testNode, "owner", changed, b); err == nil {
		t.Fatal("changed resume intent admitted")
	}
	if r := executeHandoffSteering(t, h, o, b); r.Status != "dispatch-once" {
		t.Fatal(r.Status)
	}
}
