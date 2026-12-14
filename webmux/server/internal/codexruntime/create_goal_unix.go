//go:build unix

package codexruntime

import (
	"context"
	"strings"
	"unicode/utf8"
)

type managedSourceGoal struct {
	Thread, Objective string
	Budget            *int64
}

func validSourceGoal(p managedSourceGoal) bool {
	return safeText(p.Thread, 192) && strings.TrimSpace(p.Objective) != "" && utf8.ValidString(p.Objective) && len(p.Objective) <= 4000 && (p.Budget == nil || *p.Budget > 0)
}

// CreateManagedGoal is explicit owner creation, not evaluator advice or history
// adoption. Its caller reserves one original before entering. The new private
// worker must have no other thread; only the exact user-provided objective is
// installed, paused, without changing model, sandbox or approval defaults.
func (c *AuthorizedCatalog) CreateManagedGoal(ctx context.Context, owner, cwd, objective string, budget *int64, coordination *ManagedCoordination, assert func() error) (Thread, TaskSnapshot, error) {
	var empty TaskSnapshot
	if c.client.managedCheck == nil || strings.TrimSpace(objective) == "" || len(objective) > 4000 || budget != nil && *budget <= 0 {
		return Thread{}, empty, ErrNotDispatched
	}
	thread, err := c.createIndependent(ctx, owner, cwd, coordination, assert)
	if err != nil {
		return thread, empty, err
	}
	guard := func() error {
		if assert == nil || assert() != nil || c.client.managedCheck() != nil {
			return ErrNotAuthorized
		}
		_, e := c.Check(owner, assert)
		return e
	}
	if err = c.soleManagedThread(ctx, thread.ID, guard); err != nil {
		return thread, empty, err
	}
	goal, err := c.client.taskGoal(ctx, thread.ID, guard)
	if err != nil || goal != nil {
		return thread, empty, ErrTaskUnavailable
	}
	var reply struct {
		Goal *TaskGoal `json:"goal"`
	}
	if err = c.client.call(ctx, 32, "thread/goal/set", managedSourceGoal{Thread: thread.ID, Objective: objective, Budget: budget}, &reply, guard); err != nil {
		return thread, empty, err
	}
	// The producer's pre-persistence empty-thread timestamp is provisional. The
	// authorized goal creation materializes it; bind final metadata now, before
	// publishing any claim. Subsequent readers retain the normal exact identity.
	stable, _, err := c.ReadThread(ctx, owner, thread.ID, guard)
	if err != nil || stable.ID != thread.ID || stable.Cwd != cwd || stable.Ephemeral {
		return thread, empty, ErrNotAuthorized
	}
	snapshot, err := c.Task(ctx, owner, stable, guard)
	if err != nil || snapshot.Goal == nil || snapshot.Goal.Status != "paused" || snapshot.Goal.Objective != objective || snapshot.Goal.TokensUsed != 0 || snapshot.Goal.TimeUsedSeconds != 0 || !sameGoalBudget(snapshot.Goal.TokenBudget, budget) {
		return stable, empty, ErrTaskUnavailable
	}
	return stable, snapshot, nil
}
func sameGoalBudget(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
