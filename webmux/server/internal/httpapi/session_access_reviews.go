package httpapi

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

type commonReviewRateLimit struct{ RetryAfterSeconds int }

func (e *commonReviewRateLimit) Error() string { return "peer_rate_limited" }
func writeReviewRateLimit(w http.ResponseWriter, err error) bool {
	var limit *commonReviewRateLimit
	if !errors.As(err, &limit) {
		return false
	}
	if limit.RetryAfterSeconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(limit.RetryAfterSeconds))
	}
	writeError(w, 429, "peer_rate_limited")
	return true
}

var errNativeReviewConflict = errors.New("native_review_response_conflict")
var errNativeReviewUnsupported = errors.New("native_review_response_unsupported")
var errNativeReviewResolved = errors.New("native_review_resolved")

// Review registrations are native-connection identities, not short-lived
// catalog selections. Refresh cannot rebind an old reply to a new registration.
type codexNativeReview struct {
	ID                string          `json:"id"`
	ThreadID          string          `json:"threadId"`
	Method            string          `json:"method"`
	Params            json.RawMessage `json:"params"`
	TerminalOnly      bool            `json:"terminalOnly"`
	ResponseAttempted bool            `json:"responseAttempted"`
	ResponseSubmitted bool            `json:"responseSubmitted"`
	NativeResolved    bool            `json:"nativeRequestResolved"`
	Binding           string          `json:"binding"`
}
type codexMessageObservation struct {
	AttachmentOutcome    string `json:"attachmentOutcome,omitempty"`
	AttachmentNativeCode *int   `json:"attachmentNativeCode,omitempty"`
	StartOutcome         string `json:"startOutcome,omitempty"`
	StartNativeCode      *int   `json:"startNativeCode,omitempty"`
	StartedTurnID        string `json:"startedTurnId,omitempty"`
}
type codexObservedQueue interface {
	QueueObserved(context.Context, string, codexNativeThread, string, string, func() error) (codexMessageObservation, error)
}

func (o codexMessageObservation) valid() bool {
	valid := func(v string) bool {
		return v == "" || v == "not_attempted" || v == "acknowledged" || v == "native_rejected" || v == "unknown"
	}
	code := func(v *int) bool { return v == nil || int64(*v) >= -2147483648 && int64(*v) <= 2147483647 }
	return code(o.AttachmentNativeCode) && code(o.StartNativeCode) && valid(o.AttachmentOutcome) && valid(o.StartOutcome) && (o.StartedTurnID == "" || o.StartOutcome == "acknowledged" && protocol.ValidOpaqueID(o.StartedTurnID))
}

type codexReviewCatalog interface {
	PendingReviews(context.Context, string, string, func() error) ([]codexNativeReview, error)
	RespondReview(context.Context, string, string, string, json.RawMessage, func() error) (codexNativeReview, error)
}
type commonReviewPage struct {
	Contract     string              `json:"contract"`
	Runtime      commonRuntime       `json:"runtime"`
	ThreadID     string              `json:"threadId"`
	Reviews      []codexNativeReview `json:"reviews"`
	NextCursor   *string             `json:"next_cursor"`
	ObservedAtMS int64               `json:"observed_at_ms"`
}

func (s *Server) codexReviewBinding(v commonCodexView, g serverGrant, q codexNativeReview) (string, error) {
	return s.nativeSessionHash("cooperating-native-review/v1", v.runtime.AuthorityID, v.runtime.HostID, v.runtime.RuntimeID,
		v.runtime.RuntimeIncarnation, v.runtime.Owner, g, serverCredential(g.TokenEnv, g.Credential), q.ThreadID, q.ID, q.Method, q.Params)
}
func decodeReviewResponse(raw []byte) (string, json.RawMessage, bool) {
	fields, err := protocol.DecodeObject(raw, 128*1024, 2)
	var binding string
	if err != nil || len(fields) != 2 || json.Unmarshal(fields["binding"], &binding) != nil || len(binding) != 64 || fields["result"] == nil {
		return "", nil, false
	}
	return binding, fields["result"], true
}
func (s *Server) commonNativeReviews(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != codexRuntimeID {
		writeError(w, 501, "operation_unsupported")
		return
	}
	thread := r.PathValue("id")
	cursor := r.URL.Query().Get("cursor")
	if !protocol.ValidOpaqueID(thread) || len(r.URL.Query()) > 1 || r.URL.Query().Has("cursor") && (len(r.URL.Query()["cursor"]) != 1 || !protocol.ValidOpaqueID(cursor)) || r.URL.RawQuery != "" && !r.URL.Query().Has("cursor") || r.Method == "POST" && r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_review_query")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	v, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		writeError(w, 503, "native_reviews_unavailable")
		return
	}
	c, ok := v.catalog.(codexReviewCatalog)
	if !ok || !containsCapability(v.runtime.Capabilities, "session.reviews") && r.Method == "GET" || !containsCapability(v.runtime.Capabilities, "session.respond") && r.Method == "POST" {
		writeError(w, 501, "operation_unsupported")
		return
	}
	assert := s.codexAssertion(r, owner, g, v)
	rows, err := c.PendingReviews(ctx, owner, thread, assert)
	if err != nil {
		writeError(w, 503, "native_reviews_unavailable")
		return
	}
	// No native read RPC occurs here: a native question may hold resume pending.
	for i := range rows {
		rows[i].Binding, err = s.codexReviewBinding(v, g, rows[i])
		if err != nil {
			writeError(w, 503, "native_reviews_unavailable")
			return
		}
	}
	if r.Method == "GET" {
		start := 0
		if cursor != "" {
			found := false
			for i, q := range rows {
				if q.ID == cursor {
					start = i + 1
					found = true
					break
				}
			}
			if !found {
				writeError(w, 409, "review_cursor_changed")
				return
			}
		}
		end := start + 8
		if end > len(rows) {
			end = len(rows)
		}
		// Controller/bridge common responses have a 512 KiB ceiling. Bound
		// bytes as well as count, including JSON escaping and envelope overhead.
		for end > start+1 {
			encoded, _ := json.Marshal(rows[start:end])
			if len(encoded) <= 384*1024 {
				break
			}
			end--
		}
		var next *string
		if end < len(rows) {
			id := rows[end-1].ID
			next = &id
		}
		if assert() != nil {
			writeError(w, 403, "session_authority_changed")
			return
		}
		writeJSON(w, 200, commonReviewPage{Contract: protocol.Contract, Runtime: v.runtime, ThreadID: thread, Reviews: rows[start:end], NextCursor: next, ObservedAtMS: time.Now().UnixMilli()})
		return
	}
	id := r.PathValue("review")
	if !protocol.ValidOpaqueID(id) {
		writeError(w, 400, "invalid_review_response")
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128*1024))
	if err != nil {
		writeError(w, 413, "review_response_too_large")
		return
	}
	binding, result, valid := decodeReviewResponse(raw)
	if !valid {
		writeError(w, 400, "invalid_review_response")
		return
	}
	var selected *codexNativeReview
	for i := range rows {
		if rows[i].ID == id {
			selected = &rows[i]
			break
		}
	}
	if selected == nil || !hmac.Equal([]byte(selected.Binding), []byte(binding)) {
		writeError(w, 409, "native_review_identity_changed")
		return
	}
	q, err := c.RespondReview(ctx, owner, thread, id, result, assert)
	if errors.Is(err, errNativeReviewConflict) {
		writeError(w, 409, "native_review_response_conflict")
		return
	}
	if errors.Is(err, errNativeReviewUnsupported) || errors.Is(err, errNativeReviewResolved) {
		writeError(w, 409, "native_review_response_not_submitted")
		return
	}
	// A definitive pre-attempt schema/identity failure sends no native response.
	// Once attempted, every transport failure remains uncertain to this client.
	if err != nil && !q.ResponseAttempted {
		writeError(w, 409, "native_review_response_not_submitted")
		return
	}
	// Publication rechecks current private producers as well as the grant.
	// Losing authority after a socket attempt never publishes captured content
	// and never erases its consumed native registration.
	if _, freshErr := c.PendingReviews(ctx, owner, thread, assert); freshErr != nil || assert() != nil {
		writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "transport_uncertain": true})
		return
	}
	q.Binding = binding
	writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "runtime": v.runtime, "review": q, "transport_uncertain": err != nil})
}

func (s *Server) commonPeerReviews(w http.ResponseWriter, r *http.Request, owner string) {
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonNativeReviews(w, r, owner)
		return
	}
	thread := r.PathValue("id")
	cursor := r.URL.Query().Get("cursor")
	if r.PathValue("runtime") != codexRuntimeID || !protocol.ValidOpaqueID(thread) || len(r.URL.Query()) > 1 || r.URL.RawQuery != "" && (!r.URL.Query().Has("cursor") || len(r.URL.Query()["cursor"]) != 1 || !protocol.ValidOpaqueID(cursor)) || r.Method == "POST" && r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_review_query")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		if writeReviewRateLimit(w, err) {
			return
		}
		writeError(w, 502, "peer_reviews_unavailable")
		return
	}
	capability := "session.reviews"
	if r.Method == "POST" {
		capability = "session.respond"
	}
	if !containsCapability(runtime.Capabilities, capability) {
		writeError(w, 501, "operation_unsupported")
		return
	}
	path := runtimeBasePath(runtime.RuntimeID) + "/sessions/" + url.PathEscape(thread) + "/reviews"
	var raw []byte
	if r.Method == "POST" {
		if !protocol.ValidOpaqueID(r.PathValue("review")) {
			writeError(w, 400, "invalid_review_response")
			return
		}
		raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 128*1024))
		if err != nil {
			writeError(w, 413, "review_response_too_large")
			return
		}
		if _, _, ok := decodeReviewResponse(raw); !ok {
			writeError(w, 400, "invalid_review_response")
			return
		}
		path += "/" + url.PathEscape(r.PathValue("review")) + "/response"
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 403, "peer_authority_changed")
		return
	}
	code, body, err := s.commonPeerRequest(ctx, peer, r.Method, path, cursor, raw)
	if s.commonPeerCurrent(r) && writeReviewRateLimit(w, err) {
		return
	}
	if err != nil || !s.commonPeerCurrent(r) {
		writeError(w, 502, "peer_review_outcome_unavailable")
		return
	}
	if code != 200 && code != 202 {
		if code != 400 && code != 401 && code != 403 && code != 404 && code != 409 && code != 413 && code != 501 {
			code = 502
		}
		writeError(w, code, "peer_review_unavailable")
		return
	}
	// Validate and project the receiving identity before exposing native content.
	if r.Method == "GET" {
		var page commonReviewPage
		if code != 200 || json.Unmarshal(body, &page) != nil || page.Contract != protocol.Contract || !sameReviewRuntime(page.Runtime, runtime) || page.ThreadID != thread || page.Reviews == nil || len(page.Reviews) > 8 || page.NextCursor != nil && !protocol.ValidOpaqueID(*page.NextCursor) {
			writeError(w, 502, "peer_review_contract_unavailable")
			return
		}
		for _, q := range page.Reviews {
			if !validReviewProjection(q, thread) {
				writeError(w, 502, "peer_review_contract_unavailable")
				return
			}
		}
		page.Runtime.Capabilities = commonPeerCapabilities(page.Runtime.Capabilities, peer.grant)
		writeJSON(w, 200, page)
		return
	}
	var response struct {
		Contract  string            `json:"contract"`
		Runtime   commonRuntime     `json:"runtime"`
		Review    codexNativeReview `json:"review"`
		Uncertain bool              `json:"transport_uncertain"`
	}
	if code != 202 || json.Unmarshal(body, &response) != nil || response.Contract != protocol.Contract || !sameReviewRuntime(response.Runtime, runtime) || response.Review.ID != r.PathValue("review") || !validReviewProjection(response.Review, thread) {
		writeError(w, 502, "peer_review_outcome_unavailable")
		return
	}
	response.Runtime.Capabilities = commonPeerCapabilities(response.Runtime.Capabilities, peer.grant)
	writeJSON(w, 202, response)
}
func sameReviewRuntime(a, b commonRuntime) bool {
	return a.AuthorityID == b.AuthorityID && a.HostID == b.HostID && a.RuntimeID == b.RuntimeID && a.RuntimeIncarnation == b.RuntimeIncarnation && a.Owner == b.Owner
}
func validReviewProjection(q codexNativeReview, thread string) bool {
	return q.ThreadID == thread && protocol.ValidOpaqueID(q.ID) && len(q.Binding) == 64 && len(q.Method) > 0 && len(q.Method) <= 128 && len(q.Params) <= 64*1024 && json.Valid(q.Params) && (!q.ResponseSubmitted || q.ResponseAttempted)
}
