package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func originalConnectionNamespace(g serverGrant) string { return "cooperating-operations.v1:" + g.ID }

func (s *Server) selectCommonConnection(owner string, g serverGrant, op protocol.ConnectionOpenOperation) (session.CreateRequest, error) {
	if op.Validate() != nil {
		return session.CreateRequest{}, errors.New("invalid_operation")
	}
	var hosts hostsConfig
	var keys keysConfig
	version, err := s.store.ReadConfigSnapshot(map[string]any{"hosts.yaml": &hosts, "keys.yaml": &keys})
	if err != nil {
		return session.CreateRequest{}, errors.New("connection_catalog_unavailable")
	}
	rows, credentials, _, err := s.commonConnectionsSnapshotFrom(owner, g, hosts, keys, version)
	if err != nil {
		return session.CreateRequest{}, errors.New("connection_catalog_unavailable")
	}
	var selected *commonConnection
	for i := range rows {
		if rows[i].ID == op.Selection.ResourceID {
			selected = &rows[i]
			break
		}
	}
	now := time.Now().UnixMilli()
	if selected == nil || protocol.MatchResourceSelection(op.Selection, selected.Selection, now) != nil {
		return session.CreateRequest{}, errors.New("connection_selection_changed")
	}
	if selected.Endpoint.Transport != "ssh" || selected.Endpoint.Username == "" {
		return session.CreateRequest{}, errors.New("operation_unsupported")
	}
	keyID := ""
	switch op.Credential.Mode {
	case "default":
		keyID = selected.DefaultCredentialID
	case "native-defaults":
	case "reference":
		keyID = op.Credential.Selection.ResourceID
	default:
		return session.CreateRequest{}, errors.New("invalid_credential_choice")
	}
	if keyID != "" {
		var reference *commonCredentialReference
		for i := range credentials {
			if credentials[i].ID == keyID {
				reference = &credentials[i]
				break
			}
		}
		if reference == nil {
			return session.CreateRequest{}, errors.New("credential_selection_changed")
		}
		if op.Credential.Mode == "reference" && protocol.MatchResourceSelection(*op.Credential.Selection, reference.Selection, now) != nil {
			return session.CreateRequest{}, errors.New("credential_selection_changed")
		}
	}
	keyPath := ""
	if keyID != "" {
		found := false
		for _, key := range keys.Keys {
			if key["id"] == keyID {
				keyPath, err = savedString(key, "private_key_path", 4096)
				found = true
				break
			}
		}
		if err != nil || !found || keyPath == "" {
			return session.CreateRequest{}, errors.New("credential_unavailable")
		}
	}
	columns, lines := 80, 24
	if size := op.Options.Terminal; size != nil {
		columns, lines = size.Columns, size.Rows
	}
	// Captured fields prevent Broker.Create from resolving a newer host/key ID.
	return session.CreateRequest{Hostname: selected.Endpoint.Hostname, Port: selected.Endpoint.Port, Username: selected.Endpoint.Username,
		Transport: "ssh", KeyID: keyID, ResolvedKeyPath: &keyPath, Cols: columns, Rows: lines}, nil
}
func sameCapturedConnection(a, b session.CreateRequest) bool {
	return a.Hostname == b.Hostname && a.Port == b.Port && a.Username == b.Username && a.Transport == b.Transport && a.KeyID == b.KeyID &&
		a.ResolvedKeyPath != nil && b.ResolvedKeyPath != nil && *a.ResolvedKeyPath == *b.ResolvedKeyPath
}
func readCommonConnectionOperation(w http.ResponseWriter, r *http.Request) (protocol.ConnectionOpenOperation, bool) {
	if r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("runtime")) || !protocol.ValidOpaqueID(r.PathValue("id")) {
		writeError(w, 400, "invalid_operation")
		return protocol.ConnectionOpenOperation{}, false
	}
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer control.SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxConnectionOpenBytes))
	if err != nil {
		writeError(w, 413, "operation_body_unavailable_or_too_large")
		return protocol.ConnectionOpenOperation{}, false
	}
	op, err := protocol.DecodeConnectionOpenOperation(raw)
	if err != nil || op.Selection.RuntimeID != r.PathValue("runtime") || op.Selection.ResourceID != r.PathValue("id") {
		writeError(w, 400, "invalid_operation")
		return protocol.ConnectionOpenOperation{}, false
	}
	return op, true
}
func writeOriginalConnectionReceipt(w http.ResponseWriter, status int, requestID string, original storage.OriginalAdmission) bool {
	metadata, err := protocol.DecodeConnectionOpenContext([]byte(original.Context))
	if err != nil || !protocol.ValidOpaqueID(requestID) || (original.Disposition != "admitted" && original.Disposition != "uncertain" && original.Disposition != "rejected") {
		return false
	}
	receipt := map[string]any{"request_id": requestID, "disposition": original.Disposition, "context": metadata}
	if original.Disposition == "admitted" {
		if !protocol.ValidOpaqueID(original.NativeID) {
			return false
		}
		receipt["id"] = original.NativeID
	}
	writeJSON(w, status, map[string]any{"contract": protocol.Contract, "receipt": receipt})
	return true
}
func uncertainConnectionReceipt(w http.ResponseWriter, requestID string, metadata protocol.ConnectionOpenContext) {
	writeJSON(w, 202, map[string]any{"contract": protocol.Contract, "receipt": map[string]any{
		"request_id": requestID, "disposition": "uncertain", "context": metadata}})
}
func (s *Server) commonConnectionOpen(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != terminalRuntimeID {
		s.commonHTTPConnectionOpen(w, r, owner)
		return
	}
	op, ok := readCommonConnectionOperation(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	selected, err := s.selectCommonConnection(owner, g, op)
	if err != nil {
		code := 409
		if err.Error() == "operation_unsupported" {
			code = 501
		}
		writeError(w, code, "connection_selection_unavailable")
		return
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "connection_authority_changed")
		return
	}
	metadata := op.ReceiptContext()
	canonical, _ := json.Marshal(op)
	digest := sha256.Sum256(canonical)
	safe, _ := json.Marshal(metadata)
	captured := selected
	selected.AuthorizeFirstLaunch = func() error {
		if r.Context().Err() != nil || !s.sessionAccessCurrent(r, g) {
			return errors.New("connection_authority_changed")
		}
		current, err := s.selectCommonConnection(owner, g, op)
		if err != nil || !sameCapturedConnection(captured, current) {
			return errors.New("connection_selection_changed")
		}
		return nil
	}
	original, err := s.sessions.CreateOriginal(ctx, owner, session.OriginalCreate{Namespace: originalConnectionNamespace(g),
		RequestID: op.RequestID, Digest: hex.EncodeToString(digest[:]), Context: string(safe)}, selected)
	if err != nil {
		if errors.Is(err, storage.ErrOriginalConflict) || errors.Is(err, storage.ErrOriginalCapacity) {
			writeError(w, 409, "connection_operation_rejected")
			return
		}
		if original.NativeID != "" {
			uncertainConnectionReceipt(w, op.RequestID, metadata)
			return
		}
		writeError(w, 503, "connection_admission_unavailable")
		return
	}
	if !s.sessionAccessCurrent(r, g) || r.Context().Err() != nil {
		uncertainConnectionReceipt(w, op.RequestID, metadata)
		return
	}
	if !writeOriginalConnectionReceipt(w, 202, op.RequestID, original) {
		uncertainConnectionReceipt(w, op.RequestID, metadata)
	}
}
func (s *Server) commonConnectionReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	if !g.Scopes.has("operation.read") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if !protocol.ValidOpaqueID(r.PathValue("request")) {
		writeError(w, 400, "invalid_operation")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	original, err := s.sessions.OriginalCreation(ctx, owner, originalConnectionNamespace(g), r.PathValue("request"))
	if err != nil {
		code := 503
		if errors.Is(err, storage.ErrOriginalNotFound) {
			code = 404
		}
		writeError(w, code, "original_operation_unavailable")
		return
	}
	runtime, err := s.commonTerminalRuntime(owner, g)
	metadata, decodeErr := protocol.DecodeConnectionOpenContext([]byte(original.Context))
	if err != nil || decodeErr != nil || metadata.Selection.AuthorityID != runtime.AuthorityID || metadata.Selection.HostID != runtime.HostID ||
		metadata.Selection.RuntimeID != runtime.RuntimeID || metadata.Selection.Owner != runtime.Owner || !s.sessionAccessCurrent(r, g) {
		writeError(w, 409, "operation_authority_changed")
		return
	}
	if !writeOriginalConnectionReceipt(w, 200, r.PathValue("request"), original) {
		writeError(w, 503, "operation_contract_unavailable")
	}
}
