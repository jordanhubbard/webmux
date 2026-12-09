package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

var errCodexNotDispatched = errors.New("codex_message_not_dispatched")

type codexMessageContext struct {
	Operation        string             `json:"operation"`
	Selection        protocol.Selection `json:"selection"`
	MessageSHA256    string             `json:"message_sha256"`
	NativeCreatedAt  int64              `json:"native_created_at"`
	NativeCwdSHA256  string             `json:"native_cwd_sha256"`
	EnrollmentSHA256 string             `json:"enrollment_sha256"`
}

func codexDigest(value any) string {
	raw, _ := json.Marshal(value)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
func codexTextDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
func codexEnrollmentDigest(p codexRuntimeProfile) string {
	// The control toggle changes admission, not the historical native identity.
	p.AllowMessages = false
	p.AllowCreate = false
	p.WorkInbox = ""
	return codexDigest(p)
}
func (s *Server) codexOriginalScope(g serverGrant) (string, error) {
	node, err := discovery.LoadNodePolicy(s.store)
	if err != nil {
		return "", errCodexUnavailable
	}
	// Persistent origin and original grant, independent of credential renewal,
	// native reconnects, host aliases and WebMux process secrets.
	return codexDigest([]string{"cooperating-message-original/v1", node.ID, g.Owner, g.ID, codexRuntimeID}), nil
}
func decodeCodexMessageContext(record storage.OriginalAdmission) (codexMessageContext, error) {
	var result codexMessageContext
	decoder := json.NewDecoder(bytes.NewBufferString(record.Context))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil || decoder.Decode(new(any)) != io.EOF || result.Operation != "session.message" ||
		result.Selection.Validate() != nil || result.Selection.RuntimeID != codexRuntimeID || result.NativeCreatedAt < 0 ||
		len(result.MessageSHA256) != 64 || len(result.NativeCwdSHA256) != 64 || len(result.EnrollmentSHA256) != 64 {
		return result, errCodexUnavailable
	}
	return result, nil
}
func writeCodexMessageReceipt(w http.ResponseWriter, record storage.OriginalAdmission, replayed bool, status int, uncertain bool, observed ...codexMessageObservation) {
	context, err := decodeCodexMessageContext(record)
	if err != nil {
		writeError(w, 503, "original_receipt_unavailable")
		return
	}
	if record.Disposition == "rejected" {
		writeError(w, 409, "original_message_not_admitted")
		return
	}
	disposition := record.Disposition
	if uncertain {
		disposition = "uncertain"
	}
	if disposition != "admitted" && disposition != "uncertain" {
		writeError(w, 503, "original_receipt_unavailable")
		return
	}
	receipt := map[string]any{"request_id": record.RequestID, "id": record.NativeID, "disposition": disposition, "replayed": replayed, "context": map[string]any{"selection": context.Selection}}
	// These bounded observations belong only to this fresh invocation. Receipt
	// reads never reconstruct native starts or invent missing historical ACKs.
	if len(observed) == 1 && observed[0].valid() {
		receipt["native_observation"] = observed[0]
	}
	writeJSON(w, status, map[string]any{"contract": protocol.Contract, "receipt": receipt})
}
func (s *Server) codexPriorMessage(w http.ResponseWriter, r *http.Request, scope string, op protocol.MessageOperation, g serverGrant) bool {
	record, err := s.store.ReadOriginal(r.Context(), scope, op.RequestID)
	if errors.Is(err, storage.ErrOriginalNotFound) {
		return false
	}
	if err != nil {
		writeError(w, 503, "original_receipt_unavailable")
		return true
	}
	if record.Digest != codexDigest(op) {
		writeError(w, 409, "original_message_conflict")
		return true
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return true
	}
	writeCodexMessageReceipt(w, record, true, 202, false)
	return true
}
func (s *Server) commonCodexMessage(w http.ResponseWriter, r *http.Request, owner string, op protocol.MessageOperation, g serverGrant) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	p, _, err := s.codexRuntimeProfile(owner)
	if err != nil {
		writeError(w, 503, "codex_runtime_unavailable")
		return
	}
	if !p.AllowMessages || !g.Scopes.has("session.message") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	scope, err := s.codexOriginalScope(g)
	if err != nil {
		writeError(w, 503, "original_identity_unavailable")
		return
	}
	if s.codexPriorMessage(w, r, scope, op, g) {
		return
	}
	v, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		writeError(w, 503, "codex_runtime_unavailable")
		return
	}
	assert := s.codexAssertion(r, owner, g, v)
	thread, revision, err := v.catalog.Read(ctx, owner, op.Selection.SessionID, assert)
	if err != nil {
		if s.codexPriorMessage(w, r, scope, op, g) {
			return
		}
		writeError(w, 409, "target_changed_or_unavailable")
		return
	}
	row, err := s.commonCodexRow(thread, v, g, revision)
	if err != nil || !containsCapability(row.Capabilities, "session.message") || protocol.MatchSelection(op.Selection, row.Selection, time.Now().UnixMilli()) != nil {
		if s.codexPriorMessage(w, r, scope, op, g) {
			return
		}
		writeError(w, 409, "selection_changed_or_expired")
		return
	}
	context := codexMessageContext{Operation: "session.message", Selection: op.Selection, MessageSHA256: codexTextDigest(op.Message),
		NativeCreatedAt: thread.CreatedAt, NativeCwdSHA256: codexTextDigest(thread.Cwd), EnrollmentSHA256: codexEnrollmentDigest(p)}
	encoded, _ := json.Marshal(context)
	nativeID := "queued:" + codexDigest([]string{scope, op.RequestID})
	input := storage.OriginalAdmission{Scope: scope, RequestID: op.RequestID, Digest: codexDigest(op), NativeID: nativeID, Context: string(encoded)}
	effectCalled := false
	var observation codexMessageObservation
	record, err := s.store.AdmitOriginal(ctx, input, func() error {
		effectCalled = true
		if assert() != nil {
			return storage.ErrOriginalRejected
		}
		fresh, rev, e := v.catalog.Read(ctx, owner, op.Selection.SessionID, assert)
		if e != nil {
			return storage.ErrOriginalRejected
		}
		freshRow, e := s.commonCodexRow(fresh, v, g, rev)
		if e != nil || protocol.MatchSelection(op.Selection, freshRow.Selection, time.Now().UnixMilli()) != nil {
			return storage.ErrOriginalRejected
		}
		if observed, ok := v.catalog.(codexObservedQueue); ok {
			observation, e = observed.QueueObserved(ctx, owner, fresh, nativeID, op.Message, assert)
		} else {
			e = v.catalog.Queue(ctx, owner, fresh, nativeID, op.Message, assert)
		}
		if errors.Is(e, errCodexNotDispatched) {
			return storage.ErrOriginalRejected
		}
		return e
	})
	if errors.Is(err, storage.ErrOriginalConflict) {
		writeError(w, 409, "original_message_conflict")
		return
	}
	if err != nil && record.NativeID == "" {
		writeError(w, 503, "original_admission_unavailable")
		return
	}
	if effectCalled {
		writeCodexMessageReceipt(w, record, false, 202, err != nil || !s.sessionAccessCurrent(r, g), observation)
	} else {
		writeCodexMessageReceipt(w, record, true, 202, err != nil || !s.sessionAccessCurrent(r, g))
	}
}
func (s *Server) commonCodexMessageReceipt(w http.ResponseWriter, r *http.Request, owner string, g serverGrant) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	scope, err := s.codexOriginalScope(g)
	if err != nil {
		writeError(w, 503, "original_identity_unavailable")
		return
	}
	record, err := s.store.ReadOriginal(ctx, scope, r.PathValue("request"))
	if errors.Is(err, storage.ErrOriginalNotFound) {
		writeError(w, 404, "original_message_not_observed")
		return
	}
	if err != nil {
		writeError(w, 503, "original_receipt_unavailable")
		return
	}
	if record.Disposition == "uncertain" {
		// Read positive native evidence only. Missing, consumed, inaccessible or
		// unobserved input never authorizes another queue submission.
		p, _, profileErr := s.codexRuntimeProfile(owner)
		original, decodeErr := decodeCodexMessageContext(record)
		if profileErr == nil && decodeErr == nil && codexEnrollmentDigest(p) == original.EnrollmentSHA256 {
			v, openErr := s.commonCodexRuntime(r, owner, g)
			if openErr == nil {
				assert := s.codexAssertion(r, owner, g, v)
				updated, e := s.store.ReconcileOriginal(ctx, scope, record.RequestID, func(saved storage.OriginalAdmission) bool {
					thread, _, e := v.catalog.Read(ctx, owner, original.Selection.SessionID, assert)
					if e != nil || thread.CreatedAt != original.NativeCreatedAt || codexTextDigest(thread.Cwd) != original.NativeCwdSHA256 {
						return false
					}
					cursor := ""
					for page := 0; page < 4; page++ {
						evidence, next, e := v.catalog.Evidence(ctx, owner, thread.ID, cursor, assert)
						if e != nil {
							return false
						}
						for _, item := range evidence {
							if item.ClientMessageID == saved.NativeID && item.TextSHA256 == original.MessageSHA256 && assert() == nil {
								return true
							}
						}
						if next == nil {
							return false
						}
						cursor = *next
					}
					return false
				})
				if e == nil {
					record = updated
				}
			}
		}
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	writeCodexMessageReceipt(w, record, true, 200, false)
}
