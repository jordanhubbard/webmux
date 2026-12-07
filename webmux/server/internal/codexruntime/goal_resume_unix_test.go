//go:build unix

package codexruntime

import (
	"context"
	"errors"
	"testing"
)

func pausedGoalFixture(t *testing.T, ownerTransport bool) (*AuthorizedCatalog, *taskDaemonState, TaskSnapshot) {
	t.Helper()
	c, s, _ := taskCatalogFixture(t, ownerTransport)
	s.goal["status"] = "paused"
	s.goal["tokenBudget"] = int64(12000)
	s.status = "idle"
	s.turn["status"] = "completed"
	return c, s, readFixtureTask(t, c)
}

func TestGoalResumeStatusOnlyPreservesScopeBudgetAndReadsBack(t *testing.T) {
	c, s, task := pausedGoalFixture(t, true)
	if !task.CanResumeGoal() || task.CanSteer() {
		t.Fatal("paused resume/advice channels conflated")
	}
	receipt, err := c.ResumeGoal(context.Background(), "owner", task, allow)
	if err != nil || receipt.Outcome != "acknowledged" || s.writes != 1 {
		t.Fatal(receipt, err, s.writes)
	}
	current := readFixtureTask(t, c)
	if current.TaskID != task.TaskID || current.Revision != task.Revision || current.Goal.Objective != task.Goal.Objective || *current.Goal.TokenBudget != 12000 || !current.CanSteer() {
		t.Fatal("goal scope/budget changed")
	}
	page, err := c.GoalResumeReadback(context.Background(), "owner", task.Thread, receipt.Intent, allow)
	if err != nil || page.Outcome != "postcondition_observed" || s.writes != 1 {
		t.Fatal(page, err)
	}
	again, err := c.ResumeGoal(context.Background(), "owner", task, allow)
	if !errors.Is(err, ErrNotDispatched) || again.Outcome != "not_attempted" || s.writes != 1 {
		t.Fatal("stale paused intent replayed", again, err)
	}
}

func TestGoalResumeRejectsChangedOrUnauthorizedContextBeforeMutation(t *testing.T) {
	for _, kind := range []string{"read-only", "owner", "revoked", "scope", "budget", "incarnation", "blocked", "usageLimited", "budgetLimited", "complete", "active", "running-turn", "changed-turn", "private", "unloaded"} {
		t.Run(kind, func(t *testing.T) {
			c, s, task := pausedGoalFixture(t, kind != "read-only")
			owner := "owner"
			assert := allow
			switch kind {
			case "owner":
				owner = "foreign"
			case "revoked":
				assert = func() error { return ErrNotAuthorized }
			case "scope":
				s.goal["objective"] = "Changed goal"
			case "budget":
				s.goal["tokenBudget"] = int64(5000)
			case "incarnation":
				s.goal["createdAt"] = 101
			case "blocked", "usageLimited", "budgetLimited", "complete", "active":
				s.goal["status"] = kind
			case "changed-turn":
				s.turn["id"] = "a-new-paused-turn"
			case "running-turn":
				s.status = "active"
				s.turn["status"] = "inProgress"
			case "private":
				s.private = true
			case "unloaded":
				s.status = "notLoaded"
			}
			r, e := c.ResumeGoal(context.Background(), owner, task, assert)
			if !errors.Is(e, ErrNotDispatched) || r.Outcome != "not_attempted" || s.writes != 0 {
				t.Fatal("unsafe resume", r, e, s.writes)
			}
		})
	}
}

func TestGoalResumeNativeRefusalAndReadbackDoNotResend(t *testing.T) {
	c, s, task := pausedGoalFixture(t, true)
	s.reject = true
	r, e := c.ResumeGoal(context.Background(), "owner", task, allow)
	if e == nil || r.Outcome != "native_rejected" || s.writes != 1 {
		t.Fatal(r, e, s.writes)
	}
	page, e := c.GoalResumeReadback(context.Background(), "owner", task.Thread, r.Intent, allow)
	if e != nil || page.Outcome != "unknown" || s.writes != 1 {
		t.Fatal("readback resent", page, e)
	}
}

func TestGoalResumeChangedPostconditionRemainsUncertain(t *testing.T) {
	c, s, task := pausedGoalFixture(t, true)
	s.alter = func(method string) {
		if method == "thread/goal/get" && s.writes > 0 {
			s.goal["tokenBudget"] = int64(9000)
		}
	}
	receipt, err := c.ResumeGoal(context.Background(), "owner", task, allow)
	if !errors.Is(err, ErrTaskUnavailable) || receipt.Outcome != "unknown" || s.writes != 1 {
		t.Fatal("changed goal falsely acknowledged", receipt, err)
	}
	page, err := c.GoalResumeReadback(context.Background(), "owner", task.Thread, receipt.Intent, allow)
	if err != nil || page.Outcome != "unknown" || s.writes != 1 {
		t.Fatal("uncertain goal was retried or attributed", page, err)
	}
	s.alter = nil
	s.goal["tokenBudget"] = int64(12000)
	page, err = c.GoalResumeReadback(context.Background(), "owner", task.Thread, receipt.Intent, allow)
	if err != nil || page.Outcome != "postcondition_observed" || s.writes != 1 {
		t.Fatal("postcondition should be observed without claiming causation or resending", page, err)
	}
}
