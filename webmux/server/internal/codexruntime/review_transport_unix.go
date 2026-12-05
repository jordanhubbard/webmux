//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"time"
)

// reviewCurrent validates the enrolled native identity and current private
// exclusions without another native RPC. A native request can be awaiting its
// response inside an outstanding resume RPC; asking that same serialized RPC
// channel for metadata here would deadlock the owner decision path. The
// registration already pins the thread's exact creation/cwd on this connection.
func (c *AuthorizedCatalog) reviewCurrent(owner string, q NativeReview, assertCurrent func() error) error {
	if err := c.authorize(owner, assertCurrent); err != nil {
		return err
	}
	if err := c.client.current(); err != nil {
		return err
	}
	before, err := c.snapshot()
	if err != nil {
		return err
	}
	hidden, err := c.excluded(q.target, before)
	if err != nil {
		return err
	}
	if hidden {
		return ErrNotAuthorized
	}
	return c.finish(owner, assertCurrent, before)
}

// PendingReviews returns requests captured by this exact native connection,
// not a global inventory of another native client's pending decisions.
func (c *AuthorizedCatalog) PendingReviews(ctx context.Context, owner, thread string, assertCurrent func() error) ([]NativeReview, error) {
	if ctx == nil || ctx.Err() != nil || !safeText(thread, 200) || c.client.current() != nil {
		return nil, ErrReviewUnavailable
	}
	if _, err := c.Check(owner, assertCurrent); err != nil {
		return nil, err
	}
	rows := c.client.reviews.snapshot(thread)
	for _, q := range rows {
		if err := c.reviewCurrent(owner, q, assertCurrent); err != nil {
			return nil, err
		}
	}
	if ctx.Err() != nil {
		return nil, ErrReviewUnavailable
	}
	return rows, nil
}

// RespondReview requires the caller's separate foreground owner reply
// authority. The HTTP boundary must not substitute session.message authority.
// A successful return confirms submission to this native socket only, never
// native acceptance, approval or execution of the requested effects.
func (c *AuthorizedCatalog) RespondReview(ctx context.Context, owner, thread, id string, result json.RawMessage, assertCurrent func() error) (NativeReview, error) {
	q, err := c.client.reviews.get(id)
	if err != nil || q.ThreadID != thread {
		return NativeReview{}, ErrReviewUnavailable
	}
	if err := c.reviewCurrent(owner, q, assertCurrent); err != nil {
		return NativeReview{}, err
	}
	return c.client.respondReview(ctx, id, result, func() error {
		return c.reviewCurrent(owner, q, assertCurrent)
	})
}

func (c *Client) respondReview(ctx context.Context, id string, result json.RawMessage, assertCurrent func() error) (NativeReview, error) {
	if ctx == nil || assertCurrent == nil || !c.ownerTransport {
		return NativeReview{}, ErrNotDispatched
	}
	q, err := c.reviews.get(id)
	if err != nil {
		return NativeReview{}, err
	}
	// Own immutable bytes before validation/locking. An HTTP caller or another
	// goroutine cannot change the frame after its response digest is reserved.
	canonical, err := validateReviewResult(q, append(json.RawMessage{}, result...))
	if err != nil {
		return q, err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if ctx.Err() != nil || c.current() != nil || assertCurrent() != nil || ctx.Err() != nil {
		return NativeReview{}, ErrNotDispatched
	}
	q, send, err := c.reviews.consume(id, canonical)
	if err != nil || !send {
		return q, err
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.conn.SetWriteDeadline(deadline)
	if c.conn.WriteJSON(map[string]any{"id": q.nativeID, "result": canonical}) != nil {
		c.Close()
		return q, ErrUnavailable
	}
	return c.reviews.submitted(q), nil
}
