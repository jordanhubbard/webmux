//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"time"
)

// These private request types cannot be supplied through an HTTP/model map.
// Ordinary owner sockets cannot send either operation, even with these types.
type managedPauseParams struct{ Thread string }
type managedInterruptParams struct{ Thread, Turn string }

type CheckpointPauseReceipt struct {
	Outcome string           `json:"outcome"`
	Intent  GoalResumeIntent `json:"intent"`
	// Contains the final accounting and private original objective for capture.
	Snapshot TaskSnapshot `json:"-"`
}

func sameCheckpointGoal(expected, current TaskSnapshot) bool {
	return expected.Goal != nil && current.Goal != nil &&
		expected.GoalResumeIntent().matches(current) &&
		current.Goal.TokensUsed >= expected.Goal.TokensUsed &&
		current.Goal.TimeUsedSeconds >= expected.Goal.TimeUsedSeconds
}

func sameCheckpointTurn(expected, current TaskSnapshot) bool {
	if expected.Turn == nil || current.Turn == nil {
		return expected.Turn == nil && current.Turn == nil
	}
	return expected.Turn.ID == current.Turn.ID
}

// soleManagedThread checks raw loaded IDs, before catalog privacy filtering: a
// hidden second conversation still disqualifies this per-task execution domain.
func (c *AuthorizedCatalog) soleManagedThread(ctx context.Context, thread string, assert func() error) error {
	var raw json.RawMessage
	if err := c.client.call(ctx, 23, "thread/loaded/list", map[string]any{"limit": 2}, &raw, assert); err != nil {
		return err
	}
	var page struct {
		Data       []string `json:"data"`
		NextCursor *string  `json:"nextCursor"`
	}
	if !uniqueJSON(raw) || !canonicalTranscriptFields(raw, "data", "nextCursor") || json.Unmarshal(raw, &page) != nil || len(page.Data) != 1 || page.Data[0] != thread || page.NextCursor != nil {
		return ErrNotAuthorized
	}
	return nil
}

// PauseForCheckpoint is a one-attempt source operation on a kernel-bound,
// dedicated managed worker. The controller must persist its handoff intent and
// fence interactive/automatic writes before calling it. assert checks that
// durable permission; it must not issue native RPCs. An unknown result requires
// read-only reconciliation, never replay of this method.
//
// Native pause/interrupt is not a filesystem boundary or proof that children
// stopped. The caller must subsequently freeze the owned execution domain and
// retain it through checkpoint sealing. No objective/budget/completion is sent.
func (c *AuthorizedCatalog) PauseForCheckpoint(ctx context.Context, owner string, expected TaskSnapshot, assert func() error) (CheckpointPauseReceipt, error) {
	out := CheckpointPauseReceipt{Outcome: "not_attempted", Intent: expected.GoalResumeIntent()}
	if c.client.managedCheck == nil || !c.client.ownerTransport || assert == nil || expected.Kind != "goal" || expected.Goal == nil || expected.Thread.ID != expected.ThreadID || expected.Goal.Status != "active" && expected.Goal.Status != "paused" {
		return out, ErrNotDispatched
	}
	revision, err := c.Check(owner, assert)
	if err != nil {
		return out, ErrNotDispatched
	}
	guard := func() error {
		if c.client.managedCheck() != nil {
			return ErrNotAuthorized
		}
		current, e := c.Check(owner, assert)
		if e != nil || current != revision {
			return ErrNotAuthorized
		}
		return nil
	}
	if guard() != nil || c.soleManagedThread(ctx, expected.ThreadID, guard) != nil {
		return out, ErrNotDispatched
	}
	current, err := c.Task(ctx, owner, expected.Thread, guard)
	if err != nil || !sameCheckpointGoal(expected, current) || !sameCheckpointTurn(expected, current) || current.Goal.Status != expected.Goal.Status {
		return out, ErrNotDispatched
	}
	// Once a mutation is possibly sent, all subsequent failures remain unknown.
	var reply any
	if current.Goal.Status == "active" {
		out.Outcome = "unknown"
		if err = c.client.call(ctx, 24, "thread/goal/set", managedPauseParams{expected.ThreadID}, &reply, guard); err != nil {
			return out, err
		}
		current, err = c.Task(ctx, owner, expected.Thread, guard)
		if err != nil || !sameCheckpointGoal(expected, current) || !sameCheckpointTurn(expected, current) || current.Goal.Status != "paused" {
			return out, ErrTaskUnavailable
		}
	}
	if current.Turn != nil && current.Turn.Status == "inProgress" {
		out.Outcome = "unknown"
		if err = c.client.call(ctx, 25, "turn/interrupt", managedInterruptParams{expected.ThreadID, current.Turn.ID}, &reply, guard); err != nil {
			return out, err
		}
	}
	// Interruption is asynchronous. Poll only observations for a bounded period;
	// never send another pause or interrupt when the postcondition is delayed.
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		latest, e := c.Task(ctx, owner, expected.Thread, guard)
		if e != nil || !sameCheckpointGoal(current, latest) || !sameCheckpointTurn(expected, latest) || latest.Goal.Status != "paused" {
			return out, ErrTaskUnavailable
		}
		current = latest
		if current.NativeStatus == "idle" && (current.Turn == nil || current.Turn.Status != "inProgress") {
			if c.soleManagedThread(ctx, expected.ThreadID, guard) != nil || guard() != nil {
				return out, ErrTaskUnavailable
			}
			out.Outcome, out.Snapshot = "native_boundary_observed", current
			return out, nil
		}
		select {
		case <-ctx.Done():
			return out, ErrTaskUnavailable
		case <-deadline.C:
			return out, ErrTaskUnavailable
		case <-tick.C:
		}
	}
}
