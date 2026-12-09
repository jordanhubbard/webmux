//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"strings"
	"unicode/utf8"
)

type TranscriptPage struct {
	Data         []protocol.TranscriptItem
	NextCursor   *string
	ScannedItems int
	OmittedItems int
}

func transcriptText(text string) (string, bool) {
	if len(text) <= 4096 {
		return text, false
	}
	end := 4096
	for !utf8.ValidString(text[:end]) {
		end--
	}
	return text[:end], true
}

// Native objects may grow fields, but case variants of projected keys are not
// aliases: Go's permissive field matching must not overwrite canonical data.
func canonicalTranscriptFields(raw []byte, keys ...string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false
	}
	for key := range fields {
		for _, expected := range keys {
			if key != expected && strings.EqualFold(key, expected) {
				return false
			}
		}
	}
	return true
}
func projectTranscriptItem(raw json.RawMessage) (protocol.TranscriptItem, bool, error) {
	var row struct {
		TurnID string          `json:"turnId"`
		Item   json.RawMessage `json:"item"`
	}
	if !uniqueJSON(raw) || !canonicalTranscriptFields(raw, "turnId", "item") || json.Unmarshal(raw, &row) != nil || row.Item == nil {
		return protocol.TranscriptItem{}, false, ErrProtocol
	}
	var header struct {
		Type string `json:"type"`
	}
	if !canonicalTranscriptFields(row.Item, "id", "type", "text", "clientId", "status", "exitCode", "aggregatedOutput", "content") || json.Unmarshal(row.Item, &header) != nil || !safeText(header.Type, 128) {
		return protocol.TranscriptItem{}, false, ErrProtocol
	}
	if header.Type != "agentMessage" && header.Type != "userMessage" && header.Type != "commandExecution" {
		return protocol.TranscriptItem{}, false, nil
	}
	var item struct {
		ID       string            `json:"id"`
		Type     string            `json:"type"`
		Text     string            `json:"text"`
		ClientID string            `json:"clientId"`
		Status   string            `json:"status"`
		ExitCode *int              `json:"exitCode"`
		Output   string            `json:"aggregatedOutput"`
		Content  []json.RawMessage `json:"content"`
	}
	if !uniqueJSON(row.Item) || !canonicalTranscriptFields(row.Item, "id", "type", "text", "clientId", "status", "exitCode", "aggregatedOutput", "content") || json.Unmarshal(row.Item, &item) != nil {
		return protocol.TranscriptItem{}, false, ErrProtocol
	}
	v := protocol.TranscriptItem{ID: item.ID, TurnID: row.TurnID, Type: item.Type}
	switch item.Type {
	case "agentMessage":
		v.Text = item.Text
	case "userMessage":
		texts := []string{}
		for _, raw := range item.Content {
			var part struct {
				Type string `json:"type"`
			}
			if !canonicalTranscriptFields(raw, "type", "text") || json.Unmarshal(raw, &part) != nil || !safeText(part.Type, 128) {
				return v, false, ErrProtocol
			}
			if part.Type == "text" {
				var c struct {
					Text string `json:"text"`
				}
				if json.Unmarshal(raw, &c) != nil {
					return v, false, ErrProtocol
				}
				texts = append(texts, c.Text)
			}
		}
		v.Text = strings.Join(texts, "\n")
		v.ClientMessageID = item.ClientID
	case "commandExecution":
		v.Text = item.Output
		v.Status = item.Status
		v.ExitCode = item.ExitCode
	default:
		return protocol.TranscriptItem{}, false, nil
	}
	if !utf8.ValidString(v.Text) {
		return v, false, ErrProtocol
	}
	v.Text, v.Truncated = transcriptText(v.Text)
	if !v.Valid() {
		return v, false, ErrProtocol
	}
	return v, true, nil
}

// Items reads one bounded native page. It never resumes, attaches, starts work,
// answers a decision or reconstructs a turn from status changes.
func (c *Client) Items(ctx context.Context, id, cursor string, assert func() error) (TranscriptPage, error) {
	if !safeText(id, 192) || cursor != "" && !safeText(cursor, 512) || assert == nil {
		return TranscriptPage{}, ErrProtocol
	}
	params := map[string]any{"threadId": id, "limit": 20, "sortDirection": "desc"}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var result struct {
		Data       []json.RawMessage `json:"data"`
		NextCursor *string           `json:"nextCursor"`
	}
	if err := c.call(ctx, 12, "thread/items/list", params, &result, assert); err != nil {
		return TranscriptPage{}, err
	}
	if result.Data == nil || len(result.Data) > 20 || result.NextCursor != nil && (!safeText(*result.NextCursor, 512) || *result.NextCursor == cursor) {
		return TranscriptPage{}, ErrProtocol
	}
	page := TranscriptPage{Data: []protocol.TranscriptItem{}, NextCursor: result.NextCursor, ScannedItems: len(result.Data)}
	seen := map[string]bool{}
	for _, raw := range result.Data {
		v, include, err := projectTranscriptItem(raw)
		if err != nil {
			return TranscriptPage{}, err
		}
		if !include {
			page.OmittedItems++
			continue
		}
		if seen[v.ID] {
			return TranscriptPage{}, ErrProtocol
		}
		seen[v.ID] = true
		page.Data = append(page.Data, v)
	}
	if assert() != nil {
		return TranscriptPage{}, ErrUnavailable
	}
	return page, nil
}
func (c *AuthorizedCatalog) Items(ctx context.Context, owner string, expected Thread, cursor string, assert func() error) (TranscriptPage, error) {
	before, revision, err := c.ReadThread(ctx, owner, expected.ID, assert)
	if err != nil || !sameMessageTarget(before, expected) {
		return TranscriptPage{}, ErrNotAuthorized
	}
	guard := func() error {
		fresh, err := c.Check(owner, assert)
		if err != nil || fresh != revision {
			return ErrNotAuthorized
		}
		return nil
	}
	page, err := c.client.Items(ctx, expected.ID, cursor, guard)
	if err != nil {
		return TranscriptPage{}, err
	}
	after, afterRevision, err := c.ReadThread(ctx, owner, expected.ID, assert)
	if err != nil || afterRevision != revision || !sameMessageTarget(before, after) || guard() != nil {
		return TranscriptPage{}, ErrNotAuthorized
	}
	return page, nil
}
