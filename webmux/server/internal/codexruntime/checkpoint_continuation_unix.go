//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"unicode/utf8"

	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

var ErrContinuationBudget = errors.New("original task budget is exhausted; destination inference is not admitted")

type managedCheckpointResume struct{ Thread, Path, Cwd string }
type managedCheckpointGoal struct {
	Thread, Objective string
	Budget            *int64
}

type CheckpointContinuationReceipt struct {
	Outcome    string                `json:"outcome"`
	Attachment string                `json:"attachment_outcome"`
	Snapshot   TaskSnapshot          `json:"task"`
	Accounting checkpoint.Accounting `json:"-"`
}

func validCheckpointGoal(p managedCheckpointGoal) bool {
	return safeText(p.Thread, 192) && strings.TrimSpace(p.Objective) != "" && utf8.ValidString(p.Objective) && len(p.Objective) <= 256<<10 && (p.Budget == nil || *p.Budget >= 0)
}

func (c *AuthorizedCatalog) continuationGuard(owner string, assert func() error) (func() error, error) {
	if !c.client.ownerTransport || c.client.managedCheck == nil || assert == nil || c.client.managedCheck() != nil {
		return nil, ErrNotDispatched
	}
	revision, err := c.Check(owner, assert)
	if err != nil {
		return nil, err
	}
	return func() error {
		if c.client.managedCheck() == nil {
			current, e := c.Check(owner, assert)
			if e == nil && current == revision {
				return nil
			}
		}
		return ErrNotAuthorized
	}, nil
}

func (c *AuthorizedCatalog) emptyManagedThread(ctx context.Context, assert func() error) error {
	var raw json.RawMessage
	if err := c.client.call(ctx, 26, "thread/loaded/list", map[string]any{"limit": 2}, &raw, assert); err != nil {
		return err
	}
	var page struct {
		Data []string `json:"data"`
		Next *string  `json:"nextCursor"`
	}
	if !uniqueJSON(raw) || !canonicalTranscriptFields(raw, "data", "nextCursor") || json.Unmarshal(raw, &page) != nil || page.Data == nil || len(page.Data) != 0 || page.Next != nil {
		return ErrNotAuthorized
	}
	return nil
}

// PrepareCheckpointContinuation is a one-attempt, managed-destination operation.
// Its caller first persists admission and reserves this conversation against all
// other inputs. assert must check that retained permit and independently verified
// source stop on every dispatch. This function cannot supply either authority.
//
// Only a fully verified local capsule supplies history/objective/budget. No CLI
// auth home is copied and no provider/approval/model override is sent. Native
// goal creation is paused; ordinary ResumeGoal requires a separate custody/start
// permit. Unknown effects require read-only CheckpointContinuationReadback, never
// replay of this method or installation over existing native history.
func (c *AuthorizedCatalog) PrepareCheckpointContinuation(ctx context.Context, owner, store string, receipt checkpoint.Receipt, assert func() error) (CheckpointContinuationReceipt, error) {
	out := CheckpointContinuationReceipt{Outcome: "not_attempted", Attachment: "not_attempted"}
	guard, err := c.continuationGuard(owner, assert)
	if err != nil {
		return out, err
	}
	if receipt.Binding.Owner != owner {
		return out, ErrNotAuthorized
	}
	continuation, err := checkpoint.ReadContinuation(ctx, store, receipt, checkpoint.Limits{}, guard)
	if err != nil {
		return out, err
	}
	if remaining := continuation.Accounting.RemainingBudget(); remaining != nil && *remaining == 0 {
		return out, ErrContinuationBudget
	}
	candidate := Thread{ID: receipt.Binding.Thread, Cwd: continuation.Imported.Workspace, CreatedAt: continuation.ThreadCreated}
	reservations, err := c.snapshot()
	if err != nil {
		return out, err
	}
	if hidden, e := c.excluded(candidate, reservations); e != nil || hidden {
		return out, ErrNotAuthorized
	}
	if c.emptyManagedThread(ctx, guard) != nil {
		return out, ErrNotAuthorized
	}
	// Materialize only the checked rollout before asking the native goal store.
	// The official API requires a canonical history path even for an absent goal;
	// querying before installation returns "thread not found", not goal absence.
	installed, err := installCheckpointRollout(ctx, c.client.nativeHome, continuation, guard)
	if err != nil {
		return out, err
	}
	// No thread is resumed until an explicit successful absence read confirms
	// there is no old local goal that could become autonomous during resume.
	old, err := c.client.taskGoal(ctx, candidate.ID, guard)
	if err != nil || old != nil {
		return out, ErrNotDispatched
	}
	if err = c.client.reviews.track(candidate); err != nil {
		return out, err
	}
	var reply struct {
		Thread Thread `json:"thread"`
	}
	out.Outcome, out.Attachment = "unknown", "unknown"
	if err = c.client.call(ctx, 27, "thread/resume", managedCheckpointResume{Thread: candidate.ID, Path: installed, Cwd: candidate.Cwd}, &reply, guard); err != nil {
		return out, err
	}
	if !validThread(reply.Thread) || !sameMessageTarget(candidate, reply.Thread) || reply.Thread.Ephemeral || reply.Thread.ObservedStatus() != "idle" {
		return out, ErrTaskUnavailable
	}
	c.client.reviews.markAttached(candidate.ID)
	out.Attachment = "acknowledged"
	if c.soleManagedThread(ctx, candidate.ID, guard) != nil {
		return out, ErrNotAuthorized
	}
	old, err = c.client.taskGoal(ctx, candidate.ID, guard)
	if err != nil || old != nil {
		return out, ErrTaskUnavailable
	}
	// A history load is not permission to change an existing goal. This private
	// typed operation may create only the absent goal with exact checkpoint scope
	// and the remaining ORIGINAL budget, without activating it.
	var goalReply any
	if err = c.client.call(ctx, 28, "thread/goal/set", managedCheckpointGoal{Thread: candidate.ID, Objective: continuation.Accounting.Original.Objective, Budget: continuation.Accounting.RemainingBudget()}, &goalReply, guard); err != nil {
		return out, err
	}
	out, err = c.continuationReadback(ctx, owner, continuation, guard)
	if err == nil {
		out.Outcome = "prepared"
		out.Attachment = "acknowledged"
	}
	return out, err
}

// CheckpointContinuationReadback observes a possibly prepared continuation. It
// does not install/copy history, resume a thread, set a goal or activate inference.
func (c *AuthorizedCatalog) CheckpointContinuationReadback(ctx context.Context, owner, store string, receipt checkpoint.Receipt, assert func() error) (CheckpointContinuationReceipt, error) {
	out := CheckpointContinuationReceipt{Outcome: "unknown", Attachment: "unknown"}
	guard, err := c.continuationGuard(owner, assert)
	if err != nil {
		return out, err
	}
	if receipt.Binding.Owner != owner {
		return out, ErrNotAuthorized
	}
	continuation, err := checkpoint.ReadContinuation(ctx, store, receipt, checkpoint.Limits{}, guard)
	if err != nil {
		return out, err
	}
	return c.continuationReadback(ctx, owner, continuation, guard)
}
func (c *AuthorizedCatalog) continuationReadback(ctx context.Context, owner string, continuation checkpoint.Continuation, guard func() error) (CheckpointContinuationReceipt, error) {
	out := CheckpointContinuationReceipt{Outcome: "unknown", Attachment: "unknown"}
	expected := Thread{ID: continuation.Imported.Receipt.Binding.Thread, Cwd: continuation.Imported.Workspace, CreatedAt: continuation.ThreadCreated}
	if c.soleManagedThread(ctx, expected.ID, guard) != nil {
		return out, ErrTaskUnavailable
	}
	task, err := c.Task(ctx, owner, expected, guard)
	if err != nil || task.Goal == nil || !task.CanResumeGoal() || task.Goal.TokensUsed != 0 || task.Goal.TimeUsedSeconds != 0 || task.Goal.Objective != continuation.Accounting.Original.Objective || !reflect.DeepEqual(task.Goal.TokenBudget, continuation.Accounting.RemainingBudget()) {
		return out, ErrTaskUnavailable
	}
	accounting, err := continuation.Next(checkpoint.Goal{Thread: task.ThreadID, Created: task.Goal.CreatedAt, Objective: task.Goal.Objective, Status: task.Goal.Status, Tokens: task.Goal.TokensUsed, Seconds: task.Goal.TimeUsedSeconds, Budget: task.Goal.TokenBudget})
	if err != nil {
		return out, err
	}
	out.Outcome, out.Attachment, out.Snapshot, out.Accounting = "postcondition_observed", "postcondition_observed", task, accounting
	return out, nil
}

func validCheckpointResume(p managedCheckpointResume) bool {
	return safeText(p.Thread, 192) && filepath.IsAbs(p.Path) && filepath.Clean(p.Path) == p.Path && filepath.IsAbs(p.Cwd) && filepath.Clean(p.Cwd) == p.Cwd && !strings.ContainsRune(p.Path, '\x00') && !strings.ContainsRune(p.Cwd, '\x00')
}
