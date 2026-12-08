//go:build unix

package codexruntime

import (
	"context"
	"errors"
	"testing"
)

func TestCheckpointContinuationTransportRejectsOrdinaryOrUntypedMutations(t *testing.T) {
	negative := int64(-1)
	for _, tc := range []struct {
		name, method string
		params       any
		managed      bool
	}{
		{"global-source-goal", "thread/goal/set", managedSourceGoal{Thread: "thread-1", Objective: "explicit owner goal"}, false},
		{"untyped-source-goal", "thread/goal/set", map[string]any{"threadId": "thread-1", "objective": "new goal", "status": "paused", "origin": "user"}, true},
		{"source-goal-budget", "thread/goal/set", managedSourceGoal{Thread: "thread-1", Objective: "explicit", Budget: &negative}, true},
		{"source-goal-empty", "thread/goal/set", managedSourceGoal{Thread: "thread-1"}, true},
		{"source-goal-wrong-method", "thread/resume", managedSourceGoal{Thread: "thread-1", Objective: "explicit"}, true},
		{"global-goal", "thread/goal/set", managedCheckpointGoal{Thread: "thread-1", Objective: "original scope"}, false},
		{"global-history", "thread/resume", managedCheckpointResume{Thread: "thread-1", Path: "/native/sessions/rollout.jsonl", Cwd: "/work"}, false},
		{"untyped-goal", "thread/goal/set", map[string]any{"threadId": "thread-1", "objective": "replacement", "status": "paused", "origin": "automatic"}, true},
		{"untyped-path", "thread/resume", map[string]any{"threadId": "thread-1", "path": "/native/rollout.jsonl", "cwd": "/work", "excludeTurns": true}, true},
		{"ordinary-overrides", "thread/resume", map[string]any{"threadId": "thread-1", "excludeTurns": true, "model": "different"}, false},
		{"budget", "thread/goal/set", managedCheckpointGoal{Thread: "thread-1", Objective: "original", Budget: &negative}, true},
		{"empty-objective", "thread/goal/set", managedCheckpointGoal{Thread: "thread-1"}, true},
		{"relative-history", "thread/resume", managedCheckpointResume{Thread: "thread-1", Path: "relative", Cwd: "/work"}, true},
		{"wrong-method", "thread/resume", managedCheckpointGoal{Thread: "thread-1", Objective: "original"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog, state, _, _ := checkpointPauseFixture(t, "success")
			if !tc.managed {
				catalog.client.managedCheck = nil
			}
			var result any
			if err := catalog.client.call(context.Background(), 90, tc.method, tc.params, &result, allow); !errors.Is(err, ErrProtocol) {
				t.Fatal("unsafe continuation dispatch allowed", err)
			}
			if state.writes != 0 {
				t.Fatal("rejected input reached native mutations", state.writes)
			}
		})
	}
}
