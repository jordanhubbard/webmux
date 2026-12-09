package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// Persistently qualify request identities at every forwarding hop. Neither a
// credential renewal nor a process restart may turn readback into a new write.
// Peer aliases do not change the operation's native destination.
func (s *Server) commonPeerOperationID(selected commonPeerSelection, runtime commonRuntime, requestID string) (string, error) {
	origin, err := discovery.LoadNodePolicy(s.store)
	if err != nil {
		return "", errors.New("origin_identity_unavailable")
	}
	raw, _ := json.Marshal([]string{"cooperating-peer-operation/v1", origin.ID,
		selected.peer.SessionPrincipal.AuthorityID, selected.peer.SessionPrincipal.SubjectID,
		runtime.AuthorityID, runtime.HostID, runtime.RuntimeID,
		selected.grant.Owner, selected.grant.ID, requestID})
	sum := sha256.Sum256(raw)
	return "relayed:" + hex.EncodeToString(sum[:]), nil
}
func (s *Server) commonPeerRuntime(r *http.Request, selected commonPeerSelection) (commonRuntime, error) {
	code, raw, err := s.commonPeerRequest(r.Context(), selected, "GET", "/session-access/v1", "", nil)
	if err != nil || code != 200 {
		var limited *commonReviewRateLimit
		if errors.As(err, &limited) {
			return commonRuntime{}, err
		}
		if err == nil {
			return commonRuntime{}, peerDescriptionError{code}
		}
		return commonRuntime{}, errors.New("peer_api_unavailable")
	}
	description, err := decodeCommonPeerDescription(raw, selected)
	if err != nil {
		return commonRuntime{}, err
	}
	for _, runtime := range description.Runtimes {
		if runtime.RuntimeID == r.PathValue("runtime") {
			return runtime, nil
		}
	}
	return commonRuntime{}, errors.New("runtime_not_found")
}
func peerReceiptProfile(runtime commonRuntime) sessionRuntimeProfile {
	return sessionRuntimeProfile{AuthorityID: runtime.AuthorityID, HostID: runtime.HostID, RuntimeID: runtime.RuntimeID}
}
func uncertainPeerReceipt(w http.ResponseWriter, requestID string, selected protocol.Selection) {
	writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": map[string]any{
		"request_id": requestID, "disposition": "uncertain", "replayed": false,
		"context": map[string]any{"selection": selected}}})
}
func (s *Server) commonPeerMessage(w http.ResponseWriter, r *http.Request, owner string) {
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonHTTPMessage(w, r, owner)
		return
	}
	if r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("runtime")) || !protocol.ValidOpaqueID(r.PathValue("id")) {
		writeError(w, 400, "invalid_operation")
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer controller.SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxMessageOperationBytes))
	if err != nil {
		writeError(w, 413, "operation_body_unavailable_or_too_large")
		return
	}
	operation, err := protocol.DecodeMessageOperation(raw)
	if err != nil || operation.Selection.RuntimeID != r.PathValue("runtime") || operation.Selection.SessionID != r.PathValue("id") {
		writeError(w, 400, "invalid_operation")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	if !containsCapability(runtime.Capabilities, "session.message") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	selected := operation.Selection
	if selected.AuthorityID != runtime.AuthorityID || selected.HostID != runtime.HostID ||
		selected.RuntimeIncarnation != runtime.RuntimeIncarnation || selected.Owner.AuthorityID != runtime.AuthorityID ||
		selected.ExpiresAtMS <= time.Now().UnixMilli() {
		writeError(w, 409, "selection_changed_or_expired")
		return
	}
	requestID := operation.RequestID
	operation.RequestID, err = s.commonPeerOperationID(peer, runtime, requestID)
	if err != nil {
		writeError(w, 503, err.Error())
		return
	}
	encoded, _ := json.Marshal(operation)
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	code, response, err := s.commonPeerRequest(r.Context(), peer, "POST",
		runtimeBasePath(runtime.RuntimeID)+"/sessions/"+url.PathEscape(selected.SessionID)+"/messages", "", encoded)
	// A definitive native rejection is safe to report. Every other post-dispatch
	// failure retains an uncertain receipt; there is no automatic POST retry.
	if err == nil && (code == 400 || code == 401 || code == 403 || code == 404 || code == 409 || code == 413 || code == 428 || code == 501) {
		writeError(w, code, "peer_operation_rejected")
		return
	}
	if err != nil || code != 202 || !s.commonPeerCurrent(r) {
		uncertainPeerReceipt(w, requestID, selected)
		return
	}
	if !writeCommonReceipt(w, response, requestID, operation.RequestID, 202, &selected, peerReceiptProfile(runtime)) {
		uncertainPeerReceipt(w, requestID, selected)
	}
}
func (s *Server) commonPeerReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	kind, valid := connectionOperationKind(r)
	if !valid {
		writeError(w, 400, "invalid_operation_query")
		return
	}
	if kind == "connection.open" {
		s.commonPeerConnectionReceipt(w, r, owner)
		return
	}

	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonHTTPReceipt(w, r, owner)
		return
	}
	if r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("runtime")) || !protocol.ValidOpaqueID(r.PathValue("request")) {
		writeError(w, 400, "invalid_operation")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	nativeID, err := s.commonPeerOperationID(peer, runtime, r.PathValue("request"))
	if err != nil {
		writeError(w, 503, err.Error())
		return
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	code, raw, err := s.commonPeerRequest(r.Context(), peer, "GET",
		runtimeBasePath(runtime.RuntimeID)+"/operations/"+url.PathEscape(nativeID), "", nil)
	if err != nil || code != 200 {
		if code == 401 || code == 403 || code == 404 {
			writeError(w, code, "peer_receipt_unavailable")
			return
		}
		writeError(w, 502, "peer_receipt_unavailable")
		return
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	if !writeCommonReceipt(w, raw, r.PathValue("request"), nativeID, 200, nil, peerReceiptProfile(runtime)) {
		writeError(w, 502, "peer_contract_unavailable")
	}
}
