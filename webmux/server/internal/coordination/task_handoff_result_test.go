package coordination

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

func handoffResultFixture(t *testing.T) (*harness, CoordinatorTask, HandoffResultRecord) {
	t.Helper()
	h, original, in := handoffDestinationFixture(t, true)
	ready, err := h.s.RecordHandoffDestinationReady(testNode, "owner", in)
	if err != nil {
		t.Fatal(err)
	}
	start, err := h.s.AuthorizeHandoffDestinationStart(testNode, "owner", HandoffDestinationCommand{Request: "start-result-fixture", Task: original.ID, ID: in.ID, Revision: ready.Task.Revision, Fence: ready.Task.Fence, Continuation: in.Continuation.Digest()})
	if err != nil {
		t.Fatal(err)
	}
	intent := in.Continuation.Goal
	intent.PausedTurnID = "final-native-turn"
	result := HandoffResult{Goal: intent, GoalStatus: "complete", NativeStatus: "idle", TurnStatus: "completed", NativeObservedAt: h.now.Add(time.Second), Tokens: 44, Seconds: 7, TotalTokens: 164, TotalSeconds: 37, Checkpoint: strings.Repeat("4", 64), Accounting: strings.Repeat("5", 64), Stop: executiondomain.StopReceipt{Source: in.Continuation.Domain, VerifiedAt: h.now.Add(2 * time.Second), Frozen: true, Verification: "pinned-cgroup-empty-after-manager-stop"}}
	return h, original, HandoffResultRecord{HandoffDestinationCommand: HandoffDestinationCommand{Request: "record-original-result", Task: original.ID, ID: in.ID, Revision: start.Task.Revision, Fence: start.Task.Fence, Continuation: in.Continuation.Digest()}, Result: result}
}
func TestHandoffOneAcceptedResultClosesOriginalAcrossLostReplies(t *testing.T) {
	h, original, in := handoffResultFixture(t)
	ready, err := h.s.RecordHandoffResult(testNode, "owner", in)
	if err != nil || ready.Task.ID != original.ID || ready.Task.Handoff.State != "result-ready" || ready.Task.Handoff.Acceptance != nil || !reflect.DeepEqual(ready.Task.Spec, original.Spec) {
		t.Fatal("result declared success or replaced original", ready, err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	replay, err := h.s.RecordHandoffResult(testNode, "owner", in)
	if err != nil || replay.Status != "handoff-retained" || !reflect.DeepEqual(replay.Task, ready.Task) {
		t.Fatal("lost result acknowledgement duplicated result", replay, err)
	}
	accept := HandoffResultAcceptance{HandoffDestinationCommand: HandoffDestinationCommand{Request: "accept-original-result", Task: original.ID, ID: in.ID, Revision: ready.Task.Revision, Fence: ready.Task.Fence, Continuation: in.Continuation}, Result: in.Result.Digest(), Policy: ready.Task.Handoff.AcceptancePolicy, Validation: strings.Repeat("6", 64)}
	accepted, err := h.s.AcceptHandoffResult(testNode, "owner", accept)
	if err != nil || accepted.Status != "original-task-complete" || accepted.Task.Handoff.State != "complete" || accepted.Task.ID != original.ID || !reflect.DeepEqual(accepted.Task.Spec, original.Spec) || accepted.Task.Handoff.Result.TotalTokens != 164 {
		t.Fatal("acceptance lost original identity/accounting", accepted, err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	again, err := h.s.AcceptHandoffResult(testNode, "owner", accept)
	if err != nil || again.Status != "handoff-retained" || !reflect.DeepEqual(again.Task, accepted.Task) {
		t.Fatal("acceptance replay changed original", again, err)
	}
	accept.Request = "different-accepted-result"
	accept.Revision = accepted.Task.Revision
	if _, err = h.s.AcceptHandoffResult(testNode, "owner", accept); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("original task accepted twice", err)
	}
	rows, err := h.s.TaskInventory(testNode, "owner", original.Project, "", 100)
	if err != nil || len(rows.Tasks) != 1 || rows.Tasks[0].ID != original.ID {
		t.Fatal("completion created a replacement task", rows, err)
	}
}
func TestHandoffResultRejectsClaimsWithoutNativeStopScopeAndAccounting(t *testing.T) {
	for _, kind := range []string{"active", "busy", "turn", "scope", "budget", "native", "no-stop", "unfrozen", "wrong-domain", "total-reset", "overflow", "time-order", "fence"} {
		t.Run(kind, func(t *testing.T) {
			h, original, in := handoffResultFixture(t)
			switch kind {
			case "active":
				in.Result.GoalStatus = "active"
			case "busy":
				in.Result.NativeStatus = "active"
			case "turn":
				in.Result.TurnStatus = "inProgress"
			case "scope":
				in.Result.Goal.ObjectiveSHA256 = strings.Repeat("7", 64)
			case "budget":
				n := int64(1000)
				in.Result.Goal.TokenBudget = &n
			case "native":
				in.Result.Goal.NativeInstance = strings.Repeat("7", 64)
			case "no-stop":
				in.Result.Stop.Verification = "process-not-found"
			case "unfrozen":
				in.Result.Stop.Frozen = false
			case "wrong-domain":
				in.Result.Stop.Source = original.Handoff.Domain
			case "total-reset":
				in.Result.TotalTokens = in.Result.Tokens
			case "overflow":
				in.Result.Tokens = math.MaxInt64
			case "time-order":
				in.Result.NativeObservedAt = in.Result.Stop.VerifiedAt.Add(time.Second)
			case "fence":
				in.Fence++
			}
			if _, err := h.s.RecordHandoffResult(testNode, "owner", in); err == nil {
				t.Fatal("unverified result accepted", kind)
			}
			task, err := h.s.NativeHandoffTask(testNode, "owner", original.ID)
			if err != nil || task.Handoff.Result != nil || task.Handoff.Acceptance != nil || task.Handoff.State != "destination-start-pending" {
				t.Fatal("rejected result mutated task", task, err)
			}
		})
	}
}
func TestHandoffAcceptanceRequiresOriginalPolicyAndExactResult(t *testing.T) {
	for _, kind := range []string{"policy", "result", "validation", "fence"} {
		t.Run(kind, func(t *testing.T) {
			h, original, in := handoffResultFixture(t)
			ready, err := h.s.RecordHandoffResult(testNode, "owner", in)
			if err != nil {
				t.Fatal(err)
			}
			a := HandoffResultAcceptance{HandoffDestinationCommand: HandoffDestinationCommand{Request: "accept-policy-test", Task: original.ID, ID: in.ID, Revision: ready.Task.Revision, Fence: ready.Task.Fence, Continuation: in.Continuation}, Result: in.Result.Digest(), Policy: ready.Task.Handoff.AcceptancePolicy, Validation: strings.Repeat("6", 64)}
			switch kind {
			case "policy":
				a.Policy = strings.Repeat("7", 64)
			case "result":
				a.Result = strings.Repeat("7", 64)
			case "validation":
				a.Validation = "model-says-passed"
			case "fence":
				a.Fence++
			}
			if _, err = h.s.AcceptHandoffResult(testNode, "owner", a); err == nil {
				t.Fatal("acceptance gate bypassed", kind)
			}
			retained, err := h.s.NativeHandoffTask(testNode, "owner", original.ID)
			if err != nil || retained.Handoff.State != "result-ready" || retained.Handoff.Acceptance != nil {
				t.Fatal(retained, err)
			}
		})
	}
}
