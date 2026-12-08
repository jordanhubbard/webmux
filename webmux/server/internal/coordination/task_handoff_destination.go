package coordination

import (
	"encoding/json"
	"reflect"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	bolt "go.etcd.io/bbolt"
)

// HandoffContinuation is installed only by a trusted destination adapter after
// verifying its imported capsule, private native peer and paused goal. It is not
// an API/model-supplied readiness assertion. The original task Spec stays intact.
type HandoffContinuation struct {
	PriorTokens    int64                    `json:"prior_tokens_used"`
	PriorSeconds   int64                    `json:"prior_time_used_seconds"`
	OriginalBudget *int64                   `json:"original_token_budget"`
	Ref            Ref                      `json:"ref"`
	Domain         executiondomain.Identity `json:"execution_domain"`
	Goal           GoalResumeIntent         `json:"goal"`
	Generation     uint64                   `json:"generation"`
	Accounting     string                   `json:"continuation_accounting_sha256"`
}

func (c HandoffContinuation) validAccounting() bool {
	if c.PriorTokens < 0 || c.PriorSeconds < 0 {
		return false
	}
	if c.OriginalBudget == nil {
		return c.Goal.TokenBudget == nil
	}
	if *c.OriginalBudget < 0 || c.Goal.TokenBudget == nil {
		return false
	}
	remaining := int64(0)
	if c.PriorTokens < *c.OriginalBudget {
		remaining = *c.OriginalBudget - c.PriorTokens
	}
	return *c.Goal.TokenBudget == remaining
}

func (c HandoffContinuation) Digest() string { raw, _ := json.Marshal(c); return digest(raw) }

type HandoffDestinationReady struct {
	Request, Task, ID            string
	Revision, Fence              uint64
	Destination                  Ref
	Checkpoint, SourceAccounting string
	Continuation                 HandoffContinuation
}

// RecordHandoffDestinationReady retains the exact receiver and native context
// without transferring source custody or granting any inference. The caller
// independently verifies the destination's lifecycle/capsule/accounting evidence.
func (s *Service) RecordHandoffDestinationReady(node, owner string, in HandoffDestinationReady) (TaskResult, error) {
	c := in.Continuation
	if !validRef(c.Ref) || !validHandoffDomain(c.Domain) || !c.Goal.valid() || c.Generation != 1 || !c.validAccounting() || !validHex(c.Accounting, 32) || c.Ref.Session != "codex:"+c.Goal.ThreadID || c.Ref.Incarnation != c.Goal.NativeInstance[:32] {
		return TaskResult{}, ErrInvalid
	}
	return s.handoffTransition(node, owner, in.Task, in.Request, in.ID, in.Revision, in.Fence, in, "source-stopped", func(task *CoordinatorTask) (string, error) {
		h := task.Handoff
		if h.Stop == nil || !h.Stop.Frozen || h.Stop.Source != h.Domain || h.Destination != in.Destination || h.Checkpoint != in.Checkpoint || h.GoalAccounting != in.SourceAccounting || c.Ref.Node != h.Destination.Node || c.Ref.Owner != owner || c.Goal.ThreadID != task.Spec.NativeSession || c.Domain == h.Domain || c.Goal.NativeInstance == task.Spec.NativeIncarnation {
			return "", ErrTaskConflict
		}
		// The original revision binds thread, original goal and objective digest;
		// compare both original and newly created native goal scope exactly.
		if digest(marshalTaskScope(task.Spec.NativeSession, task.Spec.NativeTask, c.Goal.ObjectiveSHA256)) != task.Spec.NativeRevision || digest(marshalTaskScope(c.Goal.ThreadID, c.Goal.GoalID, c.Goal.ObjectiveSHA256)) != c.Goal.Revision {
			return "", ErrTaskConflict
		}
		h.Continuation = &c
		h.State = "destination-ready"
		task.ExecutionState = "source stop verified; destination paused and ready; original source custody retained"
		return "destination-ready", nil
	})
}
func marshalTaskScope(thread, goal, objective string) []byte {
	raw, _ := json.Marshal([]any{thread, goal, objective})
	return raw
}

type HandoffDestinationCommand struct {
	Request, Task, ID string
	Revision, Fence   uint64
	Continuation      string
}

// AuthorizeHandoffDestinationStart transfers execution custody in the same
// durable transaction that issues the single start permit. A lost reply never
// issues another permit, expires source safety or authorizes another receiver.
// The destination must persist this permit before making its native mutation.
func (s *Service) AuthorizeHandoffDestinationStart(node, owner string, in HandoffDestinationCommand) (TaskResult, error) {
	if !validHex(in.Continuation, 32) {
		return TaskResult{}, ErrInvalid
	}
	return s.handoffTransition(node, owner, in.Task, in.Request, in.ID, in.Revision, in.Fence, in, "destination-ready", func(task *CoordinatorTask) (string, error) {
		h := task.Handoff
		if h.Continuation == nil || h.Continuation.Digest() != in.Continuation || h.Stop == nil || task.Custodian != h.Source || !h.Continuation.validAccounting() || h.Continuation.Goal.TokenBudget != nil && *h.Continuation.Goal.TokenBudget <= 0 {
			return "", ErrTaskConflict
		}
		task.Custodian = h.Continuation.Ref
		h.State = "destination-start-pending"
		task.ExecutionState = "original execution custody transferred; destination native start outcome pending"
		return "start-once", nil
	})
}

type HandoffDestinationStarted struct {
	HandoffDestinationCommand
	Outcome string
	Intent  GoalResumeIntent
}

// RecordHandoffDestinationStarted accepts only trusted native goal-resume
// readback for the exact prepared incarnation. It is not task completion or
// permission to retry a mutation after an unknown start outcome.
func (s *Service) RecordHandoffDestinationStarted(node, owner string, in HandoffDestinationStarted) (TaskResult, error) {
	if in.Outcome != "acknowledged" && in.Outcome != "postcondition_observed" {
		return TaskResult{}, ErrInvalid
	}
	return s.handoffTransition(node, owner, in.Task, in.Request, in.ID, in.Revision, in.Fence, in, "destination-start-pending", func(task *CoordinatorTask) (string, error) {
		h := task.Handoff
		if h.Continuation == nil || h.Continuation.Digest() != in.Continuation || !reflect.DeepEqual(h.Continuation.Goal, in.Intent) || task.Custodian != h.Continuation.Ref {
			return "", ErrTaskConflict
		}
		h.State = "destination-running"
		task.ExecutionState = "original job continuing at verified destination; original task scope and accounting linkage retained"
		return "destination-running", nil
	})
}

// NativeHandoffTask remains readable after source custody has transferred. It
// selects only the original locally authoritative owner task, never a new task
// inferred from the destination's native goal ID or work directory.
func (s *Service) NativeHandoffTask(node, owner, id string) (CoordinatorTask, error) {
	var task CoordinatorTask
	if !validHex(node, 16) || !validText(owner, 256) || !validHex(id, 32) {
		return task, ErrInvalid
	}
	db, err := s.openDatabase()
	if err != nil {
		return task, err
	}
	err = db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("tasks"))
		if b == nil {
			return ErrTaskConflict
		}
		var exists bool
		task, exists, err = get[CoordinatorTask](b, id)
		if err != nil {
			return err
		}
		if !exists || task.Owner != owner || task.Authority != node {
			return ErrUnauthorized
		}
		if task.Handoff == nil || task.Handoff.Fence != task.Fence {
			return ErrTaskConflict
		}
		return nil
	})
	if err != nil {
		return CoordinatorTask{}, err
	}
	return task, nil
}
