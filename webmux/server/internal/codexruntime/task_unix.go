//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

var ErrTaskUnavailable = errors.New("native task evidence unavailable")

// TaskGoal is projected from thread/goal/get, independently of terminal logging.
// The native API has no goal ID: threadId and createdAt are its incarnation
// anchors. The objective digest detects changed scope; prose similarity is never
// used to merge tasks. Objective stays inside the trusted adapter, not JSON.
type TaskGoal struct {
	ThreadID        string `json:"thread_id"`
	CreatedAt       int64  `json:"created_at"`
	Status          string `json:"status"`
	ObjectiveSHA256 string `json:"objective_sha256"`
	Objective       string `json:"-"`
	TokensUsed      int64  `json:"tokens_used"`
	TimeUsedSeconds int64  `json:"time_used_seconds"`
	TokenBudget     *int64 `json:"token_budget,omitempty"`
}

type TaskTurn struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	StartedAt   *int64 `json:"started_at,omitempty"`
	CompletedAt *int64 `json:"completed_at,omitempty"`
	DurationMS  *int64 `json:"duration_ms,omitempty"`
}

type TaskSnapshot struct {
	Background     TaskBackground `json:"managed_background_terminals"`
	Thread         Thread         `json:"-"`
	ThreadID       string         `json:"thread_id"`
	TaskID         string         `json:"task_id"`
	Revision       string         `json:"revision"`
	NativeInstance string         `json:"native_instance"`
	Kind           string         `json:"kind"`
	Status         string         `json:"status"`
	NativeStatus   string         `json:"native_status"`
	Goal           *TaskGoal      `json:"goal,omitempty"`
	Turn           *TaskTurn      `json:"turn,omitempty"`
	ObservedAt     time.Time      `json:"observed_at"`
}

func taskDigest(value any) string {
	raw, _ := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (c *Client) taskGoal(ctx context.Context, id string, assert func() error) (*TaskGoal, error) {
	var raw json.RawMessage
	if err := c.call(ctx, 13, "thread/goal/get", map[string]any{"threadId": id}, &raw, assert); err != nil {
		return nil, err
	}
	if !uniqueJSON(raw) || !canonicalTranscriptFields(raw, "goal") {
		return nil, ErrProtocol
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) != nil || envelope == nil {
		return nil, ErrProtocol
	}
	value, exists := envelope["goal"]
	// The installed 0.174.0 schema marks goal optional/nullable. Empty success is
	// an observed absence; a native error is never interpreted as no goal.
	if !exists || string(value) == "null" {
		return nil, nil
	}
	if !canonicalTranscriptFields(value, "threadId", "createdAt", "objective", "status", "tokensUsed", "timeUsedSeconds", "tokenBudget") {
		return nil, ErrProtocol
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(value, &fields) != nil {
		return nil, ErrProtocol
	}
	for _, k := range []string{"threadId", "createdAt", "objective", "status", "tokensUsed", "timeUsedSeconds"} {
		if fields[k] == nil || string(fields[k]) == "null" {
			return nil, ErrProtocol
		}
	}
	var wire struct {
		ThreadID        string `json:"threadId"`
		CreatedAt       int64  `json:"createdAt"`
		Objective       string `json:"objective"`
		Status          string `json:"status"`
		TokensUsed      int64  `json:"tokensUsed"`
		TimeUsedSeconds int64  `json:"timeUsedSeconds"`
		TokenBudget     *int64 `json:"tokenBudget"`
	}
	if json.Unmarshal(value, &wire) != nil || wire.ThreadID != id || wire.CreatedAt <= 0 || strings.TrimSpace(wire.Objective) == "" || !utf8.ValidString(wire.Objective) || len(wire.Objective) > 256*1024 || wire.TokensUsed < 0 || wire.TimeUsedSeconds < 0 || wire.TokenBudget != nil && *wire.TokenBudget < 0 {
		return nil, ErrProtocol
	}
	switch wire.Status {
	case "active", "paused", "blocked", "usageLimited", "budgetLimited", "complete":
	default:
		return nil, ErrProtocol
	}
	sum := sha256.Sum256([]byte(wire.Objective))
	return &TaskGoal{ThreadID: id, CreatedAt: wire.CreatedAt, Status: wire.Status, Objective: wire.Objective, ObjectiveSHA256: hex.EncodeToString(sum[:]), TokensUsed: wire.TokensUsed, TimeUsedSeconds: wire.TimeUsedSeconds, TokenBudget: wire.TokenBudget}, nil
}

func (c *Client) taskTurn(ctx context.Context, id string, assert func() error) (*TaskTurn, error) {
	var raw json.RawMessage
	if err := c.call(ctx, 14, "thread/turns/list", map[string]any{"threadId": id, "limit": 1, "sortDirection": "desc", "itemsView": "summary"}, &raw, assert); err != nil {
		return nil, err
	}
	if !uniqueJSON(raw) || !canonicalTranscriptFields(raw, "data") {
		return nil, ErrProtocol
	}
	var envelope struct {
		Data []json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &envelope) != nil || envelope.Data == nil || len(envelope.Data) > 1 {
		return nil, ErrProtocol
	}
	if len(envelope.Data) == 0 {
		return nil, nil
	}
	row := envelope.Data[0]
	if !canonicalTranscriptFields(row, "id", "status", "startedAt", "completedAt", "durationMs") {
		return nil, ErrProtocol
	}
	var value struct {
		ID          string `json:"id"`
		Status      string `json:"status"`
		StartedAt   *int64 `json:"startedAt"`
		CompletedAt *int64 `json:"completedAt"`
		DurationMS  *int64 `json:"durationMs"`
	}
	if json.Unmarshal(row, &value) != nil || !safeText(value.ID, 192) {
		return nil, ErrProtocol
	}
	for _, p := range []*int64{value.StartedAt, value.CompletedAt, value.DurationMS} {
		if p != nil && *p < 0 {
			return nil, ErrProtocol
		}
	}
	if value.StartedAt != nil && value.CompletedAt != nil && *value.CompletedAt < *value.StartedAt {
		return nil, ErrProtocol
	}
	switch value.Status {
	case "inProgress", "completed", "interrupted", "failed":
	default:
		return nil, ErrProtocol
	}
	return &TaskTurn{ID: value.ID, Status: value.Status, StartedAt: value.StartedAt, CompletedAt: value.CompletedAt, DurationMS: value.DurationMS}, nil
}

func sameTaskGoal(a, b *TaskGoal) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.ThreadID == b.ThreadID && a.CreatedAt == b.CreatedAt && a.ObjectiveSHA256 == b.ObjectiveSHA256 && a.Status == b.Status
}

// Task reads an explicitly enrolled, privacy-filtered loaded conversation. It
// never launches, resumes, attaches, enables recording or reads native journals.
func (c *AuthorizedCatalog) Task(ctx context.Context, owner string, expected Thread, assert func() error) (TaskSnapshot, error) {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	before, revision, err := c.ReadThread(ctx, owner, expected.ID, assert)
	if err != nil || !sameMessageTarget(before, expected) {
		return TaskSnapshot{}, ErrNotAuthorized
	}
	if before.ObservedStatus() != "active" && before.ObservedStatus() != "idle" {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	guard := func() error {
		current, e := c.Check(owner, assert)
		if e != nil || current != revision {
			return ErrNotAuthorized
		}
		return nil
	}
	goal, err := c.client.taskGoal(ctx, before.ID, guard)
	if err != nil {
		return TaskSnapshot{}, err
	}
	turn, err := c.client.taskTurn(ctx, before.ID, guard)
	if err != nil {
		return TaskSnapshot{}, err
	}
	background := c.client.taskBackground(ctx, before.ID, guard)
	afterGoal, err := c.client.taskGoal(ctx, before.ID, guard)
	if err != nil || !sameTaskGoal(goal, afterGoal) {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	after, afterRevision, err := c.ReadThread(ctx, owner, expected.ID, assert)
	if err != nil || afterRevision != revision || !sameMessageTarget(before, after) || guard() != nil {
		return TaskSnapshot{}, ErrNotAuthorized
	}
	if after.ObservedStatus() != "active" && after.ObservedStatus() != "idle" {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	instance, err := c.taskInstance(before)
	if err != nil {
		return TaskSnapshot{}, err
	}

	snapshot := TaskSnapshot{Background: background, Thread: after, ThreadID: before.ID, NativeInstance: instance, Goal: goal, Turn: turn, NativeStatus: after.ObservedStatus(), ObservedAt: time.Now().UTC()}
	if goal != nil {
		snapshot.Kind = "goal"
		snapshot.TaskID = fmt.Sprintf("goal:%d", goal.CreatedAt)
		snapshot.Status = goal.Status
		snapshot.Revision = taskDigest([]any{before.ID, snapshot.TaskID, goal.ObjectiveSHA256})
	} else if turn != nil {
		snapshot.Kind = "turn"
		snapshot.TaskID = turn.ID
		snapshot.Status = turn.Status
		snapshot.Revision = taskDigest([]any{before.ID, "turn", turn.ID})
	} else {
		return TaskSnapshot{}, ErrTaskUnavailable
	}
	return snapshot, nil
}

// CanSteer guides an already running turn. A blocked persistent goal can have
// a new owner turn in progress; guiding that turn does not resume the goal.
// This is task state only: owner/native message policy is checked separately.
// Codex's expectedTurnId is still the final atomic precondition at dispatch.
func (t TaskSnapshot) CanSteer() bool {
	return t.NativeStatus == "active" && t.Turn != nil && t.Turn.Status == "inProgress" && (t.Goal == nil || t.Goal.Status == "active" || t.Goal.Status == "blocked")
}

// CompletedGoal requires positive native completion and quiescence. A stopped
// CLI, an idle thread with an active/blocked goal, or an in-flight final turn
// is insufficient. This describes native task state, not OS resource isolation.
func (t TaskSnapshot) CompletedGoal() bool {
	if t.Kind != "goal" || t.Goal == nil || t.Goal.Status != "complete" || t.NativeStatus != "idle" || t.Turn == nil {
		return false
	}
	return t.Turn.Status == "completed" || t.Turn.Status == "failed" || t.Turn.Status == "interrupted"
}

type TaskSteeringReceipt struct {
	Outcome         string `json:"outcome"`
	TurnID          string `json:"turn_id,omitempty"`
	ClientMessageID string `json:"client_message_id"`
	InputSHA256     string `json:"input_sha256"`
	NativeCode      *int   `json:"native_code,omitempty"`
}

// SteerTask is one attempt, never a queue or a turn start. The caller must own a
// durable dispatch permit and separately enforce its native message policy.
// A native ACK means accepted input, not execution or task completion.
func (c *AuthorizedCatalog) SteerTask(ctx context.Context, owner string, expected TaskSnapshot, clientID, text string, assert func() error) (TaskSteeringReceipt, error) {
	result := TaskSteeringReceipt{Outcome: "not_attempted", ClientMessageID: clientID}
	if expected.ThreadID != expected.Thread.ID || !c.client.ownerTransport || !safeText(clientID, 192) || !utf8.ValidString(text) || len(text) > 16000 || strings.TrimSpace(text) == "" || !expected.CanSteer() {
		return result, ErrNotDispatched
	}
	sum := sha256.Sum256([]byte(text))
	result.InputSHA256 = hex.EncodeToString(sum[:])
	fresh, err := c.Task(ctx, owner, expected.Thread, assert)
	if err != nil || !fresh.CanSteer() || fresh.Status != expected.Status || fresh.TaskID != expected.TaskID || fresh.Revision != expected.Revision || fresh.NativeInstance != expected.NativeInstance || fresh.Turn.ID != expected.Turn.ID {
		return result, ErrNotDispatched
	}
	if err := c.client.reviews.track(fresh.Thread); err != nil {
		// Keep any late native approval bound to its original target. Do not
		// evict an unresolved registration merely to make room for this input.
		c.client.Close()
		return result, ErrNotDispatched
	}
	revision, err := c.Check(owner, assert)
	if err != nil {
		return result, ErrNotDispatched
	}
	dispatched := false
	guard := func() error {
		current, e := c.Check(owner, assert)
		if e != nil || current != revision {
			return ErrNotDispatched
		}
		dispatched = true
		return nil
	}
	var reply struct {
		TurnID string `json:"turnId"`
	}
	err = c.client.call(ctx, 15, "turn/steer", map[string]any{"threadId": expected.ThreadID, "expectedTurnId": expected.Turn.ID, "clientUserMessageId": clientID, "input": []any{map[string]any{"type": "text", "text": text, "text_elements": []any{}}}}, &reply, guard)
	if err != nil {
		if !dispatched {
			return result, ErrNotDispatched
		}
		result.Outcome = "unknown"
		var rejected *NativeRPCError
		if errors.As(err, &rejected) {
			result.Outcome = "native_rejected"
			n := rejected.Code
			result.NativeCode = &n
		}
		return result, err
	}
	if reply.TurnID != expected.Turn.ID {
		return TaskSteeringReceipt{Outcome: "unknown", ClientMessageID: clientID, InputSHA256: result.InputSHA256}, ErrProtocol
	}
	result.Outcome = "acknowledged"
	result.TurnID = reply.TurnID
	return result, nil
}

// TaskReceiptPage is a bounded native readback. Unknown means only that this
// page supplied no exact evidence; it never grants permission to resend input.
type TaskReceiptPage struct {
	Receipt         TaskSteeringReceipt `json:"receipt"`
	NativeMessageID string              `json:"native_message_id,omitempty"`
	NextCursor      *string             `json:"next_cursor,omitempty"`
}

func (c *AuthorizedCatalog) SteeringReceipt(ctx context.Context, owner string, expected TaskSnapshot, clientID, inputDigest, cursor string, assert func() error) (TaskReceiptPage, error) {
	page := TaskReceiptPage{Receipt: TaskSteeringReceipt{Outcome: "unknown", ClientMessageID: clientID, InputSHA256: inputDigest}}
	sum, e := hex.DecodeString(inputDigest)
	if e != nil || len(sum) != 32 || strings.ToLower(inputDigest) != inputDigest || !safeText(clientID, 192) || expected.Turn == nil || !safeText(expected.Turn.ID, 192) || cursor != "" && !safeText(cursor, 512) {
		return page, ErrProtocol
	}
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	before, revision, err := c.ReadThread(ctx, owner, expected.Thread.ID, assert)
	if err != nil || !sameMessageTarget(before, expected.Thread) {
		return page, ErrNotAuthorized
	}
	guard := func() error {
		current, e := c.Check(owner, assert)
		if e != nil || current != revision {
			return ErrNotAuthorized
		}
		return nil
	}
	params := map[string]any{"threadId": expected.Thread.ID, "limit": 20, "sortDirection": "desc"}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var result struct {
		Data       []json.RawMessage `json:"data"`
		NextCursor *string           `json:"nextCursor"`
	}
	if err = c.client.call(ctx, 16, "thread/items/list", params, &result, guard); err != nil {
		return page, err
	}
	if result.Data == nil || len(result.Data) > 20 || result.NextCursor != nil && (!safeText(*result.NextCursor, 512) || *result.NextCursor == cursor) {
		return page, ErrProtocol
	}
	for _, raw := range result.Data {
		projected, include, e := projectTranscriptItem(raw)
		if e != nil {
			return page, e
		}
		if !include || projected.Type != "userMessage" || projected.ClientMessageID != clientID {
			continue
		}
		var row struct {
			TurnID string `json:"turnId"`
			Item   struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"item"`
		}
		if json.Unmarshal(raw, &row) != nil || len(row.Item.Content) != 1 || row.Item.Content[0].Type != "text" || !utf8.ValidString(row.Item.Content[0].Text) {
			return page, ErrProtocol
		}
		digest := sha256.Sum256([]byte(row.Item.Content[0].Text))
		if hex.EncodeToString(digest[:]) != inputDigest || row.TurnID != expected.Turn.ID || page.NativeMessageID != "" {
			return page, ErrProtocol
		}
		page.Receipt.Outcome = "acknowledged"
		page.Receipt.TurnID = row.TurnID
		page.NativeMessageID = projected.ID
	}
	after, afterRevision, err := c.ReadThread(ctx, owner, expected.Thread.ID, assert)
	if err != nil || afterRevision != revision || !sameMessageTarget(before, after) || guard() != nil {
		return TaskReceiptPage{}, ErrNotAuthorized
	}
	page.NextCursor = result.NextCursor
	return page, nil
}

type LoadedSnapshot struct {
	Data                []Thread
	Partial             bool
	ObservedAtMS        int64
	ReservationRevision string
}

// Loaded returns one bounded page of currently loaded, authorized conversations.
// The reviewer needs live work, not repeated scans of historical catalogs.
// IDs are candidates only: every row gets a fresh native read and privacy check.
func (c *AuthorizedCatalog) Loaded(ctx context.Context, owner string, assert func() error) (LoadedSnapshot, error) {
	out := LoadedSnapshot{Data: []Thread{}}
	if err := c.authorize(owner, assert); err != nil {
		return out, err
	}
	before, err := c.snapshot()
	if err != nil {
		return out, err
	}
	guard := func() error {
		current, e := c.Check(owner, assert)
		if e != nil || current != before.fingerprint {
			return ErrNotAuthorized
		}
		return nil
	}
	var result struct {
		Data       []string `json:"data"`
		NextCursor *string  `json:"nextCursor"`
	}
	if err = c.client.call(ctx, 17, "thread/loaded/list", map[string]any{"limit": 32}, &result, guard); err != nil {
		return out, err
	}
	if result.Data == nil || len(result.Data) > 32 || result.NextCursor != nil && !safeText(*result.NextCursor, 512) {
		return out, ErrProtocol
	}
	out.Partial = result.NextCursor != nil
	seen := map[string]bool{}
	for _, id := range result.Data {
		if !safeText(id, 192) || seen[id] {
			return LoadedSnapshot{}, ErrProtocol
		}
		seen[id] = true
		thread, e := c.client.ReadThread(ctx, id, guard)
		if e != nil {
			return LoadedSnapshot{}, e
		}
		hidden, e := c.excluded(thread, before)
		if e != nil {
			out.Partial = true
			continue
		}
		if hidden {
			continue
		}
		if thread.ObservedStatus() != "active" && thread.ObservedStatus() != "idle" {
			out.Partial = true
		}
		out.Data = append(out.Data, thread)
	}
	if err = c.finish(owner, assert, before); err != nil {
		return LoadedSnapshot{}, err
	}
	out.ReservationRevision = before.fingerprint
	out.ObservedAtMS = time.Now().UnixMilli()
	return out, nil
}

func (c *AuthorizedCatalog) taskInstance(thread Thread) (string, error) {
	stat, ok := c.client.endpointInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return "", ErrTaskUnavailable
	}
	return taskDigest([]any{c.client.realEndpoint, stat.Dev, stat.Ino, c.client.endpointInfo.ModTime().UnixNano(), thread.ID, thread.CreatedAt}), nil
}

// ReceiptContext never loads a thread or reads a current goal. It can qualify
// retained input readback after the original job ended or unloaded itself.
func (c *AuthorizedCatalog) ReceiptContext(ctx context.Context, owner string, expected Thread, assert func() error) (TaskSnapshot, error) {
	thread, _, err := c.ReadThread(ctx, owner, expected.ID, assert)
	if err != nil || !sameMessageTarget(thread, expected) {
		return TaskSnapshot{}, ErrNotAuthorized
	}
	instance, err := c.taskInstance(thread)
	if err != nil {
		return TaskSnapshot{}, err
	}
	return TaskSnapshot{Thread: thread, ThreadID: thread.ID, NativeInstance: instance, NativeStatus: thread.ObservedStatus(), ObservedAt: time.Now().UTC()}, nil
}

// CompletedManagedWork additionally requires a fresh, complete managed-terminal
// inventory. This is still not an execution fence for detached or remote work.
func (t TaskSnapshot) CompletedManagedWork() bool {
	return t.CompletedGoal() && t.Background.Empty() && !t.Background.ObservedAt.IsZero() && !t.ObservedAt.Before(t.Background.ObservedAt) && t.ObservedAt.Sub(t.Background.ObservedAt) <= 5*time.Second
}
