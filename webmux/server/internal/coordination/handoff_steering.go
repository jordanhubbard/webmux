package coordination

import (
	"reflect"
	"time"
)

// HandoffNativeObservation is pulled from the pinned execution host by the
// authority adapter. Public commands never accept it as caller-supplied proof.
// It identifies the admitted continuation, without replacing the original Spec.
type HandoffNativeObservation struct {
	Task           string           `json:"task_id"`
	Handoff        string           `json:"handoff_id"`
	ExecutionFence uint64           `json:"execution_fence"`
	Continuation   string           `json:"continuation_sha256"`
	Goal           GoalResumeIntent `json:"goal"`
	NativeStatus   string           `json:"native_status"`
	GoalStatus     string           `json:"goal_status"`
	TurnStatus     string           `json:"turn_status"`
	ObservedAt     time.Time        `json:"observed_at"`
}

func (task CoordinatorTask) continuationSteeringSpec() (TaskSpec, bool) {
	h := task.Handoff
	if !task.ValidHandoffFence() || h.Continuation == nil || h.Stop == nil || task.Custodian != h.Continuation.Ref || !h.Continuation.Goal.valid() {
		return TaskSpec{}, false
	}
	spec := task.Spec
	spec.Original = h.Continuation.Ref
	spec.ExecutionHost = h.Continuation.Ref.Node
	spec.NativeTask = h.Continuation.Goal.GoalID
	spec.NativeRevision = h.Continuation.Goal.Revision
	spec.NativeIncarnation = h.Continuation.Goal.NativeInstance
	return spec, true
}

func (o HandoffNativeObservation) ValidFor(task CoordinatorTask) bool {
	_, ok := task.continuationSteeringSpec()
	if !ok || o.Task != task.ID || o.Handoff != task.Handoff.ID || o.ExecutionFence != task.Handoff.Fence || o.Continuation != task.Handoff.Continuation.Digest() || !o.Goal.valid() || o.ObservedAt.IsZero() {
		return false
	}
	expected := task.Handoff.Continuation.Goal
	expected.PausedTurnID = o.Goal.PausedTurnID
	if !reflect.DeepEqual(expected, o.Goal) {
		return false
	}
	if o.NativeStatus != "active" && o.NativeStatus != "idle" {
		return false
	}
	switch o.GoalStatus {
	case "active", "paused", "blocked", "complete", "limited":
	default:
		return false
	}
	switch o.TurnStatus {
	case "", "inProgress", "completed", "interrupted", "failed":
	default:
		return false
	}
	return (o.TurnStatus == "") == (o.Goal.PausedTurnID == "")
}
func (o HandoffNativeObservation) CanSteer() bool {
	return o.NativeStatus == "active" && o.GoalStatus == "active" && o.TurnStatus == "inProgress" && o.Goal.PausedTurnID != ""
}
func (o HandoffNativeObservation) CanResumeGoal() bool {
	return o.NativeStatus == "idle" && o.GoalStatus == "paused" && o.TurnStatus != "inProgress"
}

// ExecuteHandoffSteering uses the ordinary durable reviewer lease and once
// dispatch ledger on the ORIGINAL authority. It cannot register/adopt a job,
// move custody, authorize native start, or operate on the stopped source.
func (s *Service) ExecuteHandoffSteering(node, owner string, o HandoffNativeObservation, c TaskCommand) (TaskResult, error) {
	switch c.Action {
	case "acquire", "renew", "prepare", "begin-dispatch":
	default:
		return TaskResult{}, ErrUnauthorized
	}
	if c.Task != o.Task {
		return TaskResult{}, ErrTaskConflict
	}
	return s.executeTask(node, owner, nil, nil, c, &o)
}

func continuationSteeringInput(task CoordinatorTask, o HandoffNativeObservation, c TaskCommand, now time.Time) (NativeTaskInput, error) {
	spec, ok := task.continuationSteeringSpec()
	if !ok || task.Handoff.State != "destination-running" || task.Authority == task.Custodian.Node || !o.ValidFor(task) || o.ObservedAt.Before(now.Add(-30*time.Second)) || o.ObservedAt.After(now.Add(5*time.Second)) || (!o.CanSteer() && !o.CanResumeGoal()) {
		return NativeTaskInput{}, ErrTaskConflict
	}
	if c.Action == "prepare" {
		if c.Dispatch == nil || c.Dispatch.Target != task.Custodian {
			return NativeTaskInput{}, ErrTaskConflict
		}
		if c.Dispatch.Action == "steer" && (!o.CanSteer() || c.Dispatch.NativeTurn != o.Goal.PausedTurnID) {
			return NativeTaskInput{}, ErrTaskConflict
		}
		if c.Dispatch.Action == "resume_goal" && (!o.CanResumeGoal() || c.Dispatch.GoalResume == nil || !reflect.DeepEqual(*c.Dispatch.GoalResume, o.Goal)) {
			return NativeTaskInput{}, ErrTaskConflict
		}
	}
	if c.Action == "begin-dispatch" {
		if task.Pending == nil || task.Pending.Target != task.Custodian {
			return NativeTaskInput{}, ErrTaskConflict
		}
		d := task.Pending
		if d.Action == "steer" && (!o.CanSteer() || d.NativeTurn != o.Goal.PausedTurnID) {
			return NativeTaskInput{}, ErrTaskConflict
		}
		if d.Action == "resume_goal" && (!o.CanResumeGoal() || d.GoalResume == nil || !reflect.DeepEqual(*d.GoalResume, o.Goal)) {
			return NativeTaskInput{}, ErrTaskConflict
		}
	}
	// This member exists only for the transaction. Its project is inherited from
	// admitted custody, not asserted to be a new repository inspection.
	return NativeTaskInput{MemberInput: MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: spec.ExecutionHost, Project: &Binding{ID: task.Project}, Interface: "native-handoff"}, Runtime: spec.Runtime, NativeSession: spec.NativeSession, NativeTask: spec.NativeTask, NativeRevision: spec.NativeRevision, NativeIncarnation: spec.NativeIncarnation}, nil
}
