//go:build unix

package codexruntime

import (
	"context"
	"errors"
)

// startOwnQueuedMessage is used only in the fresh QueueMessage invocation,
// after its positive correlated queue/add ACK. It never enumerates, replaces
// or resubmits queued inputs. Native start-if-idle remains authoritative.
func (c *AuthorizedCatalog) startOwnQueuedMessage(ctx context.Context, owner string, target Thread, value *QueuedEvidence, assertCurrent func() error) {
	value.StartOutcome = "not_attempted"
	if ctx == nil || ctx.Err() != nil || c.client.current() != nil {
		return
	}
	fresh, revision, err := c.ReadThread(ctx, owner, target.ID, assertCurrent)
	if err != nil || !sameMessageTarget(fresh, target) {
		return
	}
	guard := func() error {
		current, err := c.Check(owner, assertCurrent)
		if err != nil || current != revision {
			return ErrNotDispatched
		}
		return nil
	}
	dispatched := false
	before := func() error {
		if err := guard(); err != nil {
			return err
		}
		dispatched = true
		return nil
	}
	var result struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	err = c.client.call(ctx, 7, "thread/queue/start", map[string]any{"threadId": target.ID, "queuedSubmissionId": value.ID}, &result, before)
	if err != nil {
		if dispatched {
			value.StartOutcome = "unknown"
		}
		var rejected *NativeRPCError
		if errors.As(err, &rejected) {
			value.StartOutcome = "native_rejected"
			n := rejected.Code
			value.StartNativeCode = &n
		}
		return
	}
	if !safeText(result.Turn.ID, 192) {
		value.StartOutcome = "unknown"
		c.client.Close()
		return
	}
	value.StartOutcome = "acknowledged"
	value.StartedTurnID = result.Turn.ID
}
