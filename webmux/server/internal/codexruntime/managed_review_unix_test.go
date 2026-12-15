//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
)

func TestReopenIdleManagedThreadRefusesNativeWorkBeforeResume(t *testing.T) {
	for _, mode := range []string{"complete", "unloaded-history", "active", "unfinished", "queued", "foreign-loaded"} {
		t.Run(mode, func(t *testing.T) {
			var resumed atomic.Int64
			source := producer(t, "personal", []string{}, []string{})
			f := daemon(t, func(method string, request map[string]json.RawMessage) string {
				var result any
				row := nativeThread("thread-1", "user", "/owned", false)
				row["status"] = map[string]any{"type": "notLoaded"}
				if resumed.Load() != 0 {
					row["status"] = map[string]any{"type": "idle"}
				}
				switch method {
				case "thread/read":
					result = map[string]any{"thread": row}
				case "thread/loaded/list":
					loaded := []string{}
					if resumed.Load() != 0 {
						loaded = append(loaded, "thread-1")
					}
					if mode == "foreign-loaded" {
						loaded = append(loaded, "another-thread")
					}
					result = map[string]any{"data": loaded, "nextCursor": nil}
				case "thread/goal/get":
					status := "complete"
					if mode == "active" {
						status = "active"
					}
					result = map[string]any{"goal": map[string]any{
						"threadId": "thread-1", "createdAt": 100, "objective": "retained goal",
						"status": status, "tokensUsed": 24, "timeUsedSeconds": 4,
					}}
				case "thread/turns/list":
					if mode == "unloaded-history" && resumed.Load() == 0 {
						result = map[string]any{"data": []any{}}
						break
					}
					status := "completed"
					if mode == "unfinished" {
						status = "inProgress"
					}
					result = map[string]any{"data": []any{map[string]any{
						"id": "turn-1", "status": status, "startedAt": 100, "completedAt": 101, "durationMs": 1000,
					}}}
				case "thread/queue/list":
					data := []any{}
					if mode == "queued" {
						data = append(data, map[string]any{"id": "queued-instruction"})
					}
					result = map[string]any{"data": data, "nextCursor": nil}
				case "thread/resume":
					resumed.Add(1)
					row["status"] = map[string]any{"type": "idle"}
					result = map[string]any{"thread": row}
				case "thread/backgroundTerminals/list":
					result = map[string]any{"data": []any{}, "nextCursor": nil}
				default:
					t.Errorf("unexpected native operation %s", method)
				}
				reply, _ := json.Marshal(map[string]any{"id": request["id"], "result": result})
				return string(reply)
			})
			c := enrolledOwnerTransport(t, f, source)
			c.client.managedCheck = allow
			result, err := c.ReopenIdleManagedThread(context.Background(), "owner", Thread{ID: "thread-1", Cwd: "/owned", CreatedAt: 42}, allow)
			if mode == "complete" || mode == "unloaded-history" {
				if err != nil || resumed.Load() != 1 || result.NativeStatus != "idle" {
					t.Fatal("completed conversation did not reopen idle", err, resumed.Load())
				}
			} else if err == nil || resumed.Load() != 0 {
				t.Fatal("recovery could start native work", err, resumed.Load())
			}
		})
	}
}
