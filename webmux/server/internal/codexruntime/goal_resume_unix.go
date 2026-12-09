//go:build unix

package codexruntime

import (
	"context"
	"errors"
)

// The private owner transport supports only the typed resumption operation.
// It must not become a general goal editor or a way to assert completion.
func validGoalResumeParams(params any) bool {
	p, ok := params.(map[string]any)
	if !ok || len(p) != 3 || p["status"] != "active" || p["origin"] != "automatic" {
		return false
	}
	thread, ok := p["threadId"].(string)
	return ok && safeText(thread, 256)
}

// GoalResumeIntent binds a status-only operation to an observed existing goal.
// The coordinator must persist it and claim dispatch once before ResumeGoal.
// It contains no objective text, provider credentials or replacement budget.
type GoalResumeIntent struct {
	PausedTurnID    string `json:"paused_turn_id,omitempty"`
	ThreadID        string `json:"thread_id"`
	GoalID          string `json:"goal_id"`
	Revision        string `json:"revision"`
	NativeInstance  string `json:"native_instance"`
	ObjectiveSHA256 string `json:"objective_sha256"`
	TokenBudget     *int64 `json:"token_budget"`
}

type GoalResumeReceipt struct {
	Outcome     string           `json:"outcome"`
	Intent      GoalResumeIntent `json:"intent"`
	InputSHA256 string           `json:"input_sha256"`
	NativeCode  *int             `json:"native_code,omitempty"`
}

// CanResumeGoal deliberately excludes blocked, limited and completed goals,
// unloaded threads, and a paused goal whose original turn is still running.
func (t TaskSnapshot) CanResumeGoal() bool {
	return t.Kind == "goal" && t.Goal != nil && t.Goal.Status == "paused" && t.Status == "paused" && t.NativeStatus == "idle" && (t.Turn == nil || t.Turn.Status != "inProgress")
}

func (t TaskSnapshot) GoalResumeIntent() GoalResumeIntent {
	out := GoalResumeIntent{ThreadID: t.ThreadID, GoalID: t.TaskID, Revision: t.Revision, NativeInstance: t.NativeInstance}
	if t.Turn != nil {
		out.PausedTurnID = t.Turn.ID
	}
	if t.Goal != nil {
		out.ObjectiveSHA256 = t.Goal.ObjectiveSHA256
		if t.Goal.TokenBudget != nil {
			n := *t.Goal.TokenBudget
			out.TokenBudget = &n
		}
	}
	return out
}

func (i GoalResumeIntent) Digest() string { return taskDigest(i) }

func (i GoalResumeIntent) matches(t TaskSnapshot) bool {
	current := t.GoalResumeIntent()
	current.PausedTurnID = i.PausedTurnID
	return t.Goal != nil && i.Digest() == current.Digest()
}

// ResumeGoal makes one native status-only mutation after fresh owner, goal and
// dispatch checks. The caller must have explicit administrator policy, hold the
// coordinator effects gate and supply its durable one-attempt permit in assert.
// No objective or tokenBudget is sent; this cannot create a replacement goal.
// Native goal/set has no compare-and-set field. Fresh observation rejects known
// changes; a concurrent native change can make the outcome uncertain. Never
// replay an uncertain result. A subsequent status read proves a postcondition,
// not that this operation caused another actor's concurrent resume.
func (c *AuthorizedCatalog) ResumeGoal(ctx context.Context, owner string, expected TaskSnapshot, assert func() error) (GoalResumeReceipt, error) {
	intent := expected.GoalResumeIntent()
	out := GoalResumeReceipt{Outcome: "not_attempted", Intent: intent, InputSHA256: intent.Digest()}
	if !c.client.ownerTransport || assert == nil || expected.ThreadID != expected.Thread.ID || !expected.CanResumeGoal() {
		return out, ErrNotDispatched
	}
	fresh, err := c.Task(ctx, owner, expected.Thread, assert)
	if err != nil || !fresh.CanResumeGoal() || intent.Digest() != fresh.GoalResumeIntent().Digest() {
		return out, ErrNotDispatched
	}
	revision, err := c.Check(owner, assert)
	if err != nil {
		return out, ErrNotDispatched
	}
	dispatched := false
	guard := func() error {
		current, e := c.Check(owner, assert)
		if e != nil || current != revision {
			return ErrNotDispatched
		}
		dispatched = true
		return nil
	}
	var reply any
	err = c.client.call(ctx, 18, "thread/goal/set", map[string]any{"threadId": expected.ThreadID, "status": "active", "origin": "automatic"}, &reply, guard)
	if err != nil {
		if !dispatched {
			return out, ErrNotDispatched
		}
		out.Outcome = "unknown"
		var rejected *NativeRPCError
		if errors.As(err, &rejected) {
			out.Outcome = "native_rejected"
			n := rejected.Code
			out.NativeCode = &n
		}
		return out, err
	}
	// An independent read avoids treating an RPC success as proof of unchanged
	// goal scope/budget. The original goal may already have started its next turn.
	out.Outcome = "unknown"
	current, err := c.Task(ctx, owner, expected.Thread, assert)
	if err != nil || !intent.matches(current) || current.Goal.Status != "active" {
		return out, ErrTaskUnavailable
	}
	out.Outcome = "acknowledged"
	return out, nil
}

// GoalResumeReadback is effect-free and usable on a fresh owner connection after
// a controller restart. It never grants permission to send goal/set again.
func (c *AuthorizedCatalog) GoalResumeReadback(ctx context.Context, owner string, thread Thread, intent GoalResumeIntent, assert func() error) (GoalResumeReceipt, error) {
	out := GoalResumeReceipt{Outcome: "unknown", Intent: intent, InputSHA256: intent.Digest()}
	if thread.ID != intent.ThreadID {
		return out, ErrNotAuthorized
	}
	current, err := c.Task(ctx, owner, thread, assert)
	if err != nil {
		return out, err
	}
	if intent.matches(current) && current.Goal.Status == "active" {
		out.Outcome = "postcondition_observed"
	}
	return out, nil
}
