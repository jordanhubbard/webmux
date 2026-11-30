//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func queueReply(clientID, text string) string {
	raw, _ := json.Marshal(map[string]any{"id": 4, "result": map[string]any{"queuedSubmission": map[string]any{
		"id": "native-queue-id", "clientUserMessageId": clientID, "input": []any{map[string]any{"type": "text", "text": text}}}}})
	return string(raw)
}
func TestQueueMessageUsesTypedNativeQueueWithoutResumingOrChangingPermissions(t *testing.T) {
	text := "Owned fixture message"
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		if method != "thread/queue/add" {
			t.Error("unexpected native operation")
			return ""
		}
		var params map[string]any
		json.Unmarshal(r["params"], &params)
		if len(params) != 3 || params["threadId"] != "thread-1" || params["clientUserMessageId"] != "client-message" {
			t.Error("native actor or policy overrides sent")
		}
		return queueReply("client-message", text)
	})
	c := dial(t, f)
	value, err := c.QueueMessage(context.Background(), "thread-1", "client-message", text, allow)
	digest := sha256.Sum256([]byte(text))
	if err != nil || value.ID != "native-queue-id" || value.ClientMessageID != "client-message" || value.TextSHA256 != hex.EncodeToString(digest[:]) {
		t.Fatal("native admission not correlated", err)
	}
	raw, _ := json.Marshal(value)
	if strings.Contains(string(raw), text) {
		t.Fatal("input text escaped admission projection")
	}
	for _, m := range f.methods() {
		if m != "initialize" && m != "initialized" && m != "thread/queue/add" {
			t.Fatal("writer, turn or permission operation sent")
		}
	}
}
func TestQueueMessageRejectsBeforeDispatchAndTreatsUncertainRepliesAsUnknown(t *testing.T) {
	for _, kind := range []string{"no-assertion", "revoked", "cancelled", "wrong-client", "wrong-text", "malformed"} {
		t.Run(kind, func(t *testing.T) {
			f := daemon(t, func(method string, r map[string]json.RawMessage) string {
				switch kind {
				case "wrong-client":
					return queueReply("foreign-client", "fixture")
				case "wrong-text":
					return queueReply("client-message", "changed")
				case "malformed":
					return "{"
				default:
					t.Error("unapproved message reached native transport")
					return ""
				}
			})
			c := dial(t, f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			assert := allow
			if kind == "no-assertion" {
				assert = nil
			}
			if kind == "revoked" {
				assert = func() error { return ErrNotAuthorized }
			}
			if kind == "cancelled" {
				cancel()
			}
			_, err := c.QueueMessage(ctx, "thread-1", "client-message", "fixture", assert)
			if err == nil {
				t.Fatal("invalid message admitted")
			}
			before := kind == "no-assertion" || kind == "revoked" || kind == "cancelled"
			if before != errors.Is(err, ErrNotDispatched) {
				t.Fatal("uncertain send classified as safe to replay", err)
			}
		})
	}
}
func TestCatalogMessageRequiresPublicExactTargetAndPreservesNativeQueueAuthority(t *testing.T) {
	for _, kind := range []string{"public", "legacy-private", "marker-private", "ephemeral", "foreign-writer", "changed-creation", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "omni-codex", []string{}, []string{})
			if kind == "legacy-private" {
				source = producer(t, "omni-codex", []string{"thread-1"}, []string{})
			}
			var adds atomic.Int64
			f := daemon(t, func(method string, r map[string]json.RawMessage) string {
				if method == "thread/read" {
					row := map[string]any{"id": "thread-1", "cwd": "/owned", "createdAt": 12, "threadSource": nil, "ephemeral": false, "canAcceptDirectInput": true}
					switch kind {
					case "marker-private":
						row["threadSource"] = "cooperating.private.v99:fixture"
					case "ephemeral":
						row["ephemeral"] = true
					case "foreign-writer":
						row["canAcceptDirectInput"] = false
					case "changed-creation":
						row["createdAt"] = 13
					}
					raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": row}})
					return string(raw)
				}
				if method == "thread/queue/add" {
					adds.Add(1)
					return queueReply("client-message", "fixture")
				}
				t.Error("unexpected native method")
				return ""
			})
			c := enrolled(t, f, source)
			assert := allow
			if kind == "revoked" {
				assert = func() error { return ErrNotAuthorized }
			}
			_, err := c.QueueMessage(context.Background(), "owner", Thread{ID: "thread-1", Cwd: "/owned", CreatedAt: 12}, "client-message", "fixture", assert)
			if kind == "public" || kind == "foreign-writer" {
				if err != nil || adds.Load() != 1 {
					t.Fatal("owned native queue failed", err)
				}
			} else if !errors.Is(err, ErrNotDispatched) || adds.Load() != 0 {
				t.Fatal("private/stale/foreign target reached native queue", err)
			}
		})
	}
}
func TestOriginalJournalPreventsDuplicateNativeQueueAfterResponseLoss(t *testing.T) {
	var adds atomic.Int64
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		if method != "thread/queue/add" {
			t.Error("unexpected native method")
		}
		adds.Add(1)
		return "{" // Native admission may have happened; no valid response reached caller.
	})
	client := dial(t, f)
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	store := &storage.Store{Home: root}
	if _, err := store.InitializeOriginalOperations(context.Background()); err != nil {
		t.Fatal(err)
	}
	original := storage.OriginalAdmission{Scope: strings.Repeat("a", 64), RequestID: "original-message", Digest: strings.Repeat("b", 64), NativeID: "client-message", Context: `{"operation":"session.message","owned":true}`}
	effect := func() error {
		_, err := client.QueueMessage(context.Background(), "thread-1", "client-message", "fixture", allow)
		return err
	}
	first, err := store.AdmitOriginal(context.Background(), original, effect)
	if err != nil || first.Disposition != "uncertain" {
		t.Fatal("lost native acknowledgement became a known outcome", err)
	}
	restarted := &storage.Store{Home: root}
	second, err := restarted.AdmitOriginal(context.Background(), original, effect)
	if err != nil || second != first || adds.Load() != 1 {
		t.Fatal("native queue request replayed after retained uncertainty", err)
	}
	receipt, err := restarted.ReadOriginal(context.Background(), original.Scope, original.RequestID)
	if err != nil || receipt != first || adds.Load() != 1 {
		t.Fatal("receipt read sent another queue request", err)
	}
}

func TestQueueEvidenceProjectsCorrelationWithoutTextOrExecutionClaims(t *testing.T) {
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		if method != "thread/queue/list" {
			t.Error("unexpected queue evidence operation")
			return ""
		}
		return `{"id":5,"result":{"data":[{"id":"queue-item","clientUserMessageId":"client-message","input":[{"type":"text","text":"private fixture"}],"status":"active"}],"nextCursor":null}}`
	})
	c := dial(t, f)
	page, err := c.QueueEvidence(context.Background(), "thread-1", "", allow)
	if err != nil || len(page.Data) != 1 || page.Data[0].TextSHA256 == "" {
		t.Fatal("native evidence unavailable", err)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "private fixture") || strings.Contains(string(raw), "active") {
		t.Fatal("queue read projected text or execution status")
	}
}

func TestQueueGrantIsRecheckedAfterAnEarlierSerializedRead(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var adds atomic.Int64
	f := daemon(t, func(method string, r map[string]json.RawMessage) string {
		if method == "thread/list" {
			entered <- struct{}{}
			<-release
			return `{"id":2,"result":{"data":[],"nextCursor":null}}`
		}
		if method == "thread/queue/add" {
			adds.Add(1)
			return queueReply("client-message", "fixture")
		}
		t.Error("unexpected native method")
		return ""
	})
	c := dial(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	readDone := make(chan error, 1)
	go func() { _, err := c.List(ctx, ""); readDone <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("native serialization fixture did not begin")
	}
	var revoked atomic.Bool
	queueDone := make(chan error, 1)
	go func() {
		_, err := c.QueueMessage(ctx, "thread-1", "client-message", "fixture", func() error {
			if revoked.Load() {
				return ErrNotAuthorized
			}
			return nil
		})
		queueDone <- err
	}()
	revoked.Store(true)
	once.Do(func() { close(release) })
	if err := <-readDone; err != nil {
		t.Fatal("earlier native read failed", err)
	}
	if err := <-queueDone; !errors.Is(err, ErrNotDispatched) || adds.Load() != 0 {
		t.Fatal("stale queued authority reached native dispatch", err)
	}
}
