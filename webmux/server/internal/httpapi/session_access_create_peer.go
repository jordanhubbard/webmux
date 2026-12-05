package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

type commonCreateReceipt struct {
	RequestID          string                 `json:"request_id"`
	Operation          string                 `json:"operation"`
	Target             protocol.RuntimeTarget `json:"target"`
	Disposition        string                 `json:"disposition"`
	ID                 string                 `json:"id,omitempty"`
	NativeAcknowledged bool                   `json:"native_acknowledged,omitempty"`
}

func decodeCreateReceipt(raw []byte, requestID string, target *protocol.RuntimeTarget) (commonCreateReceipt, bool) {
	var reply struct {
		Contract string              `json:"contract"`
		Receipt  commonCreateReceipt `json:"receipt"`
	}
	if len(raw) > 16384 || json.Unmarshal(raw, &reply) != nil || reply.Contract != protocol.Contract {
		return reply.Receipt, false
	}
	r := reply.Receipt
	if r.RequestID != requestID || r.Operation != "session.create" || !r.Target.Valid() || target != nil && r.Target != *target {
		return r, false
	}
	if r.Disposition != "admitted" && r.Disposition != "uncertain" && r.Disposition != "rejected" {
		return r, false
	}
	if (r.ID != "" && !protocol.ValidOpaqueID(r.ID)) || r.Disposition == "admitted" && r.ID == "" || r.Disposition == "rejected" && r.ID != "" || r.NativeAcknowledged != (r.ID != "") {
		return r, false
	}
	return r, true
}
func (s *Server) commonPeerCreate(w http.ResponseWriter, r *http.Request, owner string) {
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonCodexCreate(w, r, owner)
		return
	}
	op, ok := readCreateOperation(w, r)
	if !ok {
		return
	}
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		writeError(w, 502, "peer_api_unavailable")
		return
	}
	if !containsCapability(runtime.Capabilities, "session.create") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if op.Target != runtimeCreateTarget(runtime) {
		writeError(w, 409, "runtime_identity_changed")
		return
	}
	requestID := op.RequestID
	op.RequestID, err = s.commonPeerOperationID(peer, runtime, requestID)
	if err != nil {
		writeError(w, 503, "original_identity_unavailable")
		return
	}
	encoded, _ := json.Marshal(op)
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	code, raw, err := s.commonPeerRequest(r.Context(), peer, "POST", runtimeBasePath(runtime.RuntimeID)+"/sessions", "", encoded)
	if err == nil && (code == 400 || code == 401 || code == 403 || code == 404 || code == 409 || code == 413 || code == 428 || code == 501) {
		writeError(w, code, "peer_operation_rejected")
		return
	}
	if err == nil && code == 202 && s.commonPeerCurrent(r) {
		if receipt, ok := decodeCreateReceipt(raw, op.RequestID, &op.Target); ok {
			receipt.RequestID = requestID
			writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": receipt})
			return
		}
	}
	createReceipt(w, 202, requestID, op.Target, storage.OriginalAdmission{Disposition: "uncertain"})
}
func (s *Server) commonCodexCreateReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" || r.PathValue("runtime") != codexRuntimeID || !protocol.ValidOpaqueID(r.PathValue("request")) {
		writeError(w, 400, "invalid_operation")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	scope, err := s.codexOriginalScope(g)
	if err != nil {
		writeError(w, 503, "original_identity_unavailable")
		return
	}
	scope = codexDigest([]string{"session.create", scope})
	record, err := s.store.ReadOriginal(r.Context(), scope, r.PathValue("request"))
	if err != nil {
		if err == storage.ErrOriginalNotFound {
			writeError(w, 404, "original_not_found")
		} else {
			writeError(w, 503, "original_receipt_unavailable")
		}
		return
	}
	metadata, err := decodeCreateContext(record)
	target := metadata.Operation.Target
	if err != nil || !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	// Original custody survives restarts. Publishing the created ID also checks
	// current native private visibility; an unavailable observation stays unknown.
	base, err := s.commonTerminalRuntime(owner, g)
	if err != nil || target.AuthorityID != base.AuthorityID || target.HostID != base.HostID || target.Owner != base.Owner {
		writeError(w, 403, "session_authority_changed")
		return
	}
	s.publishCodexCreation(w, 200, r, owner, g, r.PathValue("request"), target, record)
}
func (s *Server) commonPeerCreateReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonCodexCreateReceipt(w, r, owner)
		return
	}
	if r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("runtime")) || !protocol.ValidOpaqueID(r.PathValue("request")) {
		writeError(w, 400, "invalid_operation")
		return
	}
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		writeError(w, 502, "peer_api_unavailable")
		return
	}
	nativeID, err := s.commonPeerOperationID(peer, runtime, r.PathValue("request"))
	if err != nil {
		writeError(w, 503, "original_identity_unavailable")
		return
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	code, raw, err := s.commonPeerRequest(r.Context(), peer, "GET", runtimeBasePath(runtime.RuntimeID)+"/creations/"+url.PathEscape(nativeID), "", nil)
	if err != nil || code != 200 {
		if code == 401 || code == 403 || code == 404 {
			writeError(w, code, "peer_receipt_unavailable")
		} else {
			writeError(w, 502, "peer_receipt_unavailable")
		}
		return
	}
	receipt, ok := decodeCreateReceipt(raw, nativeID, nil)
	if !ok || !s.commonPeerCurrent(r) || receipt.Target.AuthorityID != runtime.AuthorityID || receipt.Target.HostID != runtime.HostID || receipt.Target.RuntimeID != runtime.RuntimeID || receipt.Target.Owner != runtime.Owner {
		writeError(w, 502, "peer_contract_unavailable")
		return
	}
	receipt.RequestID = r.PathValue("request")
	writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "receipt": receipt})
}
