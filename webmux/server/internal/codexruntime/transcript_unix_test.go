//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
)

func TestItemsProjectsBoundedNativeConversationWithoutWriting(t *testing.T) {
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		if method != "thread/items/list" {
			t.Fatal("unexpected native method", method)
		}
		var params map[string]any
		json.Unmarshal(r["params"], &params)
		if params["threadId"] != "thread-1" || params["limit"] != float64(20) || params["sortDirection"] != "desc" || len(params) != 3 {
			t.Fatal("unbounded or wrong native target")
		}
		raw, _ := json.Marshal(map[string]any{"id": 12, "result": map[string]any{"data": []any{
			map[string]any{"turnId": "turn-1", "item": map[string]any{"id": "reply", "type": "agentMessage", "text": strings.Repeat("é", 3000), "secret": "DO_NOT_EXPORT"}},
			map[string]any{"turnId": "turn-1", "item": map[string]any{"id": "command", "type": "commandExecution", "aggregatedOutput": "date output\n", "status": "completed", "exitCode": 0, "command": "PRIVATE_COMMAND"}},
			map[string]any{"turnId": "turn-1", "item": map[string]any{"id": "user", "type": "userMessage", "clientId": "queued:original", "content": []any{map[string]any{"type": "text", "text": "date"}, map[string]any{"type": "image", "text": "PRIVATE_IMAGE"}}}},
			map[string]any{"turnId": "turn-1", "item": map[string]any{"id": "reasoning", "type": "reasoning", "text": "PRIVATE_REASONING"}},
		}, "nextCursor": "next-native"}})
		return string(raw)
	})
	c := dial(t, f)
	page, err := c.Items(context.Background(), "thread-1", "", allow)
	if err != nil || len(page.Data) != 3 || page.ScannedItems != 4 || page.OmittedItems != 1 || !page.Data[0].Truncated || len(page.Data[0].Text) != 4096 || page.Data[1].ExitCode == nil || *page.Data[1].ExitCode != 0 || page.Data[2].ClientMessageID != "queued:original" {
		t.Fatal("projection/correlation failed", err)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "PRIVATE_") || strings.Contains(string(raw), "DO_NOT_EXPORT") {
		t.Fatal("private native fields escaped")
	}
	for _, m := range f.methods() {
		if m != "initialize" && m != "initialized" && m != "thread/items/list" {
			t.Fatal("read sent native mutation", m)
		}
	}
}
func TestItemsRejectsMalformedAndRevokedPages(t *testing.T) {
	for _, kind := range []string{"null", "too-many", "duplicate", "bad-type", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			live := true
			f := daemon(t, func(method string, r map[string]json.RawMessage) string {
				row := map[string]any{"turnId": "turn", "item": map[string]any{"id": "item", "type": "commandExecution", "status": "completed", "exitCode": 0, "aggregatedOutput": "ok"}}
				var rows any = []any{row}
				switch kind {
				case "null":
					rows = nil
				case "too-many":
					data := []any{}
					for i := 0; i < 21; i++ {
						data = append(data, row)
					}
					rows = data
				case "duplicate":
					rows = []any{row, row}
				case "bad-type":
					row["item"].(map[string]any)["status"] = "invented"
				case "revoked":
					live = false
				}
				raw, _ := json.Marshal(map[string]any{"id": 12, "result": map[string]any{"data": rows, "nextCursor": nil}})
				return string(raw)
			})
			c := dial(t, f)
			_, err := c.Items(context.Background(), "thread-1", "", func() error {
				if !live {
					return ErrNotAuthorized
				}
				return nil
			})
			if err == nil {
				t.Fatal("invalid/revoked page published")
			}
		})
	}
}
func TestCatalogItemsRejectsPrivateAndChangedTargetsBeforePublication(t *testing.T) {
	for _, kind := range []string{"public", "private", "changed", "changed-after-read"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "omni-codex", []string{}, []string{})
			var reads atomic.Int64
			var pages atomic.Int64
			f := daemon(t, func(method string, r map[string]json.RawMessage) string {
				if method == "thread/read" {
					created := 12
					if kind == "changed" || kind == "changed-after-read" && reads.Add(1) > 1 {
						created = 13
					}
					src := any(nil)
					if kind == "private" {
						src = "cooperating.private.future:fixture"
					}
					raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": map[string]any{"id": "thread-1", "cwd": "/owned", "createdAt": created, "threadSource": src, "ephemeral": false}}})
					return string(raw)
				}
				if method != "thread/items/list" {
					t.Fatal("unexpected native operation", method)
				}
				pages.Add(1)
				return `{"id":12,"result":{"data":[],"nextCursor":null}}`
			})
			c := enrolled(t, f, source)
			page, err := c.Items(context.Background(), "owner", Thread{ID: "thread-1", Cwd: "/owned", CreatedAt: 12}, "", allow)
			if kind == "public" {
				if err != nil || page.Data == nil || pages.Load() != 1 {
					t.Fatal("public read failed", err)
				}
			} else if err == nil {
				t.Fatal("private/changed target published")
			}
		})
	}
}
func TestTranscriptRejectsCaseVariantProjectedFields(t *testing.T) {
	for _, raw := range []string{
		`{"turnId":"one","TurnId":"other","item":{"id":"a","type":"agentMessage","text":"reply"}}`,
		`{"turnId":"one","item":{"id":"a","type":"agentMessage","Type":"userMessage","text":"reply"}}`,
		`{"turnId":"one","item":{"id":"a","type":"userMessage","content":[{"type":"image","Type":"text","text":"private"}]}}`,
	} {
		if _, _, err := projectTranscriptItem(json.RawMessage(raw)); err == nil {
			t.Fatal("case alias accepted")
		}
	}
}

func TestTranscriptOmitsUnsupportedKindsBeforeDecodingTheirPrivateFields(t *testing.T) {
	raw := json.RawMessage(`{"turnId":"turn","item":{"id":"future","type":"futureItem","text":{"private":"not conversation text"},"content":{"opaque":true}}}`)
	if _, include, err := projectTranscriptItem(raw); err != nil || include {
		t.Fatal("unsupported item fields must be omitted", err)
	}
	raw = json.RawMessage(`{"turnId":"turn","item":{"id":"user","type":"userMessage","content":[{"type":"text","text":"owned text"},{"type":"futureAttachment","text":{"private":"not text"}}]}}`)
	value, include, err := projectTranscriptItem(raw)
	if err != nil || !include || value.Text != "owned text" {
		t.Fatal("attachment fields affected public text", err)
	}
}
