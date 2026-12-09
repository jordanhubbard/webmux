//go:build unix

package codexruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gorilla/websocket"
)

// NativeRPCError retains a bounded code/reason, never private native text.
type NativeRPCError struct {
	Code   int
	Reason string
}

type metadataReply struct {
	result json.RawMessage
	failed bool
	code   *int
	reason string
	err    error
}

type metadataRead struct {
	id            uint64
	method        string
	target        string
	notifications int
	reply         chan metadataReply
}

func (e *NativeRPCError) Error() string { return "codex_native_rpc_rejected" }
func (e *NativeRPCError) Unwrap() error { return ErrUnavailable }

func (c *Client) failRead(err error) {
	c.readMu.Lock()
	if c.readErr == nil {
		c.readErr = err
	}
	if pending := c.pending; pending != nil {
		c.pending = nil
		pending.reply <- metadataReply{err: c.readErr}
	}
	c.readMu.Unlock()
	c.Close()
}

// Keep the sole socket reader alive between requests. Idle daemon notifications
// are validated and discarded, never retained as history or execution evidence.
// The existing message ceiling and active-request notification budget remain.

func (c *Client) readLoop() {
	defer close(c.readerDone)
	for {
		kind, raw, err := c.conn.ReadMessage()
		if err != nil {
			c.failRead(ErrUnavailable)
			return
		}
		if kind != websocket.TextMessage || !uniqueJSON(raw) {
			c.failRead(ErrProtocol)
			return
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(raw, &envelope) != nil || envelope == nil {
			c.failRead(ErrProtocol)
			return
		}
		if method, notification := envelope["method"]; notification {
			var name string
			if envelope["result"] != nil || envelope["error"] != nil || json.Unmarshal(method, &name) != nil || !safeText(name, 128) {
				c.failRead(ErrProtocol)
				return
			}
			if c.activityHints != nil {
				select {
				case c.activityHints <- struct{}{}:
				default:
				}
			}
			if envelope["id"] != nil {
				if !c.ownerTransport {
					c.failRead(ErrProtocol)
					return
				}
				if _, err := c.reviews.register(envelope["id"], name, envelope["params"]); err != nil && !errors.Is(err, ErrNotAuthorized) {
					c.failRead(err)
					return
				}
				// A request for a different native thread is not this connection's
				// authority to answer. Do not expose it or win a response race.
				continue
			}
			if name == "serverRequest/resolved" {
				var params map[string]json.RawMessage
				if json.Unmarshal(envelope["params"], &params) == nil {
					var thread string
					if params["threadId"] == nil || json.Unmarshal(params["threadId"], &thread) == nil && safeText(thread, 200) {
						c.reviews.resolve(params["requestId"], thread)
					}
				}
			}
			c.readMu.Lock()
			flood := false
			if c.pending != nil {
				c.pending.notifications++
				flood = c.pending.notifications > maxNotifications
			}
			c.readMu.Unlock()
			if flood {
				c.failRead(ErrProtocol)
				return
			}
			continue
		}
		var id uint64
		hasResult, hasError := envelope["result"] != nil, envelope["error"] != nil
		if json.Unmarshal(envelope["id"], &id) != nil || hasResult == hasError {
			c.failRead(ErrProtocol)
			return
		}
		c.readMu.Lock()
		pending := c.pending
		if pending == nil || pending.id != id {
			c.readMu.Unlock()
			c.failRead(ErrProtocol)
			return
		}
		c.pending = nil
		var code *int
		reason := ""
		if hasError {
			var rejection map[string]json.RawMessage
			var number *int64
			if json.Unmarshal(envelope["error"], &rejection) == nil && json.Unmarshal(rejection["code"], &number) == nil && number != nil && *number >= -2147483648 && *number <= 2147483647 {
				n := int(*number)
				code = &n
				// These exact installed-native queue lookup errors prove that
				// metadata import is needed before a first submission. Generic
				// method/params rejection is not such evidence. Never retain or
				// expose the private native message itself.
				var message string
				if n == -32600 && pending.method == "thread/queue/list" && pending.target != "" && json.Unmarshal(rejection["message"], &message) == nil &&
					(message == "thread not found" || message == "thread not found: "+pending.target) {
					reason = "queue_target_not_found"
				}
			}
		}
		pending.reply <- metadataReply{result: envelope["result"], failed: hasError, code: code, reason: reason}
		c.readMu.Unlock()
	}
}

func (c *Client) callOwner(ctx context.Context, id uint64, method string, params any, result any, assertions ...func() error) (err error) {
	if !c.ownerTransport {
		return ErrProtocol
	}
	retainedGate := false
	select {
	case c.gate <- struct{}{}:
	case <-ctx.Done():
		return ErrUnavailable
	}
	defer func() {
		if !retainedGate {
			<-c.gate
		}
	}()
	// This private allowlist cannot be widened by an HTTP caller. The typed
	// message path may resume its exact unloaded target without policy overrides.
	// Effectful operations require a fresh grant assertion at native dispatch.
	if method == "mcpServer/tool/call" && !validWorkerBindingParams(params) {
		return ErrProtocol
	}
	// Only private typed checkpoint requests can use the extra managed-worker
	// operations. A global owner socket retains its existing narrow allowlist.
	managed := false
	switch p := params.(type) {
	case managedSourceGoal:
		if method != "thread/goal/set" || !validSourceGoal(p) {
			return ErrProtocol
		}
		managed = true
		params = map[string]any{"threadId": p.Thread, "objective": p.Objective, "tokenBudget": p.Budget, "status": "paused", "origin": "user"}
	case managedCheckpointResume:
		if method != "thread/resume" || !validCheckpointResume(p) {
			return ErrProtocol
		}
		managed = true
		params = map[string]any{"threadId": p.Thread, "path": p.Path, "cwd": p.Cwd, "excludeTurns": true}
	case managedCheckpointGoal:
		if method != "thread/goal/set" || !validCheckpointGoal(p) {
			return ErrProtocol
		}
		managed = true
		params = map[string]any{"threadId": p.Thread, "objective": p.Objective, "tokenBudget": p.Budget, "status": "paused", "origin": "automatic"}
	case managedPauseParams:
		if method != "thread/goal/set" || !safeText(p.Thread, 192) {
			return ErrProtocol
		}
		managed = true
		params = map[string]any{"threadId": p.Thread, "status": "paused", "origin": "automatic"}
	case managedInterruptParams:
		if method != "turn/interrupt" || !safeText(p.Thread, 192) || !safeText(p.Turn, 192) {
			return ErrProtocol
		}
		managed = true
		params = map[string]any{"threadId": p.Thread, "turnId": p.Turn}
	}
	if managed && (c.managedCheck == nil || c.managedCheck() != nil || len(assertions) != 1 || assertions[0] == nil) {
		return ErrProtocol
	}
	if method == "thread/resume" && !managed && !validMessageResumeParams(params) {
		return ErrProtocol
	}
	if method == "turn/interrupt" && !managed {
		return ErrProtocol
	}
	if method == "thread/goal/set" && !managed && !validGoalResumeParams(params) {
		return ErrProtocol
	}
	if method != "mcpServer/tool/call" && method != "thread/start" && method != "initialize" && method != "thread/list" && method != "thread/read" && method != "thread/items/list" && method != "thread/loaded/list" && method != "thread/goal/get" && method != "thread/backgroundTerminals/list" && method != "thread/goal/set" && method != "thread/turns/list" && method != "turn/steer" && !(method == "turn/interrupt" && managed) && method != "thread/resume" && method != "thread/queue/add" && method != "thread/queue/list" && method != "thread/queue/start" {
		return ErrProtocol
	}
	if len(assertions) > 1 || len(assertions) == 1 && assertions[0] == nil || (method == "mcpServer/tool/call" || method == "thread/loaded/list" || method == "thread/goal/get" || method == "thread/backgroundTerminals/list" || method == "thread/goal/set" || method == "thread/turns/list" || method == "turn/steer" || method == "thread/items/list" || method == "thread/start" || method == "thread/resume" || method == "thread/queue/add" || method == "thread/queue/list" || method == "thread/queue/start") && (len(assertions) != 1 || assertions[0] == nil) {
		return ErrProtocol
	}
	if ctx.Err() != nil || c.current() != nil {
		c.Close()
		return ErrUnavailable
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	pending := &metadataRead{id: id, method: method, reply: make(chan metadataReply, 1)}
	if fields, ok := params.(map[string]any); ok {
		pending.target, _ = fields["threadId"].(string)
	}
	c.readMu.Lock()
	if c.readErr != nil || c.closed.Load() {
		c.readMu.Unlock()
		return ErrUnavailable
	}
	c.pending = pending
	c.readMu.Unlock()
	writeCompleted := false
	defer func() {
		var rejection *NativeRPCError
		failed := err != nil && !errors.As(err, &rejection)
		// A human question can legitimately outlive this HTTP/RPC budget. Keep
		// only this already-sent resume and its exact connection alive. The gate
		// remains occupied until its original reply or connection loss, so no RPC
		// can reuse its ID or overwrite correlation. This never resumes/sends again.
		if failed && writeCompleted && (method == "thread/resume" || method == "thread/queue/start") && ctx.Err() != nil && c.current() == nil && c.reviews.pendingFor(pending.target) {
			retainedGate = true
			go func() {
				select {
				case reply := <-pending.reply:
					if reply.err == nil && !reply.failed {
						if method == "thread/queue/start" {
							var started struct {
								Turn struct {
									ID string `json:"id"`
								} `json:"turn"`
							}
							if json.Unmarshal(reply.result, &started) != nil || !safeText(started.Turn.ID, 192) {
								c.Close()
							}
							break
						}
						var resumed struct {
							Thread Thread `json:"thread"`
						}
						if json.Unmarshal(reply.result, &resumed) != nil || resumed.Thread.ID != pending.target || !c.reviews.matchesTracked(resumed.Thread) {
							c.Close()
						}
					}
				case <-c.readerDone:
				}
				<-c.gate
			}()
			return
		}
		c.readMu.Lock()
		if c.pending == pending {
			c.pending = nil
		}
		c.readMu.Unlock()
		if failed {
			c.Close()
		}
	}()

	// A native approval response must be able to write while this RPC awaits
	// that decision. Serialize frames, not the entire request/reply lifetime.
	c.writeMu.Lock()
	c.conn.SetWriteDeadline(deadline)
	writeErr := error(nil)
	if ctx.Err() != nil || managed && c.managedCheck() != nil || len(assertions) == 1 && assertions[0]() != nil {
		writeErr = ErrUnavailable
	} else {
		writeErr = c.conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params})
	}
	c.writeMu.Unlock()
	if writeErr != nil {
		return ErrUnavailable
	}
	writeCompleted = true
	select {
	case reply := <-pending.reply:
		if reply.err != nil {
			return reply.err
		}
		if reply.failed {
			if reply.code != nil {
				return &NativeRPCError{Code: *reply.code, Reason: reply.reason}
			}
			return ErrUnavailable
		} // No private native error text.
		if bytes.Equal(bytes.TrimSpace(reply.result), []byte("null")) || json.Unmarshal(reply.result, result) != nil {
			return ErrProtocol
		}
		if ctx.Err() != nil || c.current() != nil {
			return ErrUnavailable
		}
		return nil
	case <-ctx.Done():
		return ErrUnavailable
	}
}
