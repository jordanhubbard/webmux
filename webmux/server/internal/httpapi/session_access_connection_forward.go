package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func connectionOperationKind(r *http.Request) (string, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) > 1 {
		return "", false
	}
	if len(query) == 0 {
		return "", true
	}
	values, ok := query["kind"]
	return "connection.open", ok && len(values) == 1 && values[0] == "connection.open"
}
func connectionOperationSource(op protocol.ConnectionOpenOperation, runtime commonRuntime) bool {
	selected := op.Selection
	now := time.Now().UnixMilli()
	return op.Validate() == nil && selected.AuthorityID == runtime.AuthorityID && selected.HostID == runtime.HostID &&
		selected.RuntimeID == runtime.RuntimeID && selected.RuntimeIncarnation == runtime.RuntimeIncarnation && selected.Owner == runtime.Owner &&
		selected.ExpiresAtMS > now && (op.Credential.Selection == nil || op.Credential.Selection.ExpiresAtMS > now)
}
func writeCommonConnectionReceipt(w http.ResponseWriter, raw []byte, requestID, nativeID string, status int, expected *protocol.ConnectionOpenContext, runtime commonRuntime) bool {
	top, err := protocol.DecodeObject(raw, 512*1024, 32)
	if err != nil {
		return false
	}
	var contract string
	if json.Unmarshal(top["contract"], &contract) != nil || contract != protocol.Contract {
		return false
	}
	receipt, err := protocol.DecodeObject(top["receipt"], 32768, 32)
	if err != nil {
		return false
	}
	var id, disposition, actual string
	if json.Unmarshal(receipt["request_id"], &actual) != nil || actual != nativeID ||
		json.Unmarshal(receipt["disposition"], &disposition) != nil ||
		(disposition != "admitted" && disposition != "uncertain" && disposition != "rejected") {
		return false
	}
	metadata, err := protocol.DecodeConnectionOpenContext(receipt["context"])
	if err != nil {
		return false
	}
	selected := metadata.Selection
	// Original receipts remain readable across renewable deadlines and runtime
	// restarts; native authority/host/runtime/owner and original context stay exact.
	if selected.AuthorityID != runtime.AuthorityID || selected.HostID != runtime.HostID ||
		selected.RuntimeID != runtime.RuntimeID || selected.Owner != runtime.Owner ||
		expected != nil && !reflect.DeepEqual(metadata, *expected) {
		return false
	}
	result := map[string]any{"request_id": requestID, "disposition": disposition, "context": metadata}
	if rawID, ok := receipt["id"]; ok {
		if json.Unmarshal(rawID, &id) != nil || !protocol.ValidOpaqueID(id) {
			return false
		}
		if disposition != "admitted" {
			return false
		}
		result["id"] = id
	}
	if disposition == "admitted" && id == "" {
		return false
	}
	if replayed, ok := receipt["replayed"]; ok {
		var yes bool
		if json.Unmarshal(replayed, &yes) != nil {
			return false
		}
		result["replayed"] = yes
	}
	writeJSON(w, status, map[string]any{"contract": protocol.Contract, "receipt": result})
	return true
}
func forwardCommonConnectionOpen(w http.ResponseWriter, r *http.Request, op protocol.ConnectionOpenOperation, runtime commonRuntime, current func() bool,
	identity func(string) (string, error), fetch func(string, string, string, []byte) (int, []byte, error)) {
	if !containsCapability(runtime.Capabilities, "connection.open") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if !connectionOperationSource(op, runtime) {
		writeError(w, 409, "connection_selection_changed_or_expired")
		return
	}
	publicID := op.RequestID
	nativeID, err := identity("connection.open:" + publicID)
	if err != nil || !protocol.ValidOpaqueID(nativeID) {
		writeError(w, 503, "operation_identity_unavailable")
		return
	}
	op.RequestID = nativeID
	body, err := json.Marshal(op)
	if err != nil || len(body) > protocol.MaxConnectionOpenBytes {
		writeError(w, 400, "invalid_operation")
		return
	}
	expected := op.ReceiptContext()
	if !current() || r.Context().Err() != nil {
		writeError(w, 409, "operation_authority_changed")
		return
	}
	code, raw, err := fetch("POST", runtimeBasePath(runtime.RuntimeID)+"/connections/"+url.PathEscape(op.Selection.ResourceID)+"/open", "", body)
	if err != nil || code != 202 {
		if err == nil && (code == 400 || code == 401 || code == 403 || code == 404 || code == 409 || code == 413 || code == 428 || code == 501) {
			writeError(w, code, "connection_operation_rejected")
			return
		}
		uncertainConnectionReceipt(w, publicID, expected)
		return
	}
	if !current() || r.Context().Err() != nil {
		uncertainConnectionReceipt(w, publicID, expected)
		return
	}
	if !writeCommonConnectionReceipt(w, raw, publicID, nativeID, 202, &expected, runtime) {
		uncertainConnectionReceipt(w, publicID, expected)
	}
}
func forwardCommonConnectionReceipt(w http.ResponseWriter, r *http.Request, runtime commonRuntime, current func() bool,
	identity func(string) (string, error), fetch func(string, string, string, []byte) (int, []byte, error)) {
	publicID := r.PathValue("request")
	if !protocol.ValidOpaqueID(publicID) {
		writeError(w, 400, "invalid_operation")
		return
	}
	nativeID, err := identity("connection.open:" + publicID)
	if err != nil {
		writeError(w, 503, "operation_identity_unavailable")
		return
	}
	if !current() || r.Context().Err() != nil {
		writeError(w, 409, "operation_authority_changed")
		return
	}
	code, raw, err := fetch("GET", runtimeBasePath(runtime.RuntimeID)+"/operations/"+url.PathEscape(nativeID), "kind=connection.open", nil)
	if err != nil || code != 200 {
		if err == nil && (code == 401 || code == 403 || code == 404 || code == 409) {
			writeError(w, code, "original_operation_unavailable")
			return
		}
		writeError(w, 502, "original_operation_unavailable")
		return
	}
	if !current() || r.Context().Err() != nil {
		writeError(w, 409, "operation_authority_changed")
		return
	}
	if !writeCommonConnectionReceipt(w, raw, publicID, nativeID, 200, nil, runtime) {
		writeError(w, 502, "operation_contract_unavailable")
	}
}
func (s *Server) commonHTTPConnectionOpen(w http.ResponseWriter, r *http.Request, owner string) {
	op, ok := readCommonConnectionOperation(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	p, token, err := s.runtimeProfile(owner, r.PathValue("runtime"))
	if err != nil {
		writeError(w, 503, "connection_provider_unavailable")
		return
	}
	runtime, err := s.runtimeHTTPDescribe(r, p, token, g)
	if err != nil {
		writeError(w, 502, "connection_provider_unavailable")
		return
	}
	forwardCommonConnectionOpen(w, r, op, runtime, func() bool { return s.runtimeProfileCurrent(p, token) && s.sessionAccessCurrent(r, g) },
		func(id string) (string, error) { return s.nativeOperationID(p, g, id) },
		func(method, path, query string, body []byte) (int, []byte, error) {
			return s.runtimeHTTPRequestQuery(r.Context(), p, token, method, path, query, body)
		})
}
func (s *Server) commonHTTPConnectionReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	if !g.Scopes.has("operation.read") {
		writeError(w, 403, "operation_read_required")
		return
	}
	if r.PathValue("runtime") == terminalRuntimeID {
		s.commonConnectionReceipt(w, r, owner)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	p, token, err := s.runtimeProfile(owner, r.PathValue("runtime"))
	if err != nil {
		writeError(w, 503, "connection_provider_unavailable")
		return
	}
	runtime, err := s.runtimeHTTPDescribe(r, p, token, g)
	if err != nil {
		writeError(w, 502, "connection_provider_unavailable")
		return
	}
	forwardCommonConnectionReceipt(w, r, runtime, func() bool { return s.runtimeProfileCurrent(p, token) && s.sessionAccessCurrent(r, g) },
		func(id string) (string, error) { return s.nativeOperationID(p, g, id) },
		func(method, path, query string, body []byte) (int, []byte, error) {
			return s.runtimeHTTPRequestQuery(r.Context(), p, token, method, path, query, body)
		})
}
func (s *Server) commonPeerConnectionOpen(w http.ResponseWriter, r *http.Request, owner string) {
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonConnectionOpen(w, r, owner)
		return
	}
	op, ok := readCommonConnectionOperation(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		writeError(w, 502, "peer_runtime_unavailable")
		return
	}
	forwardCommonConnectionOpen(w, r, op, runtime, func() bool { return s.commonPeerCurrent(r) },
		func(id string) (string, error) { return s.commonPeerOperationID(peer, runtime, id) },
		func(method, path, query string, body []byte) (int, []byte, error) {
			return s.commonPeerRequestQuery(r.Context(), peer, method, path, query, body)
		})
}
func (s *Server) commonPeerConnectionReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if !peer.grant.Scopes.has("operation.read") {
		writeError(w, 403, "operation_read_required")
		return
	}
	if peer.peer.ID == "local" {
		s.commonHTTPConnectionReceipt(w, r, owner)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		writeError(w, 502, "peer_runtime_unavailable")
		return
	}
	forwardCommonConnectionReceipt(w, r, runtime, func() bool { return s.commonPeerCurrent(r) },
		func(id string) (string, error) { return s.commonPeerOperationID(peer, runtime, id) },
		func(method, path, query string, body []byte) (int, []byte, error) {
			return s.commonPeerRequestQuery(r.Context(), peer, method, path, query, body)
		})
}
