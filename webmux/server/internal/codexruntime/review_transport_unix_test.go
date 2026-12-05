//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeOwnerCanAnswerWhileResumeRPCIsWaitingForThatDecision(t *testing.T) {
	source := producer(t, "personal", []string{}, []string{})
	var resumed atomic.Bool
	var replies, queued atomic.Int64
	thread := func() map[string]any {
		v := nativeThread("owned", "cli", "/owned", false)
		state := "notLoaded"
		if resumed.Load() {
			state = "idle"
		}
		v["status"] = map[string]any{"type": state}
		return v
	}
	f := daemon(t, func(method string, request map[string]json.RawMessage) string {
		switch method {
		case "thread/queue/list":
			return `{"id":5,"error":{"code":-32600,"message":"thread not found: owned"}}`
		case "thread/read":
			raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": thread()}})
			return string(raw)
		case "thread/resume":
			return `{"id":77,"method":"item/commandExecution/requestApproval","params":{"threadId":"owned","turnId":"turn","itemId":"item","availableDecisions":["accept","decline"]}}`
		case "": // JSON-RPC result frame for the native server request.
			replies.Add(1)
			var id int
			var result map[string]any
			if json.Unmarshal(request["id"], &id) != nil || id != 77 || json.Unmarshal(request["result"], &result) != nil || len(result) != 1 || result["decision"] != "accept" {
				t.Error("owner response changed its original native binding")
			}
			resumed.Store(true)
			raw, _ := json.Marshal(map[string]any{"id": 6, "result": map[string]any{"thread": thread()}})
			return string(raw)
		case "thread/queue/add":
			queued.Add(1)
			return queueReply("client-message", "fixture")
		default:
			t.Errorf("unexpected native method %s", method)
			return ""
		}
	})
	catalog := enrolledOwnerTransport(t, f, source)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := catalog.QueueMessage(ctx, "owner", Thread{ID: "owned", Cwd: "/owned", CreatedAt: 42}, "client-message", "fixture", allow)
		done <- err
	}()
	var question NativeReview
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		rows, err := catalog.PendingReviews(ctx, "owner", "owned", allow)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 {
			question = rows[0]
			break
		}
		time.Sleep(time.Millisecond)
	}
	if question.ID == "" {
		t.Fatal("native decision was lost behind the awaiting resume")
	}
	state, err := catalog.RespondReview(ctx, "owner", "owned", question.ID, json.RawMessage(`{"decision":"accept"}`), allow)
	if err != nil || !state.ResponseAttempted || !state.ResponseSubmitted {
		t.Fatal("owner could not submit the exact native response", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("approved resume did not reach its one new input", err)
		}
	case <-ctx.Done():
		t.Fatal("response writer waited behind the RPC it needed to unblock")
	}
	if replies.Load() != 1 || queued.Load() != 1 {
		t.Fatal("native response or new input repeated", replies.Load(), queued.Load())
	}
	if _, err := catalog.RespondReview(ctx, "owner", "owned", question.ID, json.RawMessage(`{"decision":"accept"}`), allow); err != nil || replies.Load() != 1 {
		t.Fatal("duplicate HTTP observation resent a native decision", err)
	}
}

func TestNativeReviewFreshAuthorizationIsRecheckedAtResponseWrite(t *testing.T) {
	for _, kind := range []string{"revoked", "private"} {
		t.Run(kind, func(t *testing.T) {
			source := producer(t, "personal", []string{}, []string{})
			var writes atomic.Int64
			f := daemon(t, func(method string, request map[string]json.RawMessage) string {
				writes.Add(1)
				t.Error("a response reached the native transport after its authority changed")
				return ""
			})
			catalog := enrolledOwnerTransport(t, f, source)
			if err := catalog.client.reviews.track(Thread{ID: "owned", Cwd: "/owned", CreatedAt: 42}); err != nil {
				t.Fatal(err)
			}
			q := registerReview(t, &catalog.client.reviews, "1")
			var revoked atomic.Bool
			var checks atomic.Int64
			preflight := make(chan struct{})
			assert := func() error {
				if revoked.Load() {
					return ErrNotAuthorized
				}
				if checks.Add(1) == 3 {
					close(preflight)
				}
				return nil
			}
			// Hold only the frame writer, not the RPC/reader gates. The owner
			// can pass an earlier check and still lose authority before send.
			catalog.client.writeMu.Lock()
			done := make(chan error, 1)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			go func() {
				_, err := catalog.RespondReview(ctx, "owner", "owned", q.ID, json.RawMessage(`{"decision":"accept"}`), assert)
				done <- err
			}()
			select {
			case <-preflight:
			case <-ctx.Done():
				catalog.client.writeMu.Unlock()
				t.Fatal("response did not reach its preflight barrier")
			}
			if kind == "revoked" {
				revoked.Store(true)
			} else {
				raw, err := os.ReadFile(source.Path)
				var value map[string]any
				if err != nil || json.Unmarshal(raw, &value) != nil {
					catalog.client.writeMu.Unlock()
					t.Fatal("fixture producer unavailable")
				}
				value["excluded_session_ids"] = []string{"owned"}
				raw, _ = json.Marshal(value)
				if err = os.WriteFile(source.Path, raw, 0600); err != nil {
					catalog.client.writeMu.Unlock()
					t.Fatal(err)
				}
			}
			catalog.client.writeMu.Unlock()
			if err := <-done; err == nil || writes.Load() != 0 {
				t.Fatal("changed authority was not fenced", err)
			}
			state, err := catalog.client.reviews.get(q.ID)
			if err != nil || state.ResponseAttempted {
				t.Fatal("known-unsent response was classified as a native attempt", err)
			}
			if kind == "private" {
				if _, err := catalog.PendingReviews(ctx, "owner", "owned", allow); !errors.Is(err, ErrNotAuthorized) {
					t.Fatal("private question remained visible", err)
				}
			}
		})
	}
}

func TestOwnerReviewConnectionSubscribesLoadedTargetAfterAdmissionOnlyOnce(t *testing.T) {
	source := producer(t, "personal", []string{}, []string{})
	var adds, resumes atomic.Int64
	f := daemon(t, func(method string, request map[string]json.RawMessage) string {
		switch method {
		case "thread/read", "thread/resume":
			if method == "thread/resume" {
				resumes.Add(1)
				var params map[string]any
				if json.Unmarshal(request["params"], &params) != nil || len(params) != 2 || params["threadId"] != "owned" || params["excludeTurns"] != true || adds.Load() == 0 {
					t.Error("review subscription changed native settings or gated input")
				}
			}
			v := nativeThread("owned", "cli", "/owned", false)
			v["status"] = map[string]any{"type": "active"}
			var id uint64
			json.Unmarshal(request["id"], &id)
			raw, _ := json.Marshal(map[string]any{"id": id, "result": map[string]any{"thread": v}})
			return string(raw)
		case "thread/queue/start":
			return `{"id":7,"error":{"code":-32600,"message":"native turn already active"}}`
		case "thread/queue/add":
			adds.Add(1)
			var params struct {
				Client string `json:"clientUserMessageId"`
			}
			json.Unmarshal(request["params"], &params)
			return queueReply(params.Client, "fixture")
		}
		t.Error("unexpected native operation")
		return ""
	})
	catalog := enrolledOwnerTransport(t, f, source)
	catalog.client.ownerReviews = true
	for _, id := range []string{"first-original", "second-original"} {
		if _, err := catalog.QueueMessage(context.Background(), "owner", Thread{ID: "owned", Cwd: "/owned", CreatedAt: 42}, id, "fixture", allow); err != nil {
			t.Fatal(err)
		}
	}
	if adds.Load() != 2 || resumes.Load() != 1 {
		t.Fatal("review subscription repeated or replaced input", adds.Load(), resumes.Load())
	}
}

func TestNativeOwnerQuestionSurvivesResumeBudgetWithoutReplayingNewInput(t *testing.T) {
	source := producer(t, "personal", []string{}, []string{})
	var replies, queued atomic.Int64
	f := daemon(t, func(method string, request map[string]json.RawMessage) string {
		switch method {
		case "thread/read":
			v := nativeThread("owned", "cli", "/owned", false)
			v["status"] = map[string]any{"type": "notLoaded"}
			raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": v}})
			return string(raw)
		case "thread/queue/list":
			return `{"id":5,"error":{"code":-32600,"message":"thread not found: owned"}}`
		case "thread/resume":
			return `{"id":77,"method":"item/commandExecution/requestApproval","params":{"threadId":"owned","availableDecisions":["decline"]}}`
		case "":
			replies.Add(1)
			raw, _ := json.Marshal(map[string]any{"id": 6, "result": map[string]any{"thread": nativeThread("owned", "cli", "/owned", false)}})
			return string(raw)
		case "thread/queue/add":
			queued.Add(1)
			return queueReply("new-original", "fixture")
		default:
			t.Errorf("unexpected method %s", method)
			return ""
		}
	})
	c := enrolledOwnerTransport(t, f, source)
	started := time.Now()
	_, err := c.QueueMessage(context.Background(), "owner", Thread{ID: "owned", Cwd: "/owned", CreatedAt: 42}, "new-original", "fixture", allow)
	if !errors.Is(err, ErrNotDispatched) || time.Since(started) < 5*time.Second {
		t.Fatal("resume budget did not preserve unsent new input", err)
	}
	// The original RPC has returned, but an actual human can still answer its
	// exact question after the ordinary five-second transport budget.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	rows, err := c.PendingReviews(ctx, "owner", "owned", allow)
	if err != nil || len(rows) != 1 {
		t.Fatal("question lost with RPC budget", err)
	}
	if _, err = c.RespondReview(ctx, "owner", "owned", rows[0].ID, json.RawMessage(`{"decision":"decline"}`), allow); err != nil {
		t.Fatal(err)
	}
	// The exact late native acknowledgment drains the original serialization
	// slot. A new read is permitted, but the unsent original is never resumed.
	if _, _, err = c.ReadThread(ctx, "owner", "owned", allow); err != nil {
		t.Fatal("late native ACK failed to release its slot", err)
	}
	if replies.Load() != 1 || queued.Load() != 0 {
		t.Fatal("response or new input replayed", replies.Load(), queued.Load())
	}
}

func TestNativeReviewTargetCapacityRetiresConnectionBeforeNewInput(t *testing.T) {
	source := producer(t, "personal", []string{}, []string{})
	f := daemon(t, func(method string, _ map[string]json.RawMessage) string {
		if method == "thread/read" {
			raw, _ := json.Marshal(map[string]any{"id": 3, "result": map[string]any{"thread": nativeThread("next", "cli", "/owned", false)}})
			return string(raw)
		}
		t.Errorf("capacity failure sent native method %s", method)
		return ""
	})
	c := enrolledOwnerTransport(t, f, source)
	for n := 0; n < maxNativeReviews; n++ {
		if err := c.client.reviews.track(Thread{ID: fmt.Sprintf("old-%d", n), Cwd: "/owned", CreatedAt: 42}); err != nil {
			t.Fatal(err)
		}
	}
	_, err := c.QueueMessage(context.Background(), "owner", Thread{ID: "next", Cwd: "/owned", CreatedAt: 42}, "never-sent", "fixture", allow)
	if !errors.Is(err, ErrNotDispatched) || c.client.current() == nil {
		t.Fatal("capacity permanently poisoned cached connection instead of retiring it", err)
	}
	if _, err = c.PendingReviews(context.Background(), "owner", "next", allow); err == nil {
		t.Fatal("retired connection still exposed reply authority")
	}
}
