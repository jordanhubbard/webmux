//go:build unix

package codexruntime

import (
	"context"
	"errors"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// MessagePreparationError describes attachment separately from the new input.
// QueueMessage returns this error only when its new input was not submitted.
// Internally, a later wake-up failure is instead attached to an already-admitted
// queue receipt and never erases it. "unknown" does not mean the resume had no
// effects; "acknowledged" is not input admission/execution.
type MessagePreparationError struct {
	AttachmentOutcome string
	NativeCode        *int
}

func (e *MessagePreparationError) Error() string { return "codex_message_preparation_incomplete" }
func (e *MessagePreparationError) Unwrap() error { return ErrNotDispatched }

// resumeMessageTarget attaches only the native ID already selected by an
// authorized new message. It never supplies history, a path or permission/model
// overrides. A resume can let native processing continue already-admitted work;
// it does not reconstruct or resubmit any earlier message.
func (c *Client) resumeMessageTarget(ctx context.Context, expected Thread, assertCurrent func() error) (Thread, error) {
	if !validThread(expected) || expected.Ephemeral || protocol.IsPrivateThreadSource(expected.ThreadSource) || assertCurrent == nil {
		return Thread{}, &MessagePreparationError{AttachmentOutcome: "not_attempted"}
	}
	var result struct {
		Thread Thread `json:"thread"`
	}
	dispatched := false
	guard := func() error {
		if err := assertCurrent(); err != nil {
			return err
		}
		dispatched = true
		return nil
	}
	if err := c.call(ctx, 6, "thread/resume", map[string]any{
		"threadId": expected.ID, "excludeTurns": true,
	}, &result, guard); err != nil {
		outcome := "not_attempted"
		if dispatched {
			outcome = "unknown"
		}
		var native *NativeRPCError
		var code *int
		if errors.As(err, &native) {
			outcome = "native_rejected"
			n := native.Code
			code = &n
		}
		return Thread{}, &MessagePreparationError{AttachmentOutcome: outcome, NativeCode: code}
	}
	if !validThread(result.Thread) || !sameMessageTarget(result.Thread, expected) || result.Thread.Ephemeral || protocol.IsPrivateThreadSource(result.Thread.ThreadSource) {
		c.Close()
		return Thread{}, &MessagePreparationError{AttachmentOutcome: "unknown"}
	}
	c.reviews.markAttached(expected.ID)
	return result.Thread, nil
}

func sameMessageTarget(a, b Thread) bool {
	return a.ID == b.ID && a.Cwd == b.Cwd && a.CreatedAt == b.CreatedAt
}

// Only this shape is used by ordinary message attachment. Checkpoint path/CWD
// imports require a private typed request on a qualified managed worker.
func validMessageResumeParams(params any) bool {
	p, ok := params.(map[string]any)
	if !ok || len(p) != 2 || p["excludeTurns"] != true {
		return false
	}
	id, ok := p["threadId"].(string)
	return ok && safeText(id, 200)
}
