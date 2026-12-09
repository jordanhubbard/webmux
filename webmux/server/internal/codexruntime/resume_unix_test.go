//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestUnloadedMessageResumesExactTargetThenRechecksBeforeOneQueue(t *testing.T) {
	for _, kind := range []string{"unloaded", "idle", "active", "unknown", "refused", "lost-ack", "wrong-id", "changed-cwd", "changed-created", "private-ack", "ephemeral-ack", "created-after", "cwd-after", "not-loaded-after", "private-after", "producer-after", "revoked-after"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "personal", []string{}, []string{})
			var reads, resumes, adds atomic.Int64
			var revoked atomic.Bool
			var cancelResume context.CancelFunc
			row := func() map[string]any {
				v := nativeThread("thread-1", "cli", "/owned", false)
				state := "notLoaded"
				if kind == "idle" || kind == "active" || kind == "unknown" {
					state = kind
				} else if resumes.Load() > 0 {
					state = "idle"
				}
				v["status"] = map[string]any{"type": state}
				return v
			}
			f := daemon(t, func(method string, request map[string]json.RawMessage) string {
				var result any
				switch method {
				case "thread/queue/list":
					return `{"id":5,"error":{"code":-32600,"message":"thread not found"}}`
				case "thread/read":
					n := reads.Add(1)
					v := row()
					if kind == "private-after" && n > 1 {
						v["threadSource"] = "cooperating.private.future:fixture"
					}
					if n > 1 {
						switch kind {
						case "created-after":
							v["createdAt"] = int64(43)
						case "cwd-after":
							v["cwd"] = "/other"
						case "not-loaded-after":
							v["status"] = map[string]any{"type": "notLoaded"}
						}
					}
					result = map[string]any{"thread": v}
				case "thread/resume":
					resumes.Add(1)
					var params map[string]any
					if json.Unmarshal(request["params"], &params) != nil || !reflect.DeepEqual(params, map[string]any{"threadId": "thread-1", "excludeTurns": true}) {
						t.Error("resume changed target or native configuration")
					}
					if kind == "refused" {
						return `{"id":6,"error":{"code":-32600,"message":"native writer refused"}}`
					}
					if kind == "lost-ack" {
						cancelResume()
						return ""
					}
					v := row()
					switch kind {
					case "wrong-id":
						v["id"] = "foreign"
					case "changed-cwd":
						v["cwd"] = "/other"
					case "changed-created":
						v["createdAt"] = int64(43)
					case "private-ack":
						v["threadSource"] = "cooperating.private.future:fixture"
					case "ephemeral-ack":
						v["ephemeral"] = true
					case "revoked-after":
						revoked.Store(true)
					case "producer-after":
						raw, err := os.ReadFile(source.Path)
						if err != nil || os.WriteFile(source.Path, append(raw, '\n'), 0600) != nil {
							t.Error("could not replace fixture producer revision")
						}
					}
					result = map[string]any{"thread": v}
				case "thread/queue/add":
					adds.Add(1)
					return queueReply("client-message", "fixture")
				default:
					t.Errorf("unexpected native method %s", method)
					return ""
				}
				var id uint64
				json.Unmarshal(request["id"], &id)
				raw, _ := json.Marshal(map[string]any{"id": id, "result": result})
				return string(raw)
			})
			catalog := enrolledOwnerTransport(t, f, source)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if kind == "lost-ack" {
				ctx, cancelResume = context.WithCancel(ctx)
				defer cancelResume()
			}
			assert := func() error {
				if revoked.Load() {
					return ErrNotAuthorized
				}
				return nil
			}
			_, err := catalog.QueueMessage(ctx, "owner", Thread{ID: "thread-1", Cwd: "/owned", CreatedAt: 42}, "client-message", "fixture", assert)
			loaded := kind == "idle" || kind == "active" || kind == "unknown"
			if kind == "unloaded" || loaded {
				if err != nil || adds.Load() != 1 {
					t.Fatal("new instruction did not reach exact native queue once", err, adds.Load())
				}
				if loaded && resumes.Load() != 0 || !loaded && (resumes.Load() != 1 || reads.Load() != 2) {
					t.Fatal("unexpected attachment/read sequence", resumes.Load(), reads.Load())
				}
			} else if !errors.Is(err, ErrNotDispatched) || adds.Load() != 0 || resumes.Load() != 1 {
				t.Fatal("failed attachment admitted input or retried", err, adds.Load(), resumes.Load())
			} else {
				var preparation *MessagePreparationError
				if !errors.As(err, &preparation) {
					t.Fatal("new-input rejection lost the separate attachment outcome", err)
				}
				outcome := "unknown"
				switch kind {
				case "refused":
					outcome = "native_rejected"
					if preparation.NativeCode == nil || *preparation.NativeCode != -32600 {
						t.Fatal("native refusal lost its bounded protocol code")
					}
				case "created-after", "cwd-after", "not-loaded-after", "private-after", "producer-after", "revoked-after":
					outcome = "acknowledged"
				}
				if preparation.AttachmentOutcome != outcome {
					t.Fatal("attachment uncertainty was confused with message submission", preparation.AttachmentOutcome, outcome)
				}
			}
		})
	}
}

func TestUnloadedMetadataReadDoesNotResume(t *testing.T) {
	source := producer(t, "personal", []string{}, []string{})
	f := daemon(t, func(method string, request map[string]json.RawMessage) string {
		if method != "thread/read" {
			t.Errorf("metadata read performed %s", method)
			return ""
		}
		v := nativeThread("thread-1", "cli", "/owned", false)
		v["status"] = map[string]any{"type": "notLoaded"}
		raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": v}})
		return string(raw)
	})
	catalog := enrolledOwnerTransport(t, f, source)
	if _, _, err := catalog.ReadThread(context.Background(), "owner", "thread-1", allow); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.methods(), []string{"initialize", "initialized", "thread/read"}) {
		t.Fatal("read attached or submitted input", f.methods())
	}
}

func TestMaterializedNativeQueueAdmissionSurvivesWriterRefusalAndLostWakeACK(t *testing.T) {
	for _, kind := range []string{"readable", "read-method-unsupported", "read-params-unsupported", "read-denied", "different-target-missing", "lost-wake-ack"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "personal", []string{}, []string{})
			var adds, resumes atomic.Int64
			var cancelWake context.CancelFunc
			f := daemon(t, func(method string, request map[string]json.RawMessage) string {
				switch method {
				case "thread/read":
					v := nativeThread("thread-1", "cli", "/owned", false)
					v["status"] = map[string]any{"type": "notLoaded"}
					v["canAcceptDirectInput"] = false
					raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": v}})
					return string(raw)
				case "thread/queue/list":
					var params map[string]any
					if json.Unmarshal(request["params"], &params) != nil || params["limit"] != float64(1) || params["threadId"] != "thread-1" {
						t.Error("queue preparation read lost exact target/bound")
					}
					switch kind {
					case "read-method-unsupported":
						return `{"id":5,"error":{"code":-32601,"message":"Method not found"}}`
					case "read-params-unsupported":
						return `{"id":5,"error":{"code":-32602,"message":"Invalid params"}}`
					case "read-denied":
						return `{"id":5,"error":{"code":-32600,"message":"Queue observation unavailable"}}`
					case "different-target-missing":
						return `{"id":5,"error":{"code":-32600,"message":"thread not found: another-thread"}}`
					}
					return `{"id":5,"result":{"data":[],"nextCursor":null}}`
				case "thread/queue/add":
					if resumes.Load() != 0 {
						t.Error("writer acquisition became a new input gate")
					}
					adds.Add(1)
					return queueReply("client-message", "fixture")
				case "thread/resume":
					resumes.Add(1)
					if adds.Load() != 1 {
						t.Error("native queue authority was not used before waking")
					}
					if kind == "lost-wake-ack" {
						cancelWake()
						return ""
					}
					return `{"id":6,"error":{"code":-32600,"message":"another native writer owns this thread"}}`
				}
				t.Error("unexpected native operation")
				return ""
			})
			catalog := enrolledOwnerTransport(t, f, source)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			ctx, cancelWake = context.WithCancel(ctx)
			defer cancelWake()
			value, err := catalog.QueueMessage(ctx, "owner", Thread{ID: "thread-1", Cwd: "/owned", CreatedAt: 42}, "client-message", "fixture", allow)
			if err != nil || value.ID != "native-queue-id" || adds.Load() != 1 || resumes.Load() != 1 {
				t.Fatal("wake-up failure erased native admission or replayed input", err, adds.Load(), resumes.Load())
			}
			if kind == "lost-wake-ack" {
				if value.AttachmentOutcome != "unknown" {
					t.Fatal("lost attachment acknowledgment was reported as known")
				}
			} else if value.AttachmentOutcome != "native_rejected" || value.AttachmentNativeCode == nil || *value.AttachmentNativeCode != -32600 {
				t.Fatal("native admission was confused with writer acceptance")
			}
		})
	}
}
