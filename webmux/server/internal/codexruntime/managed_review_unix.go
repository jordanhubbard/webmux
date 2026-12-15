//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
)

var ErrManagedReviewNotIdle = errors.New("managed Codex conversation has ongoing or queued work")

// ReopenIdleManagedThread loads exactly the original conversation without
// dispatching a prompt. The caller owns a new private supervisor and has
// already reserved the replacement. Native resume may wake active work, so
// goal and queue admission precede that RPC.
func (c *AuthorizedCatalog) ReopenIdleManagedThread(ctx context.Context, owner string, expected Thread, assert func() error) (TaskSnapshot, error) {
	if c.client.managedCheck == nil || c.client.managedCheck() != nil || assert == nil {
		return TaskSnapshot{}, ErrNotAuthorized
	}
	before, revision, err := c.ReadThread(ctx, owner, expected.ID, assert)
	if err != nil || !sameMessageTarget(before, expected) || c.emptyManagedThread(ctx, assert) != nil {
		return TaskSnapshot{}, ErrNotAuthorized
	}
	guard := func() error {
		current, err := c.Check(owner, assert)
		if err != nil || current != revision || c.client.managedCheck() != nil {
			return ErrNotAuthorized
		}
		return nil
	}
	goal, err := c.client.taskGoal(ctx, before.ID, guard)
	if err != nil || goal == nil {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	if goal.Status != "complete" && goal.Status != "paused" {
		return TaskSnapshot{}, ErrManagedReviewNotIdle
	}
	turn, err := c.client.taskTurn(ctx, before.ID, guard)
	if err != nil {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	if turn != nil && turn.Status == "inProgress" {
		return TaskSnapshot{}, ErrManagedReviewNotIdle
	}
	var queue struct {
		Data []json.RawMessage `json:"data"`
		Next *string           `json:"nextCursor"`
	}
	var raw json.RawMessage
	if err := c.client.call(ctx, 5, "thread/queue/list", map[string]any{"threadId": before.ID, "limit": 1}, &raw, guard); err != nil ||
		!uniqueJSON(raw) || !canonicalTranscriptFields(raw, "data", "nextCursor") ||
		json.Unmarshal(raw, &queue) != nil || queue.Data == nil {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	if len(queue.Data) != 0 || queue.Next != nil {
		return TaskSnapshot{}, ErrManagedReviewNotIdle
	}
	if _, err := c.client.resumeMessageTarget(ctx, before, guard); err != nil {
		return TaskSnapshot{}, err
	}
	if err := c.soleManagedThread(ctx, before.ID, guard); err != nil {
		return TaskSnapshot{}, err
	}
	result, err := c.Task(ctx, owner, before, guard)
	if err != nil || result.NativeStatus != "idle" || !reflect.DeepEqual(result.Goal, goal) ||
		result.Turn != nil && result.Turn.Status == "inProgress" || turn != nil && !reflect.DeepEqual(result.Turn, turn) {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	return result, nil
}
