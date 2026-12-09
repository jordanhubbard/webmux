package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func evaluatorDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func evaluatorRefused(reason string) error { return &evaluator.SteeringRefused{Reason: reason} }

// The dispatch callback is invoked only after durable intent, one attempt claim,
// a fresh exact-task check and a current steering fence. It retains the native
// API/terminal's independent target-incarnation and authorization checks.
func (s *Server) fencedEvaluatorSteer(ctx context.Context, owner string, o evaluator.Observation, instruction, requestID string, dispatch func() (string, error)) (string, error) {
	sourceID := o.BrokerSession
	if strings.HasPrefix(o.ID, "terminal:") {
		sourceID = strings.TrimPrefix(o.ID, "terminal:")
	}
	if strings.HasPrefix(o.ID, "codex:") && sourceID == "" {
		nativeID := strings.TrimPrefix(o.ID, "codex:")
		for _, candidate := range s.sessions.List(owner) {
			if candidate.State != "connected" || candidate.Recovery == nil || candidate.Recovery.Activity == nil || candidate.Recovery.Activity.NativeSessionID != nativeID {
				continue
			}
			if sourceID != "" {
				return "", evaluatorRefused("Multiple broker subjects match this native conversation; no task custodian was guessed.")
			}
			sourceID = candidate.ID
		}
	}
	if sourceID == "" {
		return "", evaluatorRefused("No authenticated broker task binding is available for this target; observation continues.")
	}
	native, err := s.sessions.ObserveCoordinatorTask(ctx, owner, sourceID)
	if err != nil {
		return "", evaluatorRefused("Native task identity or explicit project authority could not be verified; observation continues.")
	}
	if native.State != "in-progress" {
		return "", evaluatorRefused("The native task is paused, blocked or complete; no steering input was sent.")
	}
	if strings.HasPrefix(o.ID, "codex:") && (native.Runtime != "codex" || native.NativeSession != strings.TrimPrefix(o.ID, "codex:")) {
		return "", evaluatorRefused("The current native conversation differs from the observed target.")
	}
	if strings.HasPrefix(o.ID, "terminal:") && native.Runtime != "claude" {
		return "", evaluatorRefused("The guarded terminal is not a qualified Claude task.")
	}
	result, _, err := s.registerObservedCoordinatorTask(ctx, owner, sourceID, "", requestID+"-adopt", native)
	if err != nil {
		return "", evaluatorRefused("Explicit project authority or retained task identity is unavailable; observation continues.")
	}
	task := result.Task
	node := task.Authority
	inputDigest := evaluatorDigest("WebMux independent evaluator: " + instruction)
	holder := plane.SteeringHolder{Node: node, Instance: evaluatorDigest(hex.EncodeToString(s.nativeBridgeSecret[:]) + "\n" + owner)}
	inputsFor := func() ([]plane.MemberInput, error) {
		snapshots, e := s.coordinationSnapshots()
		if e != nil {
			return nil, e
		}
		for i := range snapshots {
			if snapshots[i].ID == sourceID && snapshots[i].Owner == owner {
				snapshots[i].CoordinationActivity = native.Session.CoordinationActivity
			}
		}
		return s.coordinationInputs(node, snapshots), nil
	}
	execute := func(c plane.TaskCommand) error {
		inputs, e := inputsFor()
		if e != nil {
			return e
		}
		r, e := s.sessionCoord.service.ExecuteTask(node, owner, inputs, c)
		if e == nil {
			task = r.Task
		}
		return e
	}
	command := func(id, action string) plane.TaskCommand {
		c := plane.TaskCommand{ID: id, Action: action, Task: task.ID, Project: task.Project, Revision: task.Revision, Holder: holder}
		if task.Lease != nil {
			c.Lease = task.Lease.ID
			c.Fence = task.Lease.Fence
		}
		return c
	}
	acquire := command(requestID+"-lease", "acquire")
	acquire.Lease = ""
	acquire.Fence = 0
	acquire.Seconds = 120
	if err = execute(acquire); err != nil {
		return "", evaluatorRefused("Another steering owner, pending native receipt or stale task prevents admission.")
	}
	prepare := command(requestID+"-prepare", "prepare")
	prepare.Dispatch = &plane.TaskDispatch{ID: requestID, Action: "steer", InputDigest: inputDigest, Target: task.Custodian}
	if err = execute(prepare); err != nil {
		return "", evaluatorRefused("The exact task or steering fence changed before intent admission.")
	}
	fresh, err := s.sessions.ObserveCoordinatorTask(ctx, owner, sourceID)
	if err != nil || fresh.State != "in-progress" || fresh.NativeSession != native.NativeSession || fresh.NativeTask != native.NativeTask || fresh.NativeRevision != native.NativeRevision || fresh.NativeIncarnation != native.NativeIncarnation {
		return "", evaluatorRefused("Native task identity changed before dispatch; the unsent intent remains fenced.")
	}
	begin := command(requestID+"-begin", "begin-dispatch")
	begin.Record = requestID
	inputs, err := inputsFor()
	if err != nil {
		return "", evaluatorRefused("Current task membership is unavailable.")
	}
	attempt, err := s.sessionCoord.service.ExecuteTask(node, owner, inputs, begin)
	if err != nil {
		return "", evaluatorRefused("The steering fence was refused before native dispatch.")
	}
	if attempt.Status != "dispatch-once" {
		return "", errors.New("Previous dispatch may have occurred; retained uncertainty forbids replay")
	}
	task = attempt.Task
	begin.Revision = task.Revision
	if _, err = s.sessionCoord.service.CheckTaskDispatch(node, owner, task.ID, begin); err != nil {
		return "", errors.New("Dispatch intent retained but its final fence is unavailable; no retry is permitted")
	}
	receipt, dispatchErr := dispatch()
	detail := fmt.Sprintf("task=%s fence=%d dispatch=%s; %s", task.ID, task.Fence, requestID, receipt)
	if dispatchErr != nil {
		return detail, dispatchErr
	}
	// Native admission alone cannot clear uncertainty. Only a fresh native ACK
	// from this invocation can resolve the exact retained input/target binding.
	var envelope struct {
		Receipt struct {
			ID     string                   `json:"id"`
			Native *codexMessageObservation `json:"native_observation"`
		} `json:"receipt"`
	}
	if json.Unmarshal([]byte(receipt), &envelope) == nil && envelope.Receipt.Native != nil && envelope.Receipt.Native.valid() && envelope.Receipt.Native.StartOutcome == "acknowledged" && envelope.Receipt.Native.StartedTurnID != "" {
		_, err = s.sessionCoord.service.RecordTaskNativeReceipt(node, owner, task.ID, plane.TaskNativeReceipt{Dispatch: requestID, Target: task.Custodian, InputDigest: inputDigest, Operation: envelope.Receipt.ID, NativeSession: native.NativeSession, NativeTask: native.NativeTask, NativeRevision: native.NativeRevision, State: "acknowledged", EvidenceDigest: evaluatorDigest(receipt)})
		if err != nil {
			return detail, errors.New("Native acknowledgement observed but task receipt persistence failed; not replayed")
		}
		return detail, nil
	}
	return detail, errors.New("Native admission or terminal paste is not an acknowledged task receipt; retained for readback, not replayed")
}

func nativeTaskSteeringBinding(subjects []string, permitted bool) (string, string) {
	if !permitted {
		return "", "Native runtime policy does not permit messages; observation only."
	}
	if len(subjects) == 0 {
		return "", "No fresh authenticated broker task binding; observation only."
	}
	if len(subjects) != 1 {
		return "", "Multiple broker subjects claim this conversation; observation only."
	}
	return subjects[0], ""
}

func terminalTaskSteeringReason(binding string) string {
	if binding == "" {
		return "No qualified native task and guarded Claude transport; observation only."
	}
	return ""
}
