package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func (s *Server) recordNativeTaskReceipt(owner string, source coordinatorNativeSource, task plane.CoordinatorTask, dispatch plane.TaskDispatch, state string, evidence any) error {
	operation := dispatch.NativeTurn
	var step string
	if operation == "" {
		operation = dispatch.ID
		if readback, ok := evidence.(nativeSteeringReadback); ok && readback.MessageID != "" {
			operation = readback.MessageID
			if dispatch.OpenCode != nil && state == "acknowledged" {
				step = openCodeStepOutcome(readback)
			}
		}
	}
	_, err := s.sessionCoord.service.RecordTaskNativeReceipt(source.node, owner, task.ID, plane.TaskNativeReceipt{Dispatch: dispatch.ID, Target: dispatch.Target, InputDigest: dispatch.InputDigest, NativeTurn: dispatch.NativeTurn, Operation: operation, NativeSession: task.Spec.NativeSession, NativeTask: task.Spec.NativeTask, NativeRevision: task.Spec.NativeRevision, State: state, EvidenceDigest: evaluatorDigest(nativeTaskJSON(evidence)), OpenCodeStep: step})
	return err
}

// Reconciliation reads at most four native pages per pass, retaining private
// pagination across passes/restarts. It never resends a steering instruction.
func (s *Server) reconcileNativeTask(ctx context.Context, owner string, source coordinatorNativeSource, task plane.CoordinatorTask) (bool, error) {
	if task.Pending == nil || task.Pending.State != "uncertain" || (task.Spec.Transport != "native-codex" && task.Spec.Transport != "native-claude-advice" && task.Spec.Transport != "native-pi-advice" && task.Spec.Transport != "native-opencode-advice") {
		return false, nil
	}
	dispatch := *task.Pending
	if task.Spec.NativeIncarnation != source.task.Instance || task.Spec.Original != source.input.Ref || task.Project != source.input.Project.ID {
		return false, plane.ErrTaskConflict
	}
	cursor, err := s.sessionCoord.service.TaskReadbackCursor(source.node, owner, task.ID, dispatch.ID)
	if err != nil {
		return false, err
	}
	for page := 0; page < 4; page++ {
		evidence, e := source.task.Readback(ctx, dispatch, cursor)
		if e != nil {
			// Reset only read pagination. A failed/expired cursor is no evidence that
			// the input was absent, and never permits replay or releases execution.
			_ = s.sessionCoord.service.AdvanceTaskReadback(source.node, owner, task.ID, dispatch.ID, cursor, "")
			return false, e
		}
		if dispatch.Action == "resume_goal" {
			if evidence.Receipt.Outcome == "postcondition_observed" && matchingGoalResumeReceipt(evidence.Receipt, dispatch) {
				// This seals the desired native postcondition, not causal attribution to
				// our RPC. The retained evidence explicitly preserves that distinction.
				return true, s.recordNativeTaskReceipt(owner, source, task, dispatch, "acknowledged", evidence)
			}
			return false, nil
		}
		if evidence.Receipt.Outcome == "acknowledged" && evidence.Receipt.Turn == dispatch.NativeTurn && evidence.Receipt.ClientID == dispatch.ID && evidence.Receipt.Digest == dispatch.InputDigest && evidence.MessageID != "" {
			return true, s.recordNativeTaskReceipt(owner, source, task, dispatch, "acknowledged", evidence)
		}
		next := ""
		if evidence.Next != nil {
			next = *evidence.Next
		}
		if err = s.sessionCoord.service.AdvanceTaskReadback(source.node, owner, task.ID, dispatch.ID, cursor, next); err != nil {
			return false, err
		}
		cursor = next
		if next == "" {
			break
		}
	}
	return false, nil
}

// Caller owns the coordinator effect gate. No generic terminal/message callback
// can bypass the native exact-turn adapter or the durable one-attempt claim.
func (s *Server) steerNativeCoordinatorTask(ctx context.Context, owner, id, instruction, requestID string, guards ...func() error) (string, error) {
	return s.steerNativeCoordinatorSubject(ctx, owner, "codex", id, instruction, requestID, guards...)
}
func (s *Server) steerNativeCoordinatorSubject(ctx context.Context, owner, runtime, id, instruction, requestID string, guards ...func() error) (string, error) {
	return s.dispatchNativeCoordinatorSubject(ctx, owner, runtime, id, instruction, requestID, "steer", "", guards...)
}
func (s *Server) resumeNativeCoordinatorTask(ctx context.Context, owner, id, instruction, requestID, expectedIntent string, guards ...func() error) (string, error) {
	return s.dispatchNativeCoordinatorSubject(ctx, owner, "codex", id, instruction, requestID, "resume_goal", expectedIntent, guards...)
}
func matchingGoalResumeReceipt(r nativeSteeringReceipt, d plane.TaskDispatch) bool {
	return d.GoalResume != nil && r.GoalResume != nil && r.GoalResume.Digest() == d.GoalResume.Digest() && r.Digest == d.InputDigest && r.ClientID == d.ID && r.Turn == "" && d.NativeTurn == ""
}
func (s *Server) dispatchNativeCoordinatorSubject(ctx context.Context, owner, runtime, id, instruction, requestID, action, expectedIntent string, guards ...func() error) (string, error) {
	if action != "steer" && action != "resume_goal" {
		return "", evaluatorRefused("Unsupported native operation.")
	}
	if action == "resume_goal" && runtime != "codex" {
		return "", evaluatorRefused("Native goal resume is unsupported for this runtime.")
	}

	source, err := s.nativeSourceForRuntime(ctx, owner, runtime, id, false)
	if err != nil {
		return "", evaluatorRefused("Fresh enrolled native task or verified repository evidence is unavailable.")
	}
	return s.dispatchObservedNativeSubject(ctx, owner, source, instruction, requestID, action, expectedIntent, guards...)
}

// The caller supplies a freshly enrolled adapter source. Its typed native
// closure rechecks the exact goal, turn and daemon before accepting input.
func (s *Server) steerObservedNativeSubject(ctx context.Context, owner string, source coordinatorNativeSource, instruction, requestID string, guards ...func() error) (string, error) {
	return s.dispatchObservedNativeSubject(ctx, owner, source, instruction, requestID, "steer", "", guards...)
}

func (s *Server) dispatchObservedNativeSubject(ctx context.Context, owner string, source coordinatorNativeSource, instruction, requestID, action, expectedIntent string, guards ...func() error) (string, error) {
	var err error
	if len(guards) > 1 || len(guards) == 1 && guards[0] == nil {
		return "", evaluatorRefused("Invalid coordinator guard.")
	}
	if len(guards) == 1 {
		original := source.assert
		source.assert = func() error {
			if e := original(); e != nil {
				return e
			}
			return guards[0]()
		}
		if source.assert() != nil {
			return "", evaluatorRefused("Native authority or the caller admission guard changed before dispatch.")
		}
	}
	if action == "resume_goal" {
		original := source.assert
		source.assert = func() error {
			if e := original(); e != nil {
				return e
			}
			policy, e := s.loadEvaluatorConfiguration()
			if e != nil || !policy.ResumePausedGoals {
				return errors.New("Paused-goal resume authorization is disabled")
			}
			return nil
		}
		if source.assert() != nil {
			return "", evaluatorRefused("Paused-goal resume authorization is disabled.")
		}
	}
	if detail, handled, e := s.dispatchRemoteHandoffSteering(ctx, owner, source, instruction, requestID, action, expectedIntent); handled || e != nil {
		return detail, e
	}
	result, err := s.registerNativeCoordinatorTask(owner, requestID+"-adopt", "", source)
	if err != nil {
		return "", evaluatorRefused("Explicit task authority or retained native task custody prevents steering.")
	}
	task := result.Task
	current, prior, err := s.sessionCoord.service.NativeTaskRecord(source.node, owner, task.Project, source.spec, requestID)
	if err != nil {
		return "", evaluatorRefused("Retained native task evidence changed.")
	}
	task = current
	if task.Handoff != nil {
		return "", evaluatorRefused("The original task is in a handoff; ordinary steering and goal resume are frozen.")
	}
	text := "WebMux independent evaluator: " + instruction
	inputDigest := evaluatorDigest(text)
	draft := plane.TaskDispatch{ID: requestID, Action: "steer", Target: task.Custodian, InputDigest: inputDigest, NativeTurn: source.task.Turn}
	if action == "resume_goal" {
		if source.task.PrepareResume == nil || source.task.Resume == nil {
			return "", evaluatorRefused("Native goal resume is unavailable.")
		}
		draft, err = source.task.PrepareResume(requestID)
		if err != nil {
			return "", evaluatorRefused("The original goal is no longer eligible for resume.")
		}
		draft.Target = task.Custodian
		inputDigest = draft.InputDigest
		if expectedIntent == "" || inputDigest != expectedIntent {
			return "", evaluatorRefused("The observed goal, scope, budget or native identity changed before resume.")
		}
	} else if source.task.Prepare != nil {
		var e error
		draft, e = source.task.Prepare(requestID, text)
		if e != nil {
			return "", evaluatorRefused("Native advice intent could not be bound.")
		}
		draft.Target = task.Custodian
		inputDigest = draft.InputDigest
	}
	if prior != nil {
		if prior.Action != action || prior.InputDigest != inputDigest || action == "steer" && task.Spec.Runtime == "codex" && prior.NativeTurn == "" {
			return "", evaluatorRefused("The retained request describes different input or native context.")
		}
		if prior.State == "acknowledged" {
			if task.Spec.ScopeKind == "conversation_advice" {
				return fmt.Sprintf("scope=conversation_advice record=%s fence=%d dispatch=%s; retained native acknowledgement; no resend", task.ID, prior.Fence, prior.ID), nil
			}
			return fmt.Sprintf("task=%s fence=%d dispatch=%s native_turn=%s; retained native acknowledgement; no resend", task.ID, prior.Fence, prior.ID, prior.NativeTurn), nil
		}
		if prior.State == "failed" {
			return "", evaluatorRefused("Native rejection was already retained; no input was resent.")
		}
		if prior.State == "uncertain" && task.Spec.Transport == "native-claude-advice" {
			retained := task
			retained.Pending = prior
			resolved, e := s.reconcileNativeTask(ctx, owner, source, retained)
			if e == nil && resolved {
				return fmt.Sprintf("scope=conversation_advice record=%s dispatch=%s; native acknowledgement recovered without resend", task.ID, requestID), nil
			}
			return "", errors.New("This native input remains uncertain; retained for readback, never resent")
		}
	}
	if task.Pending != nil && task.Pending.State == "uncertain" {
		resolved, e := s.reconcileNativeTask(ctx, owner, source, task)
		independentAdvice := task.CanQueueIndependentAdvice() && task.Pending.ID != requestID
		if (e != nil || !resolved) && !independentAdvice {
			return "", errors.New("Native receipt remains uncertain; readback retained, input not replayed")
		}
		if task.Pending.ID == requestID {
			if task.Spec.ScopeKind == "conversation_advice" {
				return fmt.Sprintf("scope=conversation_advice record=%s dispatch=%s; native acknowledgement recovered without resend", task.ID, requestID), nil
			}
			return fmt.Sprintf("task=%s dispatch=%s native_turn=%s; native acknowledgement recovered without resend", task.ID, requestID, task.Pending.NativeTurn), nil
		}
		if resolved {
			task, _, err = s.sessionCoord.service.NativeTaskRecord(source.node, owner, task.Project, source.spec, "")
			if err != nil {
				return "", err
			}
		}
	}
	if !source.canMessage || action == "steer" && (!source.task.CanSteer || task.Spec.Runtime == "codex" && source.task.Turn == "") || action == "resume_goal" && !source.task.CanResumeGoal {
		return "", evaluatorRefused("Native message policy or current task state forbids steering; observation continues.")
	}
	command := func(suffix, action string) plane.TaskCommand {
		c := plane.TaskCommand{ID: requestID + suffix, Action: action, Task: task.ID, Project: task.Project, Revision: task.Revision, Holder: plane.SteeringHolder{Node: source.node, Instance: evaluatorDigest(string(s.nativeBridgeSecret[:]) + "\n" + owner)}}
		if task.Lease != nil {
			c.Lease = task.Lease.ID
			c.Fence = task.Lease.Fence
		}
		return c
	}
	execute := func(c plane.TaskCommand) (plane.TaskResult, error) {
		if source.assert() != nil {
			return plane.TaskResult{}, errors.New("native authority changed")
		}
		r, e := s.sessionCoord.service.ExecuteNativeTask(source.node, owner, source.input, c)
		if e == nil {
			task = r.Task
		}
		return r, e
	}
	acquire := command("-lease", "acquire")
	if task.Lease != nil && task.Lease.Holder == acquire.Holder && time.Now().Before(task.Lease.Expires) {
		acquire.Action = "renew"
	} else {
		acquire.Lease = ""
		acquire.Fence = 0
	}
	acquire.Seconds = 120
	if _, err = execute(acquire); err != nil {
		return "", evaluatorRefused("Another steering owner or an unresolved receipt prevents admission.")
	}
	prepare := command("-prepare", "prepare")
	prepare.Dispatch = &draft
	if _, err = execute(prepare); err != nil {
		return "", evaluatorRefused("The retained task or steering fence changed before dispatch.")
	}
	begin := command("-begin", "begin-dispatch")
	begin.Record = requestID
	attempt, err := execute(begin)
	if err != nil {
		return "", evaluatorRefused("The native dispatch claim was refused.")
	}
	if attempt.Status != "dispatch-once" {
		return "", errors.New("Previous native dispatch may have occurred; no replay is permitted")
	}
	begin.Revision = task.Revision
	dispatch := *task.Pending
	permit := func() error {
		if source.assert() != nil || !s.coordinatorEnabled() {
			return plane.ErrUnauthorized
		}
		_, e := s.sessionCoord.service.CheckTaskDispatch(source.node, owner, task.ID, begin)
		return e
	}
	var receipt nativeSteeringReceipt
	var sendErr error
	if action == "resume_goal" {
		receipt, sendErr = source.task.Resume(ctx, requestID, permit)
	} else {
		receipt, sendErr = source.task.Steer(ctx, requestID, text, permit)
	}
	detail := fmt.Sprintf("task=%s fence=%d dispatch=%s native_turn=%s; %s", task.ID, task.Fence, requestID, dispatch.NativeTurn, nativeTaskJSON(receipt))
	if task.Spec.ScopeKind == "conversation_advice" {
		detail = fmt.Sprintf("scope=conversation_advice record=%s fence=%d dispatch=%s; %s", task.ID, task.Fence, requestID, nativeTaskJSON(receipt))
	}
	if dispatch.OpenCode != nil && sendErr == nil && receipt.Outcome == "queued" && receipt.ClientID == requestID && receipt.Digest == inputDigest {
		return detail, evaluator.ErrSteeringQueued
	}
	if sendErr == nil && (action != "resume_goal" || matchingGoalResumeReceipt(receipt, dispatch)) && receipt.Outcome == "acknowledged" && receipt.Turn == dispatch.NativeTurn && receipt.ClientID == requestID && receipt.Digest == inputDigest {
		if err = s.recordNativeTaskReceipt(owner, source, task, dispatch, "acknowledged", receipt); err != nil {
			return detail, errors.New("Native acknowledgement observed but could not be retained; input not replayed")
		}
		return detail, nil
	}
	if errors.Is(sendErr, errCodexNotDispatched) || receipt.Outcome == "native_rejected" {
		if err = s.recordNativeTaskReceipt(owner, source, task, dispatch, "failed", receipt); err != nil {
			return detail, errors.New("Native no-input result could not be retained; input not replayed")
		}
		return detail, evaluatorRefused("Native task/fence precondition or runtime policy refused the input; original job retained.")
	}
	return detail, errors.New("Native acknowledgement unavailable; retained uncertainty requires readback, never resend")
}

func (s *Server) observeNativeTaskReceipts(ctx context.Context, owner, id string, audit func(plane.CoordinatorTask) error) {
	s.observeNativeReceipts(ctx, owner, "codex", id, audit)
}
func (s *Server) observeNativeReceipts(ctx context.Context, owner, runtime, id string, audit func(plane.CoordinatorTask) error) {

	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	pending, err := s.sessionCoord.service.PendingNativeTasks(node, owner, id)
	if err != nil || len(pending) == 0 {
		return
	}
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.coordinatorEnabled() {
		return
	}
	source, err := s.nativeSourceForRuntime(ctx, owner, runtime, id, true)
	if err != nil {
		return
	}
	for _, task := range pending {
		if task.Spec.Runtime != runtime {
			continue
		}
		resolved, e := s.reconcileNativeTask(ctx, owner, source, task)
		if e == nil && resolved && audit != nil {
			_ = audit(task)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// Existing coordinator maintenance owns this deterministic receipt work, even
// while model credentials are unavailable. No additional model/worker is started.
func (s *Server) maintainNativeTaskReceipts(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	defer s.maintainOpenCodeSteps(parent)
	ctx, stop := context.WithTimeout(parent, 8*time.Second)
	defer stop()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	pending, err := s.sessionCoord.service.PendingNativeTasks(node, "", "")
	if err != nil || len(pending) == 0 {
		return
	}
	seen := map[string]bool{}
	start := s.sessionCoord.receiptCursor % len(pending)
	for i := 0; i < len(pending) && len(seen) < 16; i++ {
		index := (start + i) % len(pending)
		s.sessionCoord.receiptCursor = (index + 1) % len(pending)
		task := pending[index]
		if task.Handoff != nil {
			continue
		} // The pinned execution host supplies continuation receipts.
		key := task.Owner + "\n" + task.Spec.Runtime + "\n" + task.Spec.NativeSession
		if seen[key] {
			continue
		}
		seen[key] = true
		engine, e := s.evaluatorFor(task.Owner)
		if e != nil {
			continue
		}
		s.observeNativeReceipts(ctx, task.Owner, task.Spec.Runtime, task.Spec.NativeSession, func(original plane.CoordinatorTask) error {
			if original.Pending.Action == "resume_goal" {
				return engine.RecordGoalResumePostcondition(original.Spec.Runtime+":"+original.Spec.NativeSession, original.ID, original.Pending.ID, original.Spec.NativeTask, original.Pending.Fence)
			}
			if original.Spec.ScopeKind == "conversation_advice" {
				return engine.RecordConversationAdviceReceipt(original.Spec.Runtime+":"+original.Spec.NativeSession, original.ID, original.Pending.ID, original.Pending.Fence)
			}
			return engine.RecordNativeReceipt(original.Spec.Runtime+":"+original.Spec.NativeSession, original.ID, original.Pending.ID, original.Pending.NativeTurn, original.Pending.Fence)
		})
		if ctx.Err() != nil {
			return
		}
	}
}

func (s *Server) nativeSourceForRuntime(ctx context.Context, owner, runtime, id string, readback bool) (coordinatorNativeSource, error) {
	if runtime == "codex" {
		return s.nativeTaskSource(ctx, owner, id, readback)
	}
	if runtime == "claude" {
		return s.claudeCoordinatorSource(ctx, owner, id)
	}
	if runtime == "opencode" {
		return s.openCodeCoordinatorSource(ctx, owner, id)
	}
	if runtime == "pi" {
		return s.piCoordinatorSource(ctx, owner, id)
	}
	return coordinatorNativeSource{}, errors.New("native runtime unavailable")
}
