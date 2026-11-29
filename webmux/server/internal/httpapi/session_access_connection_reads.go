package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

func connectionKnownJSON(raw []byte, keys []string, limit int, out any) error {
	fields, err := protocol.DecodeObject(raw, limit, 32)
	if err != nil {
		return err
	}
	projected := map[string]json.RawMessage{}
	for _, key := range keys {
		value, ok := fields[key]
		if !ok || key != "next_cursor" && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errors.New("connection_contract_unavailable")
		}
		projected[key] = value
	}
	canonical, err := json.Marshal(projected)
	if err != nil {
		return err
	}
	return json.Unmarshal(canonical, out)
}
func decodeCommonConnection(raw []byte, runtime commonRuntime) (commonConnection, error) {
	var row commonConnection
	keys := []string{"id", "kind", "display_name", "selection", "endpoint", "default_credential_id", "reachability"}
	if connectionKnownJSON(raw, keys, 16*1024, &row) != nil {
		return row, errors.New("connection_contract_unavailable")
	}
	fields, _ := protocol.DecodeObject(raw, 16*1024, 32)
	if connectionKnownJSON(fields["endpoint"], []string{"hostname", "port", "username", "transport"}, 8192, &row.Endpoint) != nil {
		return row, errors.New("connection_contract_unavailable")
	}
	selected := row.Selection
	if !protocol.ValidOpaqueID(row.ID) || !protocol.ValidOpaqueID(row.Kind) || len(row.Kind) > 128 ||
		!commonConnectionText(row.DisplayName, 512, true) || selected.Validate() != nil || selected.ResourceKind != "connection" ||
		selected.ResourceID != row.ID || selected.AuthorityID != runtime.AuthorityID || selected.HostID != runtime.HostID ||
		selected.RuntimeID != runtime.RuntimeID || selected.RuntimeIncarnation != runtime.RuntimeIncarnation || selected.Owner != runtime.Owner ||
		selected.ExpiresAtMS <= time.Now().UnixMilli() ||
		row.DefaultCredentialID != "" && !protocol.ValidOpaqueID(row.DefaultCredentialID) ||
		!commonConnectionText(row.Endpoint.Hostname, 1024, false) || !commonConnectionText(row.Endpoint.Username, 256, true) ||
		!commonConnectionText(row.Endpoint.Transport, 64, false) || row.Endpoint.Port < 1 || row.Endpoint.Port > 65535 {
		return row, errors.New("connection_contract_unavailable")
	}
	row.Reachability = "unknown"
	return row, nil
}
func decodeCommonCredential(raw []byte, runtime commonRuntime) (commonCredentialReference, error) {
	var row commonCredentialReference
	if connectionKnownJSON(raw, []string{"id", "kind", "display_name", "algorithm", "requires_unlock", "availability", "selection"}, 8192, &row) != nil ||
		!protocol.ValidOpaqueID(row.ID) || !protocol.ValidOpaqueID(row.Kind) || len(row.Kind) > 128 ||
		!commonConnectionText(row.DisplayName, 512, true) || !commonConnectionText(row.Algorithm, 64, true) {
		return row, errors.New("credential_reference_unavailable")
	}
	selected := row.Selection
	if selected.Validate() != nil || selected.ResourceKind != "credential" || selected.ResourceID != row.ID ||
		selected.AuthorityID != runtime.AuthorityID || selected.HostID != runtime.HostID || selected.RuntimeID != runtime.RuntimeID ||
		selected.RuntimeIncarnation != runtime.RuntimeIncarnation || selected.Owner != runtime.Owner || selected.ExpiresAtMS <= time.Now().UnixMilli() {
		return row, errors.New("credential_reference_unavailable")
	}
	row.Availability = "unknown"
	return row, nil
}
func validConnectionObservation(at int64) bool {
	now := time.Now().UnixMilli()
	return at > 0 && at <= protocol.MaxSafeInteger && at >= now-30000 && at <= now+5000
}
func decodeCommonConnectionResult(raw []byte, runtime commonRuntime, status bool, id string) (any, error) {
	fail := errors.New("connection_contract_unavailable")
	if status {
		var value struct {
			CatalogRevision string          `json:"catalog_revision"`
			Contract        string          `json:"contract"`
			Connection      json.RawMessage `json:"connection"`
			ObservedAtMS    int64           `json:"observed_at_ms"`
		}
		if connectionKnownJSON(raw, []string{"contract", "connection", "observed_at_ms", "catalog_revision"}, savedConnectionsLimit, &value) != nil ||
			value.Contract != protocol.Contract || !protocol.ValidOpaqueID(value.CatalogRevision) || !validConnectionObservation(value.ObservedAtMS) {
			return nil, fail
		}
		row, err := decodeCommonConnection(value.Connection, runtime)
		if err != nil || row.ID != id {
			return nil, fail
		}
		return commonConnectionResult{CatalogRevision: value.CatalogRevision, Contract: protocol.Contract, Connection: row, ObservedAtMS: value.ObservedAtMS, ReceivedAtMS: time.Now().UnixMilli()}, nil
	}
	var value struct {
		CatalogRevision string            `json:"catalog_revision"`
		Contract        string            `json:"contract"`
		Connections     []json.RawMessage `json:"connections"`
		Credentials     []json.RawMessage `json:"credential_refs"`
		NextCursor      *string           `json:"next_cursor"`
		ObservedAtMS    int64             `json:"observed_at_ms"`
	}
	if connectionKnownJSON(raw, []string{"contract", "connections", "credential_refs", "next_cursor", "observed_at_ms", "catalog_revision"}, savedConnectionsLimit, &value) != nil ||
		value.Contract != protocol.Contract || !protocol.ValidOpaqueID(value.CatalogRevision) || !validConnectionObservation(value.ObservedAtMS) || value.Connections == nil || value.Credentials == nil ||
		len(value.Connections) > 100 || len(value.Credentials) > 100 ||
		value.NextCursor != nil && (!commonConnectionText(*value.NextCursor, 512, false)) {
		return nil, fail
	}
	result := commonConnectionPage{CatalogRevision: value.CatalogRevision, Contract: protocol.Contract, Connections: []commonConnection{}, Credentials: []commonCredentialReference{},
		NextCursor: value.NextCursor, ObservedAtMS: value.ObservedAtMS, ReceivedAtMS: time.Now().UnixMilli()}
	seen := map[string]bool{}
	for _, raw := range value.Connections {
		row, err := decodeCommonConnection(raw, runtime)
		if err != nil || seen[row.ID] {
			return nil, fail
		}
		seen[row.ID] = true
		result.Connections = append(result.Connections, row)
	}
	seen = map[string]bool{}
	for _, raw := range value.Credentials {
		row, err := decodeCommonCredential(raw, runtime)
		if err != nil || seen[row.ID] {
			return nil, fail
		}
		seen[row.ID] = true
		result.Credentials = append(result.Credentials, row)
	}
	return result, nil
}
func connectionReadQuery(r *http.Request, status bool) (string, bool) {
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		return "", false
	}
	cursor, ok := nativeSessionQuery(r)
	return cursor, ok && protocol.ValidOpaqueID(r.PathValue("runtime")) && (!status || r.URL.RawQuery == "" && protocol.ValidOpaqueID(r.PathValue("id")))
}
func serveRemoteConnections(w http.ResponseWriter, r *http.Request, runtime commonRuntime, cursor string, status bool, current func() bool, fetch func(string, string) (int, []byte, error)) {
	if !containsCapability(runtime.Capabilities, "connection.list") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if !current() || r.Context().Err() != nil {
		writeError(w, 409, "connection_authority_changed")
		return
	}
	path := runtimeBasePath(runtime.RuntimeID) + "/connections"
	if status {
		path += "/" + url.PathEscape(r.PathValue("id"))
	}
	code, raw, err := fetch(path, cursor)
	if err != nil || code != 200 {
		if code == 401 || code == 403 || code == 404 || code == 409 {
			writeError(w, code, "connection_read_rejected")
		} else {
			writeError(w, 502, "connection_provider_unavailable")
		}
		return
	}
	result, err := decodeCommonConnectionResult(raw, runtime, status, r.PathValue("id"))
	if err != nil {
		writeError(w, 502, "connection_contract_unavailable")
		return
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > savedConnectionsLimit {
		writeError(w, 502, "connection_catalog_limit")
		return
	}
	if !current() || r.Context().Err() != nil {
		writeError(w, 409, "connection_authority_changed")
		return
	}
	writeJSON(w, 200, result)
}
func (s *Server) commonHTTPConnections(w http.ResponseWriter, r *http.Request, owner string, status bool) {
	cursor, ok := connectionReadQuery(r, status)
	if !ok {
		writeError(w, 400, "invalid_connection_query")
		return
	}
	p, token, err := s.runtimeProfile(owner, r.PathValue("runtime"))
	if err != nil {
		writeError(w, 503, "connection_provider_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	runtime, err := s.runtimeHTTPDescribe(r, p, token, g)
	if err != nil {
		writeError(w, 502, "connection_provider_unavailable")
		return
	}
	serveRemoteConnections(w, r, runtime, cursor, status, func() bool { return s.sessionAccessCurrent(r, g) && s.runtimeProfileCurrent(p, token) },
		func(path, cursor string) (int, []byte, error) {
			return s.runtimeHTTPRequest(r.Context(), p, token, "GET", path, cursor, nil)
		})
}
func (s *Server) commonPeerConnections(w http.ResponseWriter, r *http.Request, owner string, status bool) {
	selected := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if selected.peer.ID == "local" {
		s.commonConnections(w, r, owner, status)
		return
	}
	cursor, ok := connectionReadQuery(r, status)
	if !ok {
		writeError(w, 400, "invalid_connection_query")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	code, raw, err := s.commonPeerRequest(r.Context(), selected, "GET", "/session-access/v1", "", nil)
	if err != nil || code != 200 {
		writeError(w, 502, "peer_api_unavailable")
		return
	}
	root, err := decodeCommonPeerDescription(raw, selected)
	if err != nil {
		writeError(w, 502, "peer_contract_unavailable")
		return
	}
	var runtime *commonRuntime
	for _, row := range root.Runtimes {
		if row.RuntimeID == r.PathValue("runtime") {
			value := row
			runtime = &value
			break
		}
	}
	if runtime == nil {
		writeError(w, 404, "runtime_not_found")
		return
	}
	serveRemoteConnections(w, r, *runtime, cursor, status, func() bool { return s.commonPeerCurrent(r) },
		func(path, cursor string) (int, []byte, error) {
			return s.commonPeerRequest(r.Context(), selected, "GET", path, cursor, nil)
		})
}
