//go:build unix

package codexruntime

import (
	"context"
	"errors"
	"testing"
)

func TestCompletedGoalRequiresNativeQuiescence(t *testing.T) {
	base := TaskSnapshot{Kind: "goal", NativeStatus: "idle", Goal: &TaskGoal{Status: "complete"}, Turn: &TaskTurn{Status: "completed"}}
	if !base.CompletedGoal() {
		t.Fatal("completed idle native goal unavailable")
	}
	for _, state := range []string{"failed", "interrupted"} {
		sample := base
		sample.Turn = &TaskTurn{Status: state}
		if !sample.CompletedGoal() {
			t.Fatal("stopped native turn unavailable", state)
		}
	}
	for _, reason := range []string{"active-thread", "active-goal", "blocked-goal", "in-flight-final-turn", "missing-turn", "turn-without-goal", "missing-goal", "unknown-turn"} {
		sample := base
		switch reason {
		case "active-thread":
			sample.NativeStatus = "active"
		case "active-goal":
			sample.Goal = &TaskGoal{Status: "active"}
		case "blocked-goal":
			sample.Goal = &TaskGoal{Status: "blocked"}
		case "in-flight-final-turn":
			sample.Turn = &TaskTurn{Status: "inProgress"}
		case "missing-turn":
			sample.Turn = nil
		case "turn-without-goal":
			sample.Kind = "turn"
		case "missing-goal":
			sample.Goal = nil
		case "unknown-turn":
			sample.Turn = &TaskTurn{Status: "unknown"}
		}
		if sample.CompletedGoal() {
			t.Fatal("uncertain state released execution", reason)
		}
	}
}

func TestProductionNativeClientsCannotSetGoalCompletion(t *testing.T) {
	for _, owner := range []bool{false, true} {
		catalog, _, peer := taskCatalogFixture(t, owner)
		for _, params := range []map[string]any{
			{"threadId": "thread-1", "status": "complete", "origin": "user"},
			{"threadId": "thread-1", "status": "complete", "origin": "automatic"},
			{"threadId": "thread-1", "status": "active", "origin": "user"},
			{"threadId": "thread-1", "status": "active", "origin": "automatic", "objective": "replacement"},
			{"threadId": "thread-1", "status": "active", "origin": "automatic", "tokenBudget": 999},
			{"threadId": "", "status": "active", "origin": "automatic"},
		} {
			var result any
			if err := catalog.client.call(context.Background(), 20, "thread/goal/set", params, &result, allow); !errors.Is(err, ErrProtocol) {
				t.Fatal("production client permitted unsupported goal mutation", owner, err)
			}
			for _, method := range peer.methods() {
				// The initialized notification can arrive after Dial returns. It
				// must not be mistaken for a refused goal mutation being sent.
				if method == "thread/goal/set" {
					t.Fatal("unsupported goal mutation reached native transport")
				}
			}
		}
	}
}
