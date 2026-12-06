package httpapi

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func TestEvaluatorTaskFenceDispatchesOnceAndRequiresNativeAcknowledgement(t *testing.T) {
	for _, test := range []struct {
		name, receipt string
		acknowledged  bool
	}{
		{"native-ack", `{"receipt":{"id":"queued:original","native_observation":{"startOutcome":"acknowledged","startedTurnId":"turn-original"}}}`, true},
		{"admission-is-not-ack", `{"receipt":{"id":"queued:original","disposition":"admitted"}}`, false},
		{"malformed-ack", `{"receipt":{"id":"queued:original","native_observation":{"startOutcome":"acknowledged"}}}`, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, _, original, launches := taskAdoptionFixture(t)
			o := evaluator.Observation{ID: "codex:cadc08a9-0d73-4b44-af10-084a60b44f5b", BrokerSession: original.ID, CanSteer: true}
			calls := 0
			send := func() (string, error) { calls++; return test.receipt, nil }
			detail, err := s.fencedEvaluatorSteer(context.Background(), "owner", o, "Preserve original scope.", "review-one", send)
			if (err == nil) != test.acknowledged || calls != 1 || !strings.Contains(detail, "fence=1") {
				t.Fatalf("dispatch count=%d err=%v detail=%q", calls, err, detail)
			}
			_, err = s.fencedEvaluatorSteer(context.Background(), "owner", o, "Preserve original scope.", "review-one", send)
			if err == nil || calls != 1 {
				t.Fatalf("replayed native effect count=%d err=%v", calls, err)
			}
			node, _ := s.coordinationNode()
			inventory, err := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
			if err != nil || len(inventory.Tasks) != 1 {
				t.Fatal(inventory, err)
			}
			task := inventory.Tasks[0]
			if task.Custodian.Session != original.ID || task.ExecutionState != "observed; execution unconfirmed" || launches.Load() != 1 {
				t.Fatal("steering transferred or completed original job", task)
			}
			if test.acknowledged {
				if task.Pending != nil {
					t.Fatal("fresh native acknowledgement not retained", task)
				}
			} else if task.Pending == nil || task.Pending.State != "uncertain" {
				t.Fatal("admission cleared uncertainty", task)
			}
		})
	}
}

func TestEvaluatorTaskFenceRefusesChangedNativeBindingBeforeEffect(t *testing.T) {
	s, _, _, original, _ := taskAdoptionFixture(t)
	o := evaluator.Observation{ID: "codex:a-different-conversation", BrokerSession: original.ID, CanSteer: true}
	_, err := s.fencedEvaluatorSteer(context.Background(), "owner", o, "Do work.", "wrong-binding", func() (string, error) { t.Fatal("dispatched mismatched native task"); return "", nil })
	var refused *evaluator.SteeringRefused
	if !errors.As(err, &refused) {
		t.Fatal("expected definite refusal", err)
	}
	node, _ := s.coordinationNode()
	inventory, err := s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if err != nil || len(inventory.Tasks) != 0 {
		t.Fatal("mismatched binding mutated task custody", inventory, err)
	}
}

func TestNativeTaskSteeringBindingRequiresOneSubjectAndNativePermission(t *testing.T) {
	for _, test := range []struct {
		subjects           []string
		permitted, allowed bool
	}{
		{nil, true, false}, {[]string{"one", "two"}, true, false}, {[]string{"one"}, false, false}, {[]string{"one"}, true, true},
	} {
		binding, reason := nativeTaskSteeringBinding(test.subjects, test.permitted)
		if (binding != "") != test.allowed || (reason == "") != test.allowed {
			t.Fatal(test, binding, reason)
		}
	}
}

func TestEvaluatorTaskFenceDoesNotResumeBlockedOrCompletedNativeTask(t *testing.T) {
	for _, state := range []int32{1, 2} {
		s, _, p, original, _ := taskAdoptionFixture(t)
		p.taskState.Store(state)
		o := evaluator.Observation{ID: "codex:cadc08a9-0d73-4b44-af10-084a60b44f5b", BrokerSession: original.ID, CanSteer: true}
		_, err := s.fencedEvaluatorSteer(context.Background(), "owner", o, "Do work.", "no-resumption", func() (string, error) { t.Fatal("resumed inactive task"); return "", nil })
		var refused *evaluator.SteeringRefused
		if !errors.As(err, &refused) {
			t.Fatal("expected definite refusal", err)
		}
	}
}
