package httpapi

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

type commonConnectionEndpoint struct {
	Hostname  string `json:"hostname"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	Transport string `json:"transport"`
}
type commonConnection struct {
	ID                  string                     `json:"id"`
	Kind                string                     `json:"kind"`
	DisplayName         string                     `json:"display_name"`
	Selection           protocol.ResourceSelection `json:"selection"`
	Endpoint            commonConnectionEndpoint   `json:"endpoint"`
	DefaultCredentialID string                     `json:"default_credential_id"`
	Reachability        string                     `json:"reachability"`
}
type commonCredentialReference struct {
	Selection      protocol.ResourceSelection `json:"selection"`
	ID             string                     `json:"id"`
	Kind           string                     `json:"kind"`
	DisplayName    string                     `json:"display_name"`
	Algorithm      string                     `json:"algorithm"`
	RequiresUnlock bool                       `json:"requires_unlock"`
	Availability   string                     `json:"availability"`
}
type commonConnectionPage struct {
	CatalogRevision string                      `json:"catalog_revision"`
	Contract        string                      `json:"contract"`
	Connections     []commonConnection          `json:"connections"`
	Credentials     []commonCredentialReference `json:"credential_refs"`
	NextCursor      *string                     `json:"next_cursor"`
	ObservedAtMS    int64                       `json:"observed_at_ms"`
	ReceivedAtMS    int64                       `json:"received_at_ms,omitempty"`
}
type commonConnectionResult struct {
	CatalogRevision string           `json:"catalog_revision"`
	Contract        string           `json:"contract"`
	Connection      commonConnection `json:"connection"`
	ObservedAtMS    int64            `json:"observed_at_ms"`
	ReceivedAtMS    int64            `json:"received_at_ms,omitempty"`
}

func commonConnectionText(value string, maximum int, empty bool) bool {
	if !utf8.ValidString(value) || len(value) > maximum || !empty && value == "" {
		return false
	}
	for _, c := range value {
		if unicode.IsControl(c) {
			return false
		}
	}
	return true
}
func boundedConnectionLabel(value string) string {
	if len(value) > 512 {
		value = value[:512]
		for !utf8.ValidString(value) {
			value = value[:len(value)-1]
		}
	}
	return value
}
func (s *Server) commonConnectionsSnapshot(owner string, g serverGrant) ([]commonConnection, []commonCredentialReference, string, error) {
	var hosts hostsConfig
	var keys keysConfig
	version, err := s.store.ReadConfigSnapshot(map[string]any{"hosts.yaml": &hosts, "keys.yaml": &keys})
	if err != nil {
		return nil, nil, "", errors.New("connection_catalog_unavailable")
	}
	return s.commonConnectionsSnapshotFrom(owner, g, hosts, keys, version)
}
func (s *Server) commonConnectionsSnapshotFrom(owner string, g serverGrant, hosts hostsConfig, keys keysConfig, version string) ([]commonConnection, []commonCredentialReference, string, error) {
	catalog, err := s.savedConnectionCatalogFrom(owner, hosts, keys, version)
	if err != nil {
		return nil, nil, "", errors.New("connection_catalog_unavailable")
	}
	runtime, err := s.commonTerminalRuntime(owner, g)
	if err != nil {
		return nil, nil, "", err
	}
	epoch, err := s.nativeSessionHash("cooperating-authority-epoch/v1", g, serverCredential(g.TokenEnv, g.Credential))
	if err != nil {
		return nil, nil, "", err
	}
	revision, err := s.nativeSessionHash("cooperating-connection-catalog/v1", g, serverCredential(g.TokenEnv, g.Credential), runtime, version, catalog.Revision)
	if err != nil {
		return nil, nil, "", err
	}
	rows := []commonConnection{}
	for _, host := range catalog.Hosts {
		incarnation, err := s.nativeSessionHash("cooperating-connection-incarnation/v1", runtime.Owner, host.ID, version)
		if err != nil {
			return nil, nil, "", err
		}
		selected := protocol.ResourceSelection{Contract: protocol.ResourceContract, AuthorityID: runtime.AuthorityID, AuthorityEpoch: epoch,
			HostID: runtime.HostID, RuntimeID: runtime.RuntimeID, RuntimeIncarnation: runtime.RuntimeIncarnation, Owner: runtime.Owner,
			ResourceKind: "connection", ResourceID: host.ID, ResourceIncarnation: incarnation, Revision: revision, ExpiresAtMS: time.Now().Add(30 * time.Second).UnixMilli()}
		if selected.Validate() != nil {
			return nil, nil, "", errors.New("connection_identity_unavailable")
		}
		label := host.Hostname + ":" + strconv.Itoa(host.Port)
		if host.Username != "" {
			label = host.Username + "@" + label
		}
		rows = append(rows, commonConnection{ID: host.ID, Kind: "saved-connection", DisplayName: boundedConnectionLabel(label),
			Selection: selected, Endpoint: commonConnectionEndpoint{host.Hostname, host.Port, host.Username, host.Transport},
			DefaultCredentialID: host.KeyID, Reachability: "unknown"})
	}
	references := []commonCredentialReference{}
	for _, key := range catalog.Keys {
		incarnation, err := s.nativeSessionHash("cooperating-credential-incarnation/v1", runtime.Owner, key.ID, version)
		if err != nil {
			return nil, nil, "", err
		}
		selected := protocol.ResourceSelection{Contract: protocol.ResourceContract, AuthorityID: runtime.AuthorityID, AuthorityEpoch: epoch,
			HostID: runtime.HostID, RuntimeID: runtime.RuntimeID, RuntimeIncarnation: runtime.RuntimeIncarnation, Owner: runtime.Owner,
			ResourceKind: "credential", ResourceID: key.ID, ResourceIncarnation: incarnation, Revision: revision, ExpiresAtMS: time.Now().Add(30 * time.Second).UnixMilli()}
		if selected.Validate() != nil {
			return nil, nil, "", errors.New("credential_identity_unavailable")
		}
		references = append(references, commonCredentialReference{Selection: selected, ID: key.ID, Kind: "ssh-key", DisplayName: key.Description,
			Algorithm: key.Type, RequiresUnlock: key.Encrypted, Availability: "unknown"})
	}
	return rows, references, revision, nil
}
func (s *Server) commonConnections(w http.ResponseWriter, r *http.Request, owner string, status bool) {
	if r.PathValue("runtime") != terminalRuntimeID {
		s.commonHTTPConnections(w, r, owner, status)
		return
	}
	cursor, ok := connectionReadQuery(r, status)
	if !ok || status && (r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("id"))) {
		writeError(w, 400, "invalid_connection_query")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	rows, credentials, revision, err := s.commonConnectionsSnapshot(owner, g)
	if err != nil {
		writeError(w, 503, "connection_catalog_unavailable")
		return
	}
	var result any
	if status {
		var found *commonConnection
		for i := range rows {
			if rows[i].ID == r.PathValue("id") {
				found = &rows[i]
				break
			}
		}
		if found == nil {
			writeError(w, 404, "connection_not_found")
			return
		}
		result = commonConnectionResult{CatalogRevision: revision, Contract: protocol.Contract, Connection: *found, ObservedAtMS: time.Now().UnixMilli()}
	} else {
		offset, maximum := 0, max(len(rows), len(credentials))
		if cursor != "" {
			raw, decodeErr := base64.RawURLEncoding.DecodeString(cursor)
			var selected nativeSessionCursor
			seal := ""
			if decodeErr == nil {
				decodeErr = json.Unmarshal(raw, &selected)
			}
			if decodeErr == nil {
				seal, decodeErr = s.nativeSessionHash("cooperating-connection-page/v1", g, serverCredential(g.TokenEnv, g.Credential), owner, selected.Offset, revision)
			}
			if decodeErr != nil || selected.Offset < 100 || selected.Offset%100 != 0 || selected.Offset >= maximum || selected.Membership != revision || !hmac.Equal([]byte(seal), []byte(selected.Seal)) {
				writeError(w, 409, "connection_catalog_changed")
				return
			}
			offset = selected.Offset
		}
		page := commonConnectionPage{CatalogRevision: revision, Contract: protocol.Contract, Connections: rows[min(offset, len(rows)):min(offset+100, len(rows))],
			Credentials: credentials[min(offset, len(credentials)):min(offset+100, len(credentials))], ObservedAtMS: time.Now().UnixMilli()}
		if offset+100 < maximum {
			seal, err := s.nativeSessionHash("cooperating-connection-page/v1", g, serverCredential(g.TokenEnv, g.Credential), owner, offset+100, revision)
			if err != nil {
				writeError(w, 503, "connection_identity_unavailable")
				return
			}
			encoded, _ := json.Marshal(nativeSessionCursor{Offset: offset + 100, Membership: revision, Seal: seal})
			next := base64.RawURLEncoding.EncodeToString(encoded)
			page.NextCursor = &next
		}
		result = page
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	encoded, err := json.Marshal(result)
	if err != nil || len(encoded) > savedConnectionsLimit {
		writeError(w, 503, "connection_catalog_limit")
		return
	}
	writeJSON(w, 200, result)
}

func commonConnectionCapabilities(base, native []string, g serverGrant) []string {
	for _, capability := range []string{"connection.list", "connection.open", "operation.read"} {
		if g.Scopes.has(capability) && containsCapability(native, capability) {
			base = append(base, capability)
		}
	}
	return base
}
