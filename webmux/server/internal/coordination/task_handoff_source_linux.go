//go:build linux

package coordination

import (
	"context"
	"reflect"

	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

type handoffSupervisor interface {
	State(context.Context) (workersupervisor.State, error)
	Stop(context.Context, workersupervisor.Binding, string, string) (workersupervisor.State, error)
}

// ReconcileManagedHandoffSource connects to the locally retained supervisor,
// never to an API/model-supplied witness. A sealed capsule is recorded before the
// helper may stop. Already verified stop receipts can be recovered after either
// HTTP-server restart or a lost helper response. This does not transfer custody
// or admit destination execution. Missing or ambiguous evidence stays retained.
func (s *Service) ReconcileManagedHandoffSource(ctx context.Context, node, owner, id string) (TaskResult, error) {
	_, claim, err := s.ManagedHandoffSource(node, owner, id)
	if err != nil {
		return TaskResult{}, err
	}
	client, err := workersupervisor.Open(workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory})
	if err != nil {
		return TaskResult{}, err
	}
	defer client.Close()
	return s.reconcileManagedHandoffSource(ctx, node, owner, id, claim, client)
}

func (s *Service) reconcileManagedHandoffSource(ctx context.Context, node, owner, id string, expected ManagedExecution, client handoffSupervisor) (TaskResult, error) {
	task, claim, err := s.ManagedHandoffSource(node, owner, id)
	if err != nil || claim != expected {
		return TaskResult{}, ErrTaskConflict
	}
	h := task.Handoff
	binding := workersupervisor.Binding{Handoff: h.ID, Task: task.ID, Scope: task.Spec.NativeRevision, NativeInstance: task.Spec.NativeIncarnation, Fence: h.Fence}
	state, err := client.State(ctx)
	if err != nil {
		return TaskResult{Status: "handoff-retained", Task: task}, err
	}
	matches := func(state workersupervisor.State) bool {
		return state.Contract == workersupervisor.Contract && state.ID == claim.SupervisorID && state.Domain == h.Domain && state.Binding != nil && *state.Binding == binding
	}
	if !matches(state) {
		return TaskResult{}, ErrTaskConflict
	}
	result := TaskResult{Status: "handoff-retained", Task: task}
	if h.State == "source-stopped" {
		if state.Phase != "stopped" || state.Checkpoint != h.Checkpoint || state.Accounting != h.GoalAccounting || h.Stop == nil || !reflect.DeepEqual(state.Receipt, h.Stop) {
			return result, ErrTaskConflict
		}
		return result, nil
	}
	if state.Phase != "sealed" && state.Phase != "stopped" {
		// Running/frozen/pending/uncertain is never a source-stop receipt.
		return result, workersupervisor.ErrRetained
	}
	if !validHex(state.Checkpoint, 32) || !validHex(state.Accounting, 32) {
		return result, ErrTaskConflict
	}
	if h.State == "checkpoint-pending" {
		// Deterministic request identity reconciles a lost ledger acknowledgement;
		// another capsule cannot reuse this transition or change its fence.
		result, err = s.RecordHandoffCheckpoint(node, owner, HandoffCheckpoint{Request: "supervisor-seal-" + digest([]byte(h.ID)), Task: task.ID, ID: h.ID, Revision: task.Revision, Fence: h.Fence, Checkpoint: state.Checkpoint, GoalAccounting: state.Accounting})
		if err != nil {
			return result, err
		}
		task, h = result.Task, result.Task.Handoff
	}
	if h.State != "stop-pending" || h.Checkpoint != state.Checkpoint || h.GoalAccounting != state.Accounting {
		return result, ErrTaskConflict
	}
	if state.Phase == "sealed" {
		// The independent helper's own once journal is the stop executor. A
		// repeated controller call cannot replay its native stop, even if the
		// previous caller disappeared between this transaction and the reply.
		state, err = client.Stop(ctx, binding, h.Checkpoint, h.GoalAccounting)
		if err != nil {
			// Read-only reconciliation only; never resend after an unknown reply.
			state, err = client.State(ctx)
		}
		if err != nil {
			return result, err
		}
	}
	if !matches(state) || state.Phase != "stopped" || state.Checkpoint != h.Checkpoint || state.Accounting != h.GoalAccounting || state.Receipt == nil {
		return result, workersupervisor.ErrRetained
	}
	return s.RecordHandoffStop(node, owner, HandoffStop{Request: "supervisor-stop-" + digest([]byte(h.ID)), Task: task.ID, ID: h.ID, Revision: task.Revision, Fence: h.Fence, Checkpoint: h.Checkpoint, Receipt: *state.Receipt})
}
