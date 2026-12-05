//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
)

func TestOwnerStartsOnlyFreshCorrelatedQueuedItemAndPreservesAdmission(t *testing.T) {
	for _, outcome := range []string{"acknowledged", "active", "lost", "malformed-ack", "private-after-add", "identity-after-add", "malformed-queue"} {
		t.Run(outcome, func(t *testing.T) {
			source := producer(t, "personal", []string{}, []string{})
			var adds, starts atomic.Int64
			var added atomic.Bool
			f := daemon(t, func(method string, request map[string]json.RawMessage) string {
				switch method {
				case "thread/read", "thread/resume":
					v := nativeThread("owned", "cli", "/owned", false)
					if added.Load() && outcome == "identity-after-add" {
						v["createdAt"] = 43
					}
					if added.Load() && outcome == "private-after-add" {
						v["threadSource"] = "cooperating.private.future:fixture"
					}
					var id int
					json.Unmarshal(request["id"], &id)
					raw, _ := json.Marshal(map[string]any{"id": id, "result": map[string]any{"thread": v}})
					return string(raw)
				case "thread/queue/add":
					adds.Add(1)
					added.Store(true)
					if outcome == "malformed-queue" {
						return queueReply("different-original", "fixture")
					}
					return queueReply("new-original", "fixture")
				case "thread/queue/start":
					starts.Add(1)
					var params map[string]any
					json.Unmarshal(request["params"], &params)
					if len(params) != 2 || params["threadId"] != "owned" || params["queuedSubmissionId"] != "native-queue-id" {
						t.Error("started a different or enumerated queue item")
					}
					switch outcome {
					case "active":
						return `{"id":7,"error":{"code":-32600,"message":"active native turn"}}`
					case "lost":
						return "{"
					case "malformed-ack":
						return `{"id":7,"result":{"turn":{}}}`
					default:
						return `{"id":7,"result":{"turn":{"id":"native-started-turn"}}}`
					}
				default:
					t.Error("unexpected native method", method)
					return ""
				}
			})
			c := enrolledOwnerTransport(t, f, source)
			c.client.ownerReviews = true
			q, err := c.QueueMessage(context.Background(), "owner", Thread{ID: "owned", Cwd: "/owned", CreatedAt: 42}, "new-original", "fixture", allow)
			if outcome == "malformed-queue" {
				if err == nil || starts.Load() != 0 {
					t.Fatal("uncorrelated queue ACK started input")
				}
				return
			}
			if err != nil || q.ClientMessageID != "new-original" || adds.Load() != 1 {
				t.Fatal("later start erased original queue admission", err)
			}
			if outcome == "private-after-add" || outcome == "identity-after-add" {
				if starts.Load() != 0 || q.StartOutcome != "not_attempted" {
					t.Fatal("changed target started input")
				}
				return
			}
			if starts.Load() != 1 {
				t.Fatal("native start was repeated or omitted", starts.Load())
			}
			expected := "unknown"
			if outcome == "active" {
				expected = "native_rejected"
			}
			if outcome == "acknowledged" {
				expected = "acknowledged"
			}
			if q.StartOutcome != expected {
				t.Fatal("start outcome conflated with admission", q.StartOutcome)
			}
			if outcome == "acknowledged" && q.StartedTurnID != "native-started-turn" {
				t.Fatal("native turn ACK missing")
			}
		})
	}
}
