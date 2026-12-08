//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func checkpointPauseFixture(t *testing.T, kind string) (*AuthorizedCatalog, *taskDaemonState, TaskSnapshot, *fixture) {
	t.Helper()
	s := newTaskDaemonState()
	s.goal["tokenBudget"] = int64(12000)
	f := daemon(t, func(method string, request map[string]json.RawMessage) string {
		if method != "thread/loaded/list" && method != "turn/interrupt" && method != "thread/goal/set" {
			return s.reply(t, method, request)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		var p map[string]any
		if json.Unmarshal(request["params"], &p) != nil {
			t.Error("bad checkpoint parameters")
		}
		var result any = map[string]any{}
		switch method {
		case "thread/loaded/list":
			if len(p) != 1 || p["limit"] != float64(2) {
				t.Error("loaded read must be bounded")
			}
			ids := []string{"thread-1"}
			if kind == "second-thread" {
				ids = append(ids, "private-other-task")
			}
			result = map[string]any{"data": ids}
			if kind == "partial" {
				result.(map[string]any)["nextCursor"] = "another-page"
			}
		case "thread/goal/set":
			s.writes++
			if len(p) != 3 || p["threadId"] != "thread-1" || p["status"] != "paused" || p["origin"] != "automatic" {
				t.Error("checkpoint pause changed more than goal status")
			}
			if kind == "refused" {
				raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(request["id"]), "error": map[string]any{"code": -32602, "message": "refused"}})
				return string(raw)
			}
			s.goal["status"] = "paused"
			if kind == "changed-after-pause" {
				s.goal["tokenBudget"] = int64(9000)
			}
		case "turn/interrupt":
			s.writes++
			if len(p) != 2 || p["threadId"] != "thread-1" || p["turnId"] != "turn-1" {
				t.Error("checkpoint interrupt lost its exact turn")
			}
			s.status = "idle"
			s.turn["status"] = "interrupted"
			// Preserve and report usage accrued up to the boundary.
			s.goal["tokensUsed"] = int64(31)
			s.goal["timeUsedSeconds"] = int64(19)
		}
		raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(request["id"]), "result": result})
		return string(raw)
	})
	c := enrolledOwnerTransport(t, f, producer(t, "checkpoint-fixture", []string{}, []string{}))
	// Test-only role injection. Production installs this only after kernel peer,
	// executable, birth and dedicated execution-domain verification.
	c.client.managedCheck = allow
	return c, s, readFixtureTask(t, c), f
}

func TestManagedCheckpointPausePreservesGoalAndObservesExactTurn(t *testing.T) {
	c, s, before, _ := checkpointPauseFixture(t, "success")
	r, err := c.PauseForCheckpoint(context.Background(), "owner", before, allow)
	if err != nil || r.Outcome != "native_boundary_observed" || s.writes != 2 {
		t.Fatal(r, err, s.writes)
	}
	after := r.Snapshot
	if after.NativeStatus != "idle" || after.Goal.Status != "paused" || after.Turn.Status != "interrupted" || after.Turn.ID != before.Turn.ID || !sameCheckpointGoal(before, after) || after.Goal.Objective != before.Goal.Objective || after.Goal.TokensUsed != 31 || after.Goal.TimeUsedSeconds != 19 {
		t.Fatal("original scope/accounting or turn lost at pause boundary", after)
	}
	// A stale active observation cannot issue the pause a second time.
	if _, err = c.PauseForCheckpoint(context.Background(), "owner", before, allow); !errors.Is(err, ErrNotDispatched) || s.writes != 2 {
		t.Fatal("stale active pause replayed", err, s.writes)
	}
	// An already paused/idle source can be observed without another mutation.
	r, err = c.PauseForCheckpoint(context.Background(), "owner", after, allow)
	if err != nil || r.Outcome != "native_boundary_observed" || s.writes != 2 {
		t.Fatal("paused readback changed the source", r, err, s.writes)
	}
}

func TestManagedCheckpointPauseRefusesUnownedChangedOrSharedSources(t *testing.T) {
	for _, kind := range []string{"global", "lost-peer", "owner", "revoked", "scope", "budget", "incarnation", "new-turn", "blocked", "private", "unloaded", "second-thread", "partial", "regressed-usage"} {
		t.Run(kind, func(t *testing.T) {
			c, s, before, _ := checkpointPauseFixture(t, kind)
			owner, assert := "owner", allow
			switch kind {
			case "global":
				c.client.managedCheck = nil
			case "lost-peer":
				c.client.managedCheck = func() error { return ErrNotAuthorized }
			case "owner":
				owner = "another-owner"
			case "revoked":
				assert = func() error { return ErrNotAuthorized }
			case "scope":
				s.goal["objective"] = "different task"
			case "budget":
				s.goal["tokenBudget"] = int64(7000)
			case "incarnation":
				s.goal["createdAt"] = int64(101)
			case "new-turn":
				s.turn["id"] = "different-turn"
			case "blocked":
				s.goal["status"] = "blocked"
			case "private":
				s.private = true
			case "unloaded":
				s.status = "notLoaded"
			case "regressed-usage":
				s.goal["tokensUsed"] = int64(1)
			}
			r, err := c.PauseForCheckpoint(context.Background(), owner, before, assert)
			if !errors.Is(err, ErrNotDispatched) || r.Outcome != "not_attempted" || s.writes != 0 {
				t.Fatal("unsafe checkpoint mutation", kind, r, err, s.writes)
			}
		})
	}
}

func TestManagedCheckpointPauseDoesNotInterruptChangedPostcondition(t *testing.T) {
	for _, kind := range []string{"refused", "changed-after-pause"} {
		t.Run(kind, func(t *testing.T) {
			c, s, before, _ := checkpointPauseFixture(t, kind)
			r, err := c.PauseForCheckpoint(context.Background(), "owner", before, allow)
			if err == nil || r.Outcome != "unknown" || s.writes != 1 {
				t.Fatal("uncertain pause crossed into interruption", r, err, s.writes)
			}
		})
	}
}

func TestCheckpointMutationTransportRequiresPrivateTypesAndManagedRole(t *testing.T) {
	for _, managed := range []bool{false, true} {
		for _, kind := range []string{"pause-map", "interrupt-map", "replace-objective", "wrong-private-method", "pause-private", "interrupt-private"} {
			if managed && (kind == "pause-private" || kind == "interrupt-private") {
				continue // Positive typed paths are exercised end-to-end above.
			}
			t.Run(kind+map[bool]string{false: "-global", true: "-managed"}[managed], func(t *testing.T) {
				c, s, _, _ := checkpointPauseFixture(t, "success")
				if !managed {
					c.client.managedCheck = nil
				}
				method, params := "thread/goal/set", any(map[string]any{"threadId": "thread-1", "status": "paused", "origin": "automatic"})
				switch kind {
				case "interrupt-map":
					method, params = "turn/interrupt", map[string]any{"threadId": "thread-1", "turnId": "turn-1"}
				case "replace-objective":
					params.(map[string]any)["objective"] = "new goal"
				case "wrong-private-method":
					method, params = "turn/interrupt", managedPauseParams{"thread-1"}
				case "pause-private":
					params = managedPauseParams{"thread-1"}
				case "interrupt-private":
					method, params = "turn/interrupt", managedInterruptParams{"thread-1", "turn-1"}
				}
				var reply any
				if err := c.client.call(context.Background(), 29, method, params, &reply, allow); !errors.Is(err, ErrProtocol) || s.writes != 0 {
					t.Fatal("checkpoint role/type restriction bypassed", err, s.writes)
				}
			})
		}
	}
}
