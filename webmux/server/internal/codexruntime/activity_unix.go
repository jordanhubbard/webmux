//go:build unix

package codexruntime

import (
	"context"
	"time"
)

// Activity is observation only: the existing loaded sampler and goal reader
// never resume, steer, answer, or start native work. Hints carry no native text.
type ActivityThread struct {
	Thread    Thread
	Flags     []string
	Goal      *TaskGoal
	GoalKnown bool
}
type ActivitySnapshot struct {
	ReservationRevision string
	Data                []ActivityThread
	Partial             bool
	ObservedAtMS        int64
}

func (c *AuthorizedCatalog) ActivityHints() <-chan struct{} { return c.client.activityHints }
func (c *AuthorizedCatalog) Activity(ctx context.Context, owner string, assert func() error) (ActivitySnapshot, error) {
	loaded, err := c.Loaded(ctx, owner, assert)
	if err != nil {
		return ActivitySnapshot{}, err
	}
	out := ActivitySnapshot{ReservationRevision: loaded.ReservationRevision, Data: []ActivityThread{}, Partial: loaded.Partial, ObservedAtMS: loaded.ObservedAtMS}
	guard := func() error {
		revision, e := c.Check(owner, assert)
		if e != nil {
			return e
		}
		if revision != loaded.ReservationRevision {
			return ErrUnavailable
		}
		return nil
	}
	for _, thread := range loaded.Data {
		if err := guard(); err != nil {
			return ActivitySnapshot{}, err
		}
		var goal *TaskGoal
		var e error
		if thread.ObservedStatus() == "active" || thread.ObservedStatus() == "idle" {
			goal, e = c.client.taskGoal(ctx, thread.ID, guard)
		} else {
			e = ErrUnavailable
		}
		if e != nil {
			out.Partial = true
		}
		out.Data = append(out.Data, ActivityThread{Thread: thread, Flags: thread.ObservedFlags(), Goal: goal, GoalKnown: e == nil})
	}
	if err := guard(); err != nil {
		return ActivitySnapshot{}, err
	}
	out.ObservedAtMS = time.Now().UnixMilli()
	return out, nil
}
