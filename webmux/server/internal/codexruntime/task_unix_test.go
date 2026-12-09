//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type taskDaemonState struct {
	mu              sync.Mutex
	goal            map[string]any
	turn            map[string]any
	status          string
	private         bool
	turns           []any
	alter           func(string)
	writes          int
	reject          bool
	wrongACK        bool
	items           []any
	background      any
	backgroundPages map[string]any
	backgroundError bool
}

func (s *taskDaemonState) reply(t *testing.T, method string, r map[string]json.RawMessage) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.alter != nil {
		s.alter(method)
	}
	var params map[string]any
	if json.Unmarshal(r["params"], &params) != nil {
		t.Error("invalid request params")
	}
	if params["threadId"] != "thread-1" {
		t.Error("wrong task target")
	}
	var result any
	switch method {
	case "thread/read":
		thread := nativeThread("thread-1", "user", "/owned", false)
		thread["status"] = map[string]string{"type": s.status}
		if s.private {
			thread["threadSource"] = "cooperating.private.future:fixture"
		}
		result = map[string]any{"thread": thread}
	case "thread/backgroundTerminals/list":
		if params["limit"] != float64(32) || len(params) < 2 || len(params) > 3 {
			t.Error("unbounded background read")
		}
		if s.backgroundError {
			raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(r["id"]), "error": map[string]any{"code": -32601, "message": "PRIVATE backend refusal"}})
			return string(raw)
		}
		result = s.background
		if s.backgroundPages != nil {
			cursor, _ := params["cursor"].(string)
			result = s.backgroundPages[cursor]
		}
		if result == nil {
			result = map[string]any{"data": []any{}}
		}
	case "thread/goal/get":
		result = map[string]any{"goal": s.goal}
	case "thread/turns/list":
		if len(params) != 4 || params["limit"] != float64(1) || params["sortDirection"] != "desc" || params["itemsView"] != "summary" {
			t.Error("unbounded task read")
		}
		turns := []any{s.turn}
		if s.turns != nil {
			turns = s.turns
		}
		result = map[string]any{"data": turns}
	case "thread/items/list":
		items := s.items
		if items == nil {
			items = []any{}
		}
		result = map[string]any{"data": items, "nextCursor": "next-page"}
	case "thread/goal/set":
		s.writes++
		if len(params) != 3 || params["status"] != "active" || params["origin"] != "automatic" {
			t.Error("goal resume must be status-only with automatic provenance")
		}
		if s.reject {
			raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(r["id"]), "error": map[string]any{"code": -32602, "message": "goal resume rejected"}})
			return string(raw)
		}
		s.goal["status"] = "active"
		s.status = "active"
		s.turn["status"] = "inProgress"
		result = map[string]any{"goal": s.goal}
	case "turn/steer":
		s.writes++
		if len(params) != 4 || params["expectedTurnId"] != "turn-1" || params["clientUserMessageId"] != "review-one" {
			t.Error("missing exact-turn/correlation precondition")
		}
		if s.reject {
			raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(r["id"]), "error": map[string]any{"code": -32602, "message": "active turn changed"}})
			return string(raw)
		}
		id := "turn-1"
		if s.wrongACK {
			id = "a-different-turn"
		}
		result = map[string]any{"turnId": id}
	default:
		t.Error("unexpected task method", method)
	}
	raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(r["id"]), "result": result})
	return string(raw)
}
func newTaskDaemonState() *taskDaemonState {
	return &taskDaemonState{status: "active", goal: map[string]any{"threadId": "thread-1", "createdAt": 100, "objective": "PRIVATE ORIGINAL GOAL", "status": "active", "tokensUsed": 17, "timeUsedSeconds": 9, "tokenBudget": nil}, turn: map[string]any{"id": "turn-1", "status": "inProgress", "items": []any{}, "startedAt": 100, "durationMs": 1000}}
}
func taskCatalogFixture(t *testing.T, ownerTransport bool) (*AuthorizedCatalog, *taskDaemonState, *fixture) {
	t.Helper()
	state := newTaskDaemonState()
	f := daemon(t, func(m string, r map[string]json.RawMessage) string { return state.reply(t, m, r) })
	source := producer(t, "omni-codex", []string{}, []string{})
	if ownerTransport {
		return enrolledOwnerTransport(t, f, source), state, f
	}
	return enrolled(t, f, source), state, f
}
func readFixtureTask(t *testing.T, c *AuthorizedCatalog) TaskSnapshot {
	t.Helper()
	task, err := c.Task(context.Background(), "owner", Thread{ID: "thread-1", Cwd: "/owned", CreatedAt: 42}, allow)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestNativeTaskReadPreservesGoalIdentityWithoutLoggingOrMutation(t *testing.T) {
	c, state, f := taskCatalogFixture(t, false)
	first := readFixtureTask(t, c)
	if first.Kind != "goal" || first.TaskID != "goal:100" || !first.CanSteer() || first.Goal.TokensUsed != 17 || first.Goal.TimeUsedSeconds != 9 || len(first.NativeInstance) != 64 {
		t.Fatal("lost native task identity/counters", first)
	}
	raw, _ := json.Marshal(first)
	if strings.Contains(string(raw), "PRIVATE ORIGINAL GOAL") || strings.Contains(string(raw), "/owned") || strings.Contains(string(raw), c.client.realEndpoint) {
		t.Fatal("private task fields escaped projection")
	}
	state.mu.Lock()
	state.goal["tokensUsed"] = 99
	state.goal["timeUsedSeconds"] = 22
	state.turn["id"] = "turn-two"
	state.mu.Unlock()
	second := readFixtureTask(t, c)
	if second.TaskID != first.TaskID || second.Revision != first.Revision || second.NativeInstance != first.NativeInstance || second.Turn.ID == first.Turn.ID {
		t.Fatal("goal identity changed with progress")
	}
	state.mu.Lock()
	state.goal["objective"] = "CHANGED ORIGINAL SCOPE"
	state.mu.Unlock()
	third := readFixtureTask(t, c)
	if third.Revision == first.Revision {
		t.Fatal("changed goal scope kept revision")
	}
	for _, method := range f.methods() {
		switch method {
		case "initialize", "initialized", "thread/read", "thread/goal/get", "thread/turns/list", "thread/backgroundTerminals/list":
		default:
			t.Fatal("task observation mutated native worker", method)
		}
	}
}

func TestNativeTaskReadRefusesPrivateUnloadedMalformedAndChangingEvidence(t *testing.T) {
	for _, kind := range []string{"private", "unloaded", "bad-goal-thread", "bad-goal-status", "negative-usage", "missing-usage", "bad-turn-status", "too-many-turns", "goal-changed-during-read", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			c, s, _ := taskCatalogFixture(t, false)
			live := true
			s.mu.Lock()
			switch kind {
			case "private":
				s.private = true
			case "unloaded":
				s.status = "notLoaded"
			case "bad-goal-thread":
				s.goal["threadId"] = "foreign"
			case "bad-goal-status":
				s.goal["status"] = "imagined"
			case "negative-usage":
				s.goal["tokensUsed"] = -1
			case "missing-usage":
				delete(s.goal, "tokensUsed")
			case "bad-turn-status":
				s.turn["status"] = "imagined"
			case "too-many-turns":
				s.turns = []any{s.turn, s.turn}
			case "goal-changed-during-read":
				reads := 0
				s.alter = func(m string) {
					if m == "thread/goal/get" {
						reads++
						if reads == 2 {
							s.goal["createdAt"] = 101
						}
					}
				}
			case "revoked":
				s.alter = func(m string) {
					if m == "thread/goal/get" {
						live = false
					}
				}
			}
			s.mu.Unlock()
			// Revocation flag uses the same mutex as the fixture transport callback.
			assert := func() error {
				s.mu.Lock()
				defer s.mu.Unlock()
				if !live {
					return ErrNotAuthorized
				}
				return nil
			}
			_, err := c.Task(context.Background(), "owner", Thread{ID: "thread-1", Cwd: "/owned", CreatedAt: 42}, assert)
			if err == nil {
				t.Fatal("unqualified task evidence published")
			}
			s.mu.Lock()
			writes := s.writes
			s.mu.Unlock()
			if writes != 0 {
				t.Fatal("read sent input")
			}
		})
	}
}

func TestNativeTaskWithoutPersistentGoalUsesExactTurnAndKeepsInactiveStates(t *testing.T) {
	c, s, _ := taskCatalogFixture(t, false)
	s.mu.Lock()
	s.goal = nil
	s.mu.Unlock()
	task := readFixtureTask(t, c)
	if task.Kind != "turn" || task.TaskID != "turn-1" || !task.CanSteer() {
		t.Fatal(task)
	}
	for _, status := range []string{"paused", "usageLimited", "budgetLimited", "complete"} {
		s.mu.Lock()
		s.goal = newTaskDaemonState().goal
		s.goal["status"] = status
		s.mu.Unlock()
		if readFixtureTask(t, c).CanSteer() {
			t.Fatal("inactive goal steerable", status)
		}
	}
	s.mu.Lock()
	s.goal = nil
	s.status = "idle"
	s.turn["status"] = "completed"
	s.mu.Unlock()
	if readFixtureTask(t, c).CanSteer() {
		t.Fatal("idle completed task steerable")
	}
}

func TestNativeTaskSteeringRequiresOwnerTransportAndCurrentExactTurn(t *testing.T) {
	for _, kind := range []string{"acknowledged", "metadata-only", "changed-turn", "changed-scope", "blocked", "native-rejected", "wrong-ack"} {
		t.Run(kind, func(t *testing.T) {
			c, s, _ := taskCatalogFixture(t, kind != "metadata-only")
			task := readFixtureTask(t, c)
			s.mu.Lock()
			switch kind {
			case "changed-turn":
				s.turn["id"] = "next-turn"
			case "changed-scope":
				s.goal["objective"] = "different goal"
			case "blocked":
				s.goal["status"] = "blocked"
			case "native-rejected":
				s.reject = true
			case "wrong-ack":
				s.wrongACK = true
			}
			s.mu.Unlock()
			receipt, err := c.SteerTask(context.Background(), "owner", task, "review-one", "Preserve original task and mandatory validation.", allow)
			s.mu.Lock()
			writes := s.writes
			s.mu.Unlock()
			switch kind {
			case "acknowledged":
				if err != nil || receipt.Outcome != "acknowledged" || receipt.TurnID != "turn-1" || writes != 1 {
					t.Fatal(receipt, err, writes)
				}
			case "native-rejected":
				if err == nil || receipt.Outcome != "native_rejected" || receipt.NativeCode == nil || writes != 1 {
					t.Fatal(receipt, err, writes)
				}
			case "wrong-ack":
				if err == nil || receipt.Outcome != "unknown" || writes != 1 {
					t.Fatal(receipt, err, writes)
				}
			default:
				if !errors.Is(err, ErrNotDispatched) || writes != 0 {
					t.Fatal("stale/unauthorized effect", receipt, err, writes)
				}
			}
		})
	}
}

func TestNativeTaskReceiptReadbackIsExactAndNeverResends(t *testing.T) {
	for _, kind := range []string{"observed", "missing", "wrong-digest", "wrong-turn", "duplicate", "long-input", "late-after-task-change"} {
		t.Run(kind, func(t *testing.T) {
			c, s, f := taskCatalogFixture(t, false)
			task := readFixtureTask(t, c)
			text := "original steering input"
			if kind == "long-input" {
				text = strings.Repeat("x", 8000)
			}
			digest := sha256.Sum256([]byte(text))
			inputDigest := hex.EncodeToString(digest[:])
			turn := "turn-1"
			if kind == "wrong-turn" {
				turn = "different-turn"
			}
			body := text
			if kind == "wrong-digest" {
				body = "a different instruction"
			}
			item := map[string]any{"turnId": turn, "item": map[string]any{"id": "native-input-one", "type": "userMessage", "clientId": "review-one", "content": []any{map[string]any{"type": "text", "text": body}}}}
			s.mu.Lock()
			s.items = []any{item}
			if kind == "missing" {
				s.items = []any{}
			}
			if kind == "duplicate" {
				s.items = append(s.items, item)
			}
			if kind == "late-after-task-change" {
				s.goal["createdAt"] = 101
				s.goal["status"] = "complete"
				s.turn["id"] = "a-later-turn"
			}
			s.mu.Unlock()
			page, err := c.SteeringReceipt(context.Background(), "owner", task, "review-one", inputDigest, "", allow)
			switch kind {
			case "wrong-digest", "wrong-turn", "duplicate":
				if err == nil {
					t.Fatal("unbound receipt accepted", page)
				}
			case "missing":
				if err != nil || page.Receipt.Outcome != "unknown" || page.NextCursor == nil {
					t.Fatal("absence became definitive failure", page, err)
				}
			default:
				if err != nil || page.Receipt.Outcome != "acknowledged" || page.NativeMessageID != "native-input-one" || page.Receipt.TurnID != "turn-1" {
					t.Fatal(page, err)
				}
			}
			for _, m := range f.methods() {
				if m == "turn/steer" || strings.Contains(m, "queue") || m == "thread/resume" {
					t.Fatal("readback sent input", m)
				}
			}
		})
	}
}

func TestLoadedTaskCandidatesAvoidHistoryAndEnforceFreshPrivacy(t *testing.T) {
	for _, kind := range []string{"public", "private", "duplicate", "oversized", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			live := atomic.Bool{}
			live.Store(true)
			f := daemon(t, func(method string, r map[string]json.RawMessage) string {
				var result any
				if method == "thread/loaded/list" {
					var params map[string]any
					json.Unmarshal(r["params"], &params)
					if len(params) != 1 || params["limit"] != float64(32) {
						t.Error("unbounded loaded sample")
					}
					ids := []string{"loaded-one"}
					if kind == "duplicate" {
						ids = append(ids, ids[0])
					}
					if kind == "oversized" {
						for i := 0; i < 32; i++ {
							ids = append(ids, fmt.Sprint(i))
						}
					}
					result = map[string]any{"data": ids, "nextCursor": nil}
					if kind == "revoked" {
						live.Store(false)
					}
				} else if method == "thread/read" {
					source := "user"
					if kind == "private" {
						source = "cooperating.private.future:fixture"
					}
					row := nativeThread("loaded-one", source, "/owned", false)
					row["status"] = map[string]any{"type": "active"}
					result = map[string]any{"thread": row}
				} else {
					t.Error("loaded sampling scanned historical work or mutated native", method)
				}
				raw, _ := json.Marshal(map[string]any{"id": json.RawMessage(r["id"]), "result": result})
				return string(raw)
			})
			source := producer(t, "loaded-task-fixture", []string{}, []string{})
			c := enrolled(t, f, source)
			page, err := c.Loaded(context.Background(), "owner", func() error {
				if !live.Load() {
					return ErrNotAuthorized
				}
				return nil
			})
			switch kind {
			case "public":
				if err != nil || len(page.Data) != 1 || page.Data[0].ID != "loaded-one" {
					t.Fatal(page, err)
				}
			case "private":
				if err != nil || len(page.Data) != 0 {
					t.Fatal("private loaded task escaped", page, err)
				}
			default:
				if err == nil {
					t.Fatal("unqualified loaded sample published", page)
				}
			}
		})
	}
}

func TestReceiptContextQualifiesUnloadedThreadWithoutReadingGoal(t *testing.T) {
	c, state, _ := taskCatalogFixture(t, false)
	original := readFixtureTask(t, c)
	state.mu.Lock()
	state.status = "notLoaded"
	state.alter = func(method string) {
		if method != "thread/read" {
			t.Error("receipt context performed task operation", method)
		}
	}
	state.mu.Unlock()
	snapshot, err := c.ReceiptContext(context.Background(), "owner", original.Thread, allow)
	if err != nil || snapshot.NativeInstance != original.NativeInstance || snapshot.Turn != nil || snapshot.Goal != nil || snapshot.CanSteer() {
		t.Fatal(snapshot, err)
	}
}

func TestNativeBlockedGoalActiveTurnAcceptsGuidanceWithoutGoalResume(t *testing.T) {
	c, s, _ := taskCatalogFixture(t, true)
	s.mu.Lock()
	s.goal["status"] = "blocked"
	s.mu.Unlock()
	original := readFixtureTask(t, c)
	if !original.CanSteer() || original.CanResumeGoal() {
		t.Fatal("An active owner turn must accept guidance without resuming its blocked goal")
	}
	receipt, err := c.SteerTask(context.Background(), "owner", original, "review-one", "Preserve original task and mandatory validation.", allow)
	if err != nil || receipt.Outcome != "acknowledged" || receipt.TurnID != original.Turn.ID {
		t.Fatal(receipt, err)
	}
	after := readFixtureTask(t, c)
	if after.Goal.Status != "blocked" || after.Goal.ObjectiveSHA256 != original.Goal.ObjectiveSHA256 || after.Goal.TokensUsed != original.Goal.TokensUsed || after.Goal.TimeUsedSeconds != original.Goal.TimeUsedSeconds || after.Revision != original.Revision {
		t.Fatal("Guidance changed the original goal or its usage")
	}
	s.mu.Lock()
	writes := s.writes
	s.status = "idle"
	s.turn["status"] = "completed"
	s.mu.Unlock()
	stopped := readFixtureTask(t, c)
	if writes != 1 || stopped.CanSteer() || stopped.CanResumeGoal() {
		t.Fatal("A stopped blocked goal must remain stopped", writes)
	}
}
