//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

var ErrNotDispatched = errors.New("codex_message_not_dispatched")

// QueuedEvidence is admission/correlation evidence, never completion or delivery.
// Input text is reduced to a digest before returning from the native adapter.
type QueuedEvidence struct {
	ID                   string
	ClientMessageID      string
	TextSHA256           string
	AttachmentOutcome    string `json:"attachmentOutcome,omitempty"`
	AttachmentNativeCode *int   `json:"attachmentNativeCode,omitempty"`
	StartOutcome         string `json:"startOutcome,omitempty"`
	StartNativeCode      *int   `json:"startNativeCode,omitempty"`
	StartedTurnID        string `json:"startedTurnId,omitempty"`
}
type QueueEvidencePage struct {
	Data       []QueuedEvidence
	NextCursor *string
}
type nativeQueuedSubmission struct {
	ID              string `json:"id"`
	ClientMessageID string `json:"clientUserMessageId"`
	Input           []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"input"`
}

func evidence(q nativeQueuedSubmission) (QueuedEvidence, error) {
	if !safeText(q.ID, 192) || !safeText(q.ClientMessageID, 192) {
		return QueuedEvidence{}, ErrProtocol
	}
	value := QueuedEvidence{ID: q.ID, ClientMessageID: q.ClientMessageID}
	if len(q.Input) == 1 && q.Input[0].Type == "text" && utf8.ValidString(q.Input[0].Text) {
		digest := sha256.Sum256([]byte(q.Input[0].Text))
		value.TextSHA256 = hex.EncodeToString(digest[:])
	}
	return value, nil
}

// QueueMessage sends exactly one native submission after the last fresh grant
// assertion inside the transport serialization gate. It never resumes a thread,
// starts a turn, changes its model/permissions or retries a possible write.
func (c *Client) QueueMessage(ctx context.Context, id, clientID, text string, assertCurrent func() error) (QueuedEvidence, error) {
	if !safeText(id, 192) || !safeText(clientID, 192) || !utf8.ValidString(text) || len(text) > 16000 || strings.TrimSpace(text) == "" || assertCurrent == nil {
		return QueuedEvidence{}, ErrNotDispatched
	}
	mayHaveDispatched := false
	assert := func() error {
		if err := assertCurrent(); err != nil {
			return err
		}
		mayHaveDispatched = true
		return nil
	}
	var result struct {
		Submission nativeQueuedSubmission `json:"queuedSubmission"`
	}
	err := c.call(ctx, 4, "thread/queue/add", map[string]any{
		"threadId": id, "clientUserMessageId": clientID,
		"input": []any{map[string]any{"type": "text", "text": text, "text_elements": []any{}}},
	}, &result, assert)
	if err != nil {
		if !mayHaveDispatched {
			return QueuedEvidence{}, ErrNotDispatched
		}
		return QueuedEvidence{}, ErrUnavailable
	}
	value, err := evidence(result.Submission)
	expected := sha256.Sum256([]byte(text))
	if err != nil || value.ClientMessageID != clientID || value.TextSHA256 != hex.EncodeToString(expected[:]) || assertCurrent() != nil {
		return QueuedEvidence{}, ErrUnavailable
	}
	return value, nil
}

// QueueEvidence reads only bounded pending-admission evidence. A missing item
// never proves that a submission was not admitted or that it is safe to replay.
func (c *Client) QueueEvidence(ctx context.Context, id, cursor string, assertCurrent func() error) (QueueEvidencePage, error) {
	if !safeText(id, 192) || (cursor != "" && !safeText(cursor, 512)) || assertCurrent == nil {
		return QueueEvidencePage{}, ErrNotDispatched
	}
	params := map[string]any{"threadId": id, "limit": 100}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var result struct {
		Data       []nativeQueuedSubmission `json:"data"`
		NextCursor *string                  `json:"nextCursor"`
	}
	if err := c.call(ctx, 5, "thread/queue/list", params, &result, assertCurrent); err != nil {
		return QueueEvidencePage{}, err
	}
	if result.Data == nil || len(result.Data) > 100 || result.NextCursor != nil && !safeText(*result.NextCursor, 512) {
		return QueueEvidencePage{}, ErrProtocol
	}
	page := QueueEvidencePage{Data: []QueuedEvidence{}, NextCursor: result.NextCursor}
	for _, row := range result.Data {
		value, err := evidence(row)
		if err != nil {
			return QueueEvidencePage{}, err
		}
		page.Data = append(page.Data, value)
	}
	if assertCurrent() != nil {
		return QueueEvidencePage{}, ErrUnavailable
	}
	return page, nil
}

// QueueMessage applies native owner/private exclusions and exact creation/cwd
// pins again. An unloaded target's queue is submitted to natively whenever it
// is already materialized, even when a different native writer owns execution.
// Only a specific native queue-target lookup failure requires import/resume
// before the first submission. A successful admission is never erased by a
// later wake-up failure, and no input is retransmitted.
// Native queue authorization is authoritative; the direct-input
// flag is not queue permission (a foreign writer can forbid direct input while
// accepting queued input). The caller must durably reserve its original before calling this
// method; a client message ID is correlation, not native idempotency.
func (c *AuthorizedCatalog) QueueMessage(ctx context.Context, owner string, expected Thread, clientID, text string, assertCurrent func() error) (QueuedEvidence, error) {
	current, revision, err := c.ReadThread(ctx, owner, expected.ID, assertCurrent)
	if err != nil || !sameMessageTarget(current, expected) {
		return QueuedEvidence{}, ErrNotDispatched
	}
	guard := func() error {
		fresh, err := c.Check(owner, assertCurrent)
		if err != nil || fresh != revision {
			return ErrNotDispatched
		}
		return nil
	}
	if !c.client.ownerTransport {
		return c.client.QueueMessage(ctx, current.ID, clientID, text, guard)
	}
	// Register before resume: the daemon can ask for a real decision while
	// preparing that exact thread, before the resume acknowledgment arrives.
	if err := c.client.reviews.track(current); err != nil {
		// Retire rather than permanently refusing new targets on a cached client,
		// or evicting registrations which could still receive a late native reply.
		c.client.Close()
		return QueuedEvidence{}, ErrNotDispatched
	}
	unloaded := current.ObservedStatus() == "notLoaded"
	importRequired := false
	if unloaded {
		var err error
		importRequired, err = c.client.messageQueueNeedsImport(ctx, current.ID, guard)
		if err != nil {
			return QueuedEvidence{}, ErrNotDispatched
		}
	}
	if importRequired {
		if _, err := c.client.resumeMessageTarget(ctx, current, guard); err != nil {
			// This is a statement about the new message only. A lost resume
			// acknowledgment leaves the attachment outcome unknown, but no
			// queue/add has been sent for this original.
			return QueuedEvidence{}, err
		}
		fresh, afterRevision, err := c.ReadThread(ctx, owner, expected.ID, assertCurrent)
		if err != nil || afterRevision != revision || !sameMessageTarget(fresh, expected) || fresh.ObservedStatus() == "notLoaded" {
			return QueuedEvidence{}, &MessagePreparationError{AttachmentOutcome: "acknowledged"}
		}
		current = fresh
	}
	value, err := c.client.QueueMessage(ctx, current.ID, clientID, text, guard)
	if err != nil {
		return QueuedEvidence{}, err
	}
	if importRequired {
		value.AttachmentOutcome = "acknowledged"
	} else if unloaded || c.client.ownerReviews && !c.client.reviews.attachedTo(current.ID) {
		value.AttachmentOutcome = "acknowledged"
		if _, err := c.client.resumeMessageTarget(ctx, current, guard); err != nil {
			var preparation *MessagePreparationError
			if errors.As(err, &preparation) {
				value.AttachmentOutcome = preparation.AttachmentOutcome
				value.AttachmentNativeCode = preparation.NativeCode
			} else {
				value.AttachmentOutcome = "unknown"
			}
		}
	}
	// Only the enabled owner execution/review connection starts its own new
	// admission. Metadata-only clients retain their existing queue-only contract.
	if c.client.ownerReviews {
		c.startOwnQueuedMessage(ctx, owner, current, &value, assertCurrent)
	}

	return value, nil
}

// messageQueueNeedsImport is a bounded read, not an input permission test.
// Unsupported inspection does not require writer acquisition or veto a native
// queue submission. Only a target-specific installed-native lookup failure
// justifies preparing the exact saved thread before its first input.
func (c *Client) messageQueueNeedsImport(ctx context.Context, id string, assertCurrent func() error) (bool, error) {
	var page struct {
		Data []json.RawMessage `json:"data"`
	}
	err := c.call(ctx, 5, "thread/queue/list", map[string]any{"threadId": id, "limit": 1}, &page, assertCurrent)
	if err != nil {
		var native *NativeRPCError
		if errors.As(err, &native) {
			return native.Reason == "queue_target_not_found", nil
		}
		return false, err
	}
	if page.Data == nil || len(page.Data) > 1 {
		c.Close()
		return false, ErrProtocol
	}
	return false, nil
}
