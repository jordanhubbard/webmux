package coordination

import (
	"encoding/json"
	"math"
	"reflect"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

// HandoffResult comes only from the trusted execution-host finalizer. A native
// goal declaration is corroborated by a sealed result and independently held
// execution-stop witness. An agent report or JSON body cannot supply this proof.
type HandoffResult struct {
	Goal             GoalResumeIntent            `json:"goal"`
	GoalStatus       string                      `json:"goal_status"`
	NativeStatus     string                      `json:"native_status"`
	TurnStatus       string                      `json:"turn_status"`
	NativeObservedAt time.Time                   `json:"native_observed_at"`
	Tokens           int64                       `json:"native_tokens_used"`
	Seconds          int64                       `json:"native_time_used_seconds"`
	TotalTokens      int64                       `json:"total_tokens_used"`
	TotalSeconds     int64                       `json:"total_time_used_seconds"`
	Checkpoint       string                      `json:"result_checkpoint_sha256"`
	Accounting       string                      `json:"result_accounting_sha256"`
	Stop             executiondomain.StopReceipt `json:"execution_stop"`
}

func (r HandoffResult) Digest() string { raw, _ := json.Marshal(r); return digest(raw) }

type HandoffResultRecord struct {
	HandoffDestinationCommand
	Result HandoffResult
}

func validStoppedResult(r HandoffResult) bool {
	return r.Goal.valid() && r.GoalStatus == "complete" && r.NativeStatus == "idle" && (r.TurnStatus == "completed" || r.TurnStatus == "interrupted" || r.TurnStatus == "failed") && validText(r.Goal.PausedTurnID, 192) && !r.NativeObservedAt.IsZero() && r.Tokens >= 0 && r.Seconds >= 0 && validHex(r.Checkpoint, 32) && validHex(r.Accounting, 32) && r.Stop.Frozen && !r.Stop.VerifiedAt.IsZero() && !r.Stop.VerifiedAt.Before(r.NativeObservedAt) && (r.Stop.Verification == "pinned-cgroup-empty-after-manager-stop" || r.Stop.Verification == "pinned-cgroup-removed-after-manager-stop")
}

// ValidFor binds final evidence to the admitted native continuation. Only
// trusted local finalizers and authenticated peer exporters may supply it.
func (r HandoffResult) ValidFor(task CoordinatorTask) bool {
	h := task.Handoff
	if !task.ValidHandoffFence() || h.Continuation == nil || !validStoppedResult(r) || !h.Continuation.validAccounting() || r.Stop.Source != h.Continuation.Domain {
		return false
	}
	c := h.Continuation
	expected := c.Goal
	expected.PausedTurnID = r.Goal.PausedTurnID
	return reflect.DeepEqual(expected, r.Goal) && r.Tokens <= math.MaxInt64-c.PriorTokens && r.Seconds <= math.MaxInt64-c.PriorSeconds && r.TotalTokens == c.PriorTokens+r.Tokens && r.TotalSeconds == c.PriorSeconds+r.Seconds
}

// RecordHandoffResult retains the frozen result without declaring task success.
// A fast job may finish before a lost start acknowledgement is reconciled: its
// exact admitted incarnation and verified final stop still select the same job.
func (s *Service) RecordHandoffResult(node, owner string, in HandoffResultRecord) (TaskResult, error) {
	if !validStoppedResult(in.Result) {
		return TaskResult{}, ErrInvalid
	}
	observed, err := s.NativeHandoffTask(node, owner, in.Task)
	if err != nil {
		return TaskResult{}, err
	}
	return s.handoffTransition(node, owner, in.Task, in.Request, in.ID, in.Revision, in.Fence, in, observed.Handoff.State, func(task *CoordinatorTask) (string, error) {
		h, r := task.Handoff, in.Result
		if (h.State != "destination-running" && h.State != "destination-start-pending") || h.Continuation == nil || h.Continuation.Digest() != in.Continuation || h.Stop == nil || h.Result != nil || task.Custodian != h.Continuation.Ref || r.Stop.Source != h.Continuation.Domain {
			return "", ErrTaskConflict
		}
		if !r.ValidFor(*task) {
			return "", ErrTaskConflict
		}
		h.Result = &r
		h.State = "result-ready"
		task.ExecutionState = "original job stopped with sealed result; independent acceptance pending"
		return "result-ready", nil
	})
}

// HandoffAcceptance is emitted by the independently configured validation
// adapter, never by the model that performed the work. Policy is fixed before
// handoff; Validation binds that policy, this exact result and actual outcomes.
type HandoffAcceptance struct {
	Result     string    `json:"result_sha256"`
	Policy     string    `json:"policy_sha256"`
	Validation string    `json:"validation_receipt_sha256"`
	AcceptedAt time.Time `json:"accepted_at"`
}
type HandoffResultAcceptance struct {
	HandoffDestinationCommand
	Result, Policy, Validation string
}

func (s *Service) AcceptHandoffResult(node, owner string, in HandoffResultAcceptance) (TaskResult, error) {
	if !validHex(in.Result, 32) || !validHex(in.Policy, 32) || !validHex(in.Validation, 32) {
		return TaskResult{}, ErrInvalid
	}
	return s.handoffTransition(node, owner, in.Task, in.Request, in.ID, in.Revision, in.Fence, in, "result-ready", func(task *CoordinatorTask) (string, error) {
		h := task.Handoff
		if h.Continuation == nil || h.Continuation.Digest() != in.Continuation || h.Result == nil || h.Result.Digest() != in.Result || h.Acceptance != nil || h.AcceptancePolicy == "" || h.AcceptancePolicy != in.Policy || task.Custodian != h.Continuation.Ref {
			return "", ErrTaskConflict
		}
		h.Acceptance = &HandoffAcceptance{Result: in.Result, Policy: in.Policy, Validation: in.Validation, AcceptedAt: s.Now().UTC()}
		h.State = "complete"
		task.Lease = nil
		task.ExecutionState = "original task completed by one accepted continuation result; original scope, validation and cumulative accounting retained"
		return "original-task-complete", nil
	})
}
