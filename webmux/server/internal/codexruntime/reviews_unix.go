//go:build unix

package codexruntime

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	ErrReviewUnavailable = errors.New("native_review_unavailable")
	ErrReviewUnsupported = errors.New("native_review_requires_native_client")
	ErrReviewConflict    = errors.New("native_review_original_response_changed")
	ErrReviewResolved    = errors.New("native_review_already_resolved")
)

const maxNativeReviews = 64
const maxNativeReviewParams = 64 * 1024

// NativeReview is an owner-visible native request, not a grant or an operation
// receipt. Resolved means the request ended; it does not establish that this
// client's decision was accepted or that the requested effects occurred.
type NativeReview struct {
	ID                string          `json:"id"`
	ThreadID          string          `json:"threadId"`
	Method            string          `json:"method"`
	Params            json.RawMessage `json:"params"`
	TerminalOnly      bool            `json:"terminalOnly"`
	ResponseAttempted bool            `json:"responseAttempted"`
	ResponseSubmitted bool            `json:"responseSubmitted"`
	NativeResolved    bool            `json:"nativeRequestResolved"`
	target            Thread
	nativeID          json.RawMessage
	requestDigest     [32]byte
	responseDigest    [32]byte
}

// nativeReviews lives exactly as long as its native connection. A consumed but
// unresolved entry is never evicted or made writable again. At capacity the
// caller must retire the connection, not reconstruct response authority.
type nativeReviews struct {
	mu       sync.Mutex
	targets  map[string]Thread
	attached map[string]bool
	byID     map[string]*NativeReview
	native   map[string]string
	order    []string
}

func reviewObject(raw json.RawMessage) (map[string]any, bool) {
	if len(raw) == 0 || len(raw) > maxNativeReviewParams || !uniqueJSON(raw) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v map[string]any
	if d.Decode(&v) != nil || v == nil {
		return nil, false
	}
	return v, true
}

func reviewID(raw json.RawMessage) (string, json.RawMessage, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 1024 || !json.Valid(raw) || !validUnicode(raw) {
		return "", nil, false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if !safeText(s, 192) {
			return "", nil, false
		}
		canonical, _ := json.Marshal(s)
		return "s:" + s, canonical, true
	}
	n, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || n < -9007199254740991 || n > 9007199254740991 {
		return "", nil, false
	}
	canonical := json.RawMessage(strconv.FormatInt(n, 10))
	return "n:" + string(canonical), canonical, true
}

func reviewText(v any, limit int, nonempty bool) bool {
	s, ok := v.(string)
	return ok && utf8.ValidString(s) && len(utf16.Encode([]rune(s))) <= limit && (!nonempty || strings.TrimSpace(s) != "")
}

func reviewQuestions(p map[string]any) ([]any, bool) {
	questions, ok := p["questions"].([]any)
	if !ok || len(questions) < 1 || len(questions) > 10 {
		return nil, false
	}
	ids := map[string]bool{}
	for _, value := range questions {
		q, ok := value.(map[string]any)
		if !ok || !reviewText(q["id"], 200, true) || !reviewText(q["header"], 200, false) || !reviewText(q["question"], 10000, true) {
			return nil, false
		}
		id := q["id"].(string)
		if ids[id] {
			return nil, false
		}
		ids[id] = true
		for _, key := range []string{"isOther", "isSecret"} {
			if v, exists := q[key]; exists {
				if _, ok := v.(bool); !ok {
					return nil, false
				}
			}
		}
		if value := q["options"]; value != nil {
			options, ok := value.([]any)
			if !ok || len(options) > 30 {
				return nil, false
			}
			for _, value := range options {
				o, ok := value.(map[string]any)
				if !ok || !reviewText(o["label"], 1000, true) || !reviewText(o["description"], 10000, false) {
					return nil, false
				}
			}
		}
	}
	return questions, true
}

func supportedReview(method string, p map[string]any) bool {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return true
	case "item/permissions/requestApproval":
		_, ok := p["permissions"].(map[string]any)
		return ok
	case "item/tool/requestUserInput":
		_, ok := reviewQuestions(p)
		return ok
	}
	return false
}

func validateReviewResult(q NativeReview, raw json.RawMessage) (json.RawMessage, error) {
	p, ok := reviewObject(q.Params)
	v, valid := reviewObject(raw)
	if !ok || !valid || q.TerminalOnly || !supportedReview(q.Method, p) {
		return nil, ErrReviewUnsupported
	}
	switch q.Method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		decision, ok := v["decision"].(string)
		if !ok || len(v) != 1 || decision != "accept" && decision != "decline" && decision != "cancel" {
			return nil, ErrReviewUnsupported
		}
		if choices, ok := p["availableDecisions"].([]any); ok {
			found := false
			for _, choice := range choices {
				found = found || choice == decision
			}
			if !found {
				return nil, ErrReviewUnsupported
			}
		}
	case "item/tool/requestUserInput":
		questions, _ := reviewQuestions(p)
		answers, ok := v["answers"].(map[string]any)
		if !ok || len(v) != 1 || len(answers) != len(questions) {
			return nil, ErrReviewUnsupported
		}
		for _, value := range questions {
			question := value.(map[string]any)
			answer, ok := answers[question["id"].(string)].(map[string]any)
			if !ok || len(answer) != 1 {
				return nil, ErrReviewUnsupported
			}
			texts, ok := answer["answers"].([]any)
			if !ok || len(texts) != 1 || !reviewText(texts[0], 10000, true) {
				return nil, ErrReviewUnsupported
			}
		}
	case "item/permissions/requestApproval":
		permissions, ok := v["permissions"].(map[string]any)
		if !ok || len(v) != 2 || v["scope"] != "turn" {
			return nil, ErrReviewUnsupported
		}
		requested := p["permissions"].(map[string]any)
		for key, value := range permissions {
			if key != "network" && key != "fileSystem" || !reflect.DeepEqual(value, requested[key]) {
				return nil, ErrReviewUnsupported
			}
		}
	}
	canonical, _ := json.Marshal(v)
	return canonical, nil
}

func (r *nativeReviews) track(target Thread) error {
	if !validThread(target) || target.Ephemeral {
		return ErrNotAuthorized
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.targets == nil {
		r.targets = map[string]Thread{}
		r.attached = map[string]bool{}
		r.byID = map[string]*NativeReview{}
		r.native = map[string]string{}
	}
	if old, exists := r.targets[target.ID]; exists && !sameMessageTarget(old, target) {
		return ErrReviewConflict
	}
	if len(r.targets) >= maxNativeReviews && r.targets[target.ID].ID == "" {
		return ErrReviewUnavailable
	}
	r.targets[target.ID] = target
	return nil
}

func (r *nativeReviews) attachedTo(thread string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.attached[thread]
}

func (r *nativeReviews) markAttached(thread string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.targets[thread]; ok {
		r.attached[thread] = true
	}
}

func copyReview(q *NativeReview) NativeReview {
	v := *q
	v.Params = append(json.RawMessage{}, q.Params...)
	v.nativeID = append(json.RawMessage{}, q.nativeID...)
	return v
}

func (r *nativeReviews) register(id json.RawMessage, method string, params json.RawMessage) (NativeReview, error) {
	key, canonicalID, validID := reviewID(id)
	p, valid := reviewObject(params)
	thread, ok := p["threadId"].(string)
	if !validID || !valid || !ok || !safeText(thread, 200) || !safeText(method, 128) {
		return NativeReview{}, ErrReviewUnsupported
	}
	canonical, _ := json.Marshal(p)
	digest := sha256.Sum256(append([]byte(method+"\x00"), canonical...))
	r.mu.Lock()
	defer r.mu.Unlock()
	target, tracked := r.targets[thread]
	if !tracked {
		return NativeReview{}, ErrNotAuthorized
	}
	if oldID, exists := r.native[key]; exists {
		old := r.byID[oldID]
		if old == nil {
			return NativeReview{}, ErrReviewConflict
		}
		if !old.NativeResolved {
			if old.requestDigest != digest || old.ThreadID != thread {
				return NativeReview{}, ErrReviewConflict
			}
			return copyReview(old), nil
		}
	}
	// Only an actual native resolution permits collecting an old registration.
	// A later native request gets a new random opaque ID even if the daemon
	// reuses its numeric/string ID. Old response drafts can never address it.
	if len(r.byID) >= maxNativeReviews {
		kept := r.order[:0]
		for _, oldID := range r.order {
			old := r.byID[oldID]
			if old.NativeResolved {
				oldKey, _, _ := reviewID(old.nativeID)
				if r.native[oldKey] == oldID {
					delete(r.native, oldKey)
				}
				delete(r.byID, oldID)
			} else {
				kept = append(kept, oldID)
			}
		}
		r.order = kept
	}
	if len(r.byID) >= maxNativeReviews {
		return NativeReview{}, ErrReviewUnavailable
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return NativeReview{}, ErrReviewUnavailable
	}
	supported := supportedReview(method, p)
	visible := canonical
	if !supported {
		// Unknown native schemas can carry host-only authentication material.
		// Preserve their original digest/ID, but expose no unreviewed fields.
		visible, _ = json.Marshal(map[string]any{"threadId": thread})
	}
	q := &NativeReview{ID: hex.EncodeToString(random[:]), ThreadID: thread, Method: method,
		Params: visible, TerminalOnly: !supported, target: target,
		nativeID: canonicalID, requestDigest: digest}
	if r.byID[q.ID] != nil {
		return NativeReview{}, ErrReviewUnavailable
	}
	r.byID[q.ID] = q
	r.native[key] = q.ID
	r.order = append(r.order, q.ID)
	return copyReview(q), nil
}

func (r *nativeReviews) resolve(id json.RawMessage, thread string) {
	key, _, ok := reviewID(id)
	if !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if q := r.byID[r.native[key]]; q != nil && (thread == "" || q.ThreadID == thread) {
		q.NativeResolved = true
	}
}

func (r *nativeReviews) get(id string) (NativeReview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if q := r.byID[id]; q != nil {
		return copyReview(q), nil
	}
	return NativeReview{}, ErrReviewUnavailable
}

func (r *nativeReviews) submitted(original NativeReview) NativeReview {
	r.mu.Lock()
	defer r.mu.Unlock()
	q := r.byID[original.ID]
	if q == nil {
		// Native resolution and bounded collection may race the completed
		// socket write. Report its submission without reviving authority.
		original.ResponseSubmitted = true
		return original
	}
	q.ResponseSubmitted = true
	return copyReview(q)
}

func (r *nativeReviews) snapshot(thread string) []NativeReview {
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := []NativeReview{}
	for _, id := range r.order {
		if q := r.byID[id]; q.ThreadID == thread {
			rows = append(rows, copyReview(q))
		}
	}
	return rows
}

// consume is called only after acquiring the native writer lock and performing
// the final live authorization checks. Once consumed, even a failed socket write
// cannot authorize another result frame for this native request.
func (r *nativeReviews) consume(id string, result json.RawMessage) (NativeReview, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	q := r.byID[id]
	if q == nil {
		return NativeReview{}, false, ErrReviewUnavailable
	}
	canonical, err := validateReviewResult(*q, result)
	if err != nil {
		return copyReview(q), false, err
	}
	digest := sha256.Sum256(canonical)
	if q.ResponseAttempted {
		if q.responseDigest != digest {
			return copyReview(q), false, ErrReviewConflict
		}
		return copyReview(q), false, nil
	}
	if q.NativeResolved {
		return copyReview(q), false, ErrReviewResolved
	}
	q.responseDigest = digest
	q.ResponseAttempted = true
	return copyReview(q), true, nil
}

// pendingFor is connection-local lifetime evidence, never permission to reply.
func (r *nativeReviews) pendingFor(thread string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, q := range r.byID {
		if q.ThreadID == thread && !q.NativeResolved {
			return true
		}
	}
	return false
}

func (r *nativeReviews) matchesTracked(t Thread) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	old, ok := r.targets[t.ID]
	return ok && validThread(t) && !t.Ephemeral && sameMessageTarget(old, t)
}
