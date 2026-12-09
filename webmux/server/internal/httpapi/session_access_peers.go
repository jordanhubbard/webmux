package httpapi

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

type commonPeerSelectionKey struct{}

type peerDescriptionError struct{ status int }

func (e peerDescriptionError) Error() string { return "peer description rejected" }

// Never expose a receiver body (which may contain private runtime details).
// Authorization failures are actionable and distinct from transport failure.
func writePeerDescriptionError(w http.ResponseWriter, code int, err error) {
	var rejected peerDescriptionError
	if errors.As(err, &rejected) {
		code, err = rejected.status, nil
	}
	if err == nil {
		switch code {
		case 401, 403:
			writeError(w, 403, "peer_authorization_refused: verify the native session grant scopes and runtime audiences in Manage servers")
			return
		case 404, 501:
			writeError(w, 501, "peer_session_api_unsupported")
			return
		case 503:
			writeError(w, 503, "peer_runtime_unavailable")
			return
		}
	}
	writeError(w, 502, "peer_api_unavailable")
}

type commonPeerSelection struct {
	peer     serverPeer
	token    string
	grant    serverGrant
	revision string
}
type commonPeerView struct {
	ID              string   `json:"id"`
	ConfiguredName  string   `json:"configured_name"`
	PeerSelection   string   `json:"peer_selection"`
	Enrolled        bool     `json:"session_access_enrolled"`
	CredentialReady bool     `json:"credential_ready"`
	Runtimes        []string `json:"runtime_audiences"`
	Reachability    string   `json:"reachability"`
}

func validSessionPeerAccess(p serverPeer) bool {
	if (p.SessionTokenEnv != "" || p.SessionCredential != "") &&
		(p.SessionOwner == "" || !validServerCredential(p.SessionTokenEnv, p.SessionCredential)) {
		return false
	}
	empty := p.SessionOwner == "" && p.SessionPrincipal == (protocol.Principal{}) && p.SessionRuntimes == ""
	if empty {
		return true
	}
	if p.SessionOwner == "" || len(p.SessionOwner) > 256 || !p.SessionPrincipal.Valid() ||
		p.SessionRuntimes == "" || !p.SessionRuntimes.valid() || len(p.SessionRuntimes.values()) > 16 {
		return false
	}
	for _, id := range p.SessionRuntimes.values() {
		if id == "local" || id == "all" {
			return false
		}
	}
	return true
}
func (s *Server) commonPeer(owner, id string, g serverGrant) (serverPeer, string, error) {
	if id == "local" {
		runtime, err := s.commonTerminalRuntime(owner, g)
		if err != nil {
			return serverPeer{}, "", err
		}
		return serverPeer{ID: "local", Name: runtime.DisplayName, SessionOwner: owner, SessionPrincipal: runtime.Owner, SessionRuntimes: g.Runtimes}, "", nil
	}
	if !federationID.MatchString(id) || id == "all" {
		return serverPeer{}, "", errors.New("peer_not_found")
	}
	p, _, err := s.configuredPeer(id)
	if err != nil && p.ID != id || p.ExpectedNodeID != "" && p.Identity == (nodeIdentity{}) {
		return p, "", errors.New("peer_not_found")
	}
	token := sessionPeerCredential(p)
	if p.SessionOwner != "" && p.SessionOwner != owner {
		return serverPeer{}, "", errors.New("peer_not_found")
	}
	if p.SessionOwner != owner || !p.SessionPrincipal.Valid() || p.SessionRuntimes == "" {
		return p, token, errors.New("peer_session_enrollment_required")
	}
	if !validSavedCredential(token) {
		return p, "", errors.New("peer_credential_unavailable")
	}
	return p, token, nil
}
func (s *Server) commonPeerRevision(g serverGrant, p serverPeer, token string) (string, error) {
	return s.nativeSessionHash("cooperating-peer-selection/v1", g, serverCredential(g.TokenEnv, g.Credential),
		p, p.URL, p.CredentialEpoch, p.SessionOwner, p.SessionPrincipal, p.SessionRuntimes, token)
}
func (s *Server) commonPeerCurrent(r *http.Request) bool {
	selected, ok := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if !ok || !s.sessionAccessCurrent(r, selected.grant) {
		return false
	}
	current, token, err := s.commonPeer(selected.grant.Owner, selected.peer.ID, selected.grant)
	return err == nil && current == selected.peer && token == selected.token
}
func (s *Server) commonPeerInbound(next authenticatedHandler, scope string, runtime bool) http.Handler {
	return s.sessionAccessInbound(func(w http.ResponseWriter, r *http.Request, owner string) {
		g := r.Context().Value(federationContextKey{}).(serverGrant)
		p, token, err := s.commonPeer(owner, r.PathValue("peer"), g)
		if err != nil {
			code := 503
			if err.Error() == "peer_not_found" {
				code = 404
			}
			writeError(w, code, err.Error())
			return
		}
		if runtime && !p.SessionRuntimes.has(r.PathValue("runtime")) {
			writeError(w, 403, "peer_runtime_not_granted")
			return
		}
		headers := r.Header.Values("X-Peer-Selection")
		if len(headers) == 0 {
			writeError(w, 428, "fresh_peer_selection_required")
			return
		}
		revision, err := s.commonPeerRevision(g, p, token)
		if err != nil {
			writeError(w, 503, "peer_identity_unavailable")
			return
		}
		if len(headers) != 1 || len(headers[0]) != 64 || !hmac.Equal([]byte(headers[0]), []byte(revision)) {
			writeError(w, 409, "peer_selection_changed")
			return
		}
		selected := commonPeerSelection{peer: p, token: token, grant: g, revision: revision}
		next(w, r.WithContext(context.WithValue(r.Context(), commonPeerSelectionKey{}, selected)), owner)
	}, scope, runtime)
}
func (s *Server) commonPeers(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_peer_query")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	directory, err := s.serverDirectory()
	if err != nil {
		writeError(w, 503, "peer_directory_unavailable")
		return
	}
	local, _, err := s.commonPeer(owner, "local", g)
	if err != nil {
		writeError(w, 503, "local_identity_unavailable")
		return
	}
	peers := append([]serverPeer{local}, directory.Servers...)
	views := []commonPeerView{}
	for _, p := range peers {
		if p.SessionOwner != "" && p.SessionOwner != owner {
			continue
		}
		token := ""
		if p.ID != "local" {
			token = sessionPeerCredential(p)
		}
		revision, err := s.commonPeerRevision(g, p, token)
		if err != nil {
			writeError(w, 503, "peer_identity_unavailable")
			return
		}
		audiences := []string{}
		for _, runtime := range p.SessionRuntimes.values() {
			if g.Runtimes.has(runtime) {
				audiences = append(audiences, runtime)
			}
		}
		enrolled := p.SessionOwner == owner && p.SessionPrincipal.Valid() && p.SessionRuntimes != ""
		views = append(views, commonPeerView{ID: p.ID, ConfiguredName: p.Name, PeerSelection: revision, Enrolled: enrolled,
			CredentialReady: p.ID == "local" || validSavedCredential(token), Runtimes: audiences, Reachability: "unknown"})
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "peers": views, "observed_at_ms": time.Now().UnixMilli()})
}
func (s *Server) commonPeerRequest(ctx context.Context, selected commonPeerSelection, method, path, cursor string, body []byte) (int, []byte, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	if selected.peer.Identity != (nodeIdentity{}) {
		transport.DialTLSContext = s.nodePeerDialer(selected.peer, selected.token)
	}
	return s.commonFixedRequest(ctx, selected.peer.URL, nodeScopeHeaders(selected.peer, selected.token), transport, method, path, cursor, body)
}
func (s *Server) commonPeerRequestQuery(ctx context.Context, selected commonPeerSelection, method, path, query string, body []byte) (int, []byte, error) {
	if query != "" && query != "kind=connection.open" {
		return 0, nil, errors.New("invalid_operation_query")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if selected.peer.Identity != (nodeIdentity{}) {
		transport.DialTLSContext = s.nodePeerDialer(selected.peer, selected.token)
	}
	return s.commonFixedRequestQuery(ctx, selected.peer.URL, nodeScopeHeaders(selected.peer, selected.token), transport, method, path, query, body)
}
func commonPeerCapabilities(native []string, g serverGrant) []string {
	result := []string{}
	for _, cap := range commonCapabilities(native, g) {
		if cap == "session.list" || cap == "session.status" || cap == "session.activity" || cap == "session.message" || cap == "session.create" || cap == "session.reviews" || cap == "session.respond" {
			result = append(result, cap)
		}
	}
	// Only typed native receivers advertise these capabilities. Generic HTTP
	// runtime adapters do not yet implement native review forwarding.
	for _, pair := range [][2]string{{"session.items", "session.read"}, {"session.create", "session.create"}, {"session.reviews", "session.read"}, {"session.respond", "session.respond"}} {
		if containsCapability(native, pair[0]) && g.Scopes.has(pair[1]) {
			result = append(result, pair[0])
		}
	}
	for _, cap := range terminalCapabilities(g) {
		if (cap == "terminal.observe" || cap == "terminal.input") && containsCapability(native, cap) {
			result = append(result, cap)
		}
	}
	return result
}
func validCommonRuntime(runtime commonRuntime) bool {
	return protocol.ValidOpaqueID(runtime.AuthorityID) && protocol.ValidOpaqueID(runtime.HostID) &&
		protocol.ValidOpaqueID(runtime.RuntimeID) && protocol.ValidOpaqueID(runtime.RuntimeIncarnation) &&
		runtime.Owner.Valid() && runtime.Owner.AuthorityID == runtime.AuthorityID &&
		(runtime.AuthenticatedPrincipal == nil || runtime.AuthenticatedPrincipal.Valid() && runtime.AuthenticatedPrincipal.AuthorityID == runtime.AuthorityID) &&
		runtime.Kind != "" && len(runtime.Kind) <= 128 && len(runtime.DisplayName) <= 512 && len(runtime.Capabilities) <= 16
}

type commonPeerDescription struct {
	Contract      string              `json:"contract"`
	Runtimes      []commonRuntime     `json:"runtimes"`
	Principal     protocol.Principal  `json:"authenticated_principal"`
	Capabilities  []string            `json:"capabilities"`
	RuntimeErrors []map[string]string `json:"runtime_errors"`
	ObservedAtMS  int64               `json:"observed_at_ms"`
}

func (s *Server) commonPeerDescribe(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_peer_query")
		return
	}
	selected := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if selected.peer.ID == "local" {
		s.commonDescribe(w, r, owner)
		return
	}
	code, raw, err := s.commonPeerRequest(r.Context(), selected, "GET", "/session-access/v1", "", nil)
	if err != nil || code != 200 {
		writePeerDescriptionError(w, code, err)
		return
	}
	result, err := decodeCommonPeerDescription(raw, selected)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	writeJSON(w, 200, result)
}
func sanitizePeerRuntimeErrors(values []map[string]string, selected commonPeerSelection) []map[string]string {
	result := []map[string]string{}
	if len(values) > 32 {
		return []map[string]string{{"runtime_id": "configured", "error": "provider_contract_unavailable"}}
	}
	for _, value := range values {
		id := value["runtime_id"]
		if id != "configured" && (!selected.grant.Runtimes.has(id) || !selected.peer.SessionRuntimes.has(id)) {
			continue
		}
		code := value["error"]
		switch code {
		case "provider_unavailable", "provider_identity_changed", "provider_credential_unavailable", "provider_configuration_unavailable", "runtime_unavailable":
		default:
			code = "runtime_unavailable"
		}
		result = append(result, map[string]string{"runtime_id": id, "error": code})
	}
	return result
}
func (s *Server) registerCommonPeers(mux *router) {
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/activity", s.commonPeerInbound(s.commonPeerActivity, "session.read", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/items", s.commonPeerInbound(s.commonPeerItems, "session.read", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/reviews", s.commonPeerInbound(s.commonPeerReviews, "session.read", true))
	mux.Handle("POST /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/reviews/{review}/response", s.commonPeerInbound(s.commonPeerReviews, "session.respond", true))
	mux.Handle("POST /session-access/v1/peers/{peer}/runtimes/{runtime}/connections/{id}/open", s.commonPeerInbound(s.commonPeerConnectionOpen, "connection.open", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/connections", s.commonPeerInbound(func(w http.ResponseWriter, r *http.Request, owner string) {
		s.commonPeerConnections(w, r, owner, false)
	}, "connection.list", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/connections/{id}", s.commonPeerInbound(func(w http.ResponseWriter, r *http.Request, owner string) { s.commonPeerConnections(w, r, owner, true) }, "connection.list", true))

	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/terminal", s.commonPeerInbound(s.commonPeerTerminal, "terminal.observe", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/creations/{request}", s.commonPeerInbound(s.commonPeerCreateReceipt, "operation.read", true))
	mux.Handle("POST /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions", s.commonPeerInbound(s.commonPeerCreate, "session.create", true))
	mux.Handle("POST /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}/messages", s.commonPeerInbound(s.commonPeerMessage, "session.message", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/operations/{request}", s.commonPeerInbound(s.commonPeerReceipt, "session.read|operation.read", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions", s.commonPeerInbound(func(w http.ResponseWriter, r *http.Request, owner string) { s.commonPeerRead(w, r, owner, false) }, "session.read", true))
	mux.Handle("GET /session-access/v1/peers/{peer}/runtimes/{runtime}/sessions/{id}", s.commonPeerInbound(func(w http.ResponseWriter, r *http.Request, owner string) { s.commonPeerRead(w, r, owner, true) }, "session.read", true))

	mux.Handle("GET /session-access/v1/peers", s.sessionAccessInbound(s.commonPeers, "fleet.read", false))
	mux.Handle("GET /session-access/v1/peers/{peer}", s.commonPeerInbound(s.commonPeerDescribe, "fleet.read", false))
}

func decodeCommonPeerDescription(raw []byte, selected commonPeerSelection) (commonPeerDescription, error) {
	var decoded commonPeerDescription
	fail := func() (commonPeerDescription, error) {
		return commonPeerDescription{}, errors.New("peer_contract_or_identity_unavailable")
	}
	if json.Unmarshal(raw, &decoded) != nil || decoded.Contract != protocol.Contract ||
		decoded.Principal != selected.peer.SessionPrincipal || decoded.Runtimes == nil || len(decoded.Runtimes) > 32 {
		return fail()
	}
	projected := commonPeerDescription{Contract: protocol.Contract, Principal: decoded.Principal, Runtimes: []commonRuntime{},
		Capabilities: []string{"fleet.read"}, RuntimeErrors: sanitizePeerRuntimeErrors(decoded.RuntimeErrors, selected), ObservedAtMS: time.Now().UnixMilli()}
	seen := map[string]bool{}
	caps := map[string]bool{"fleet.read": true}
	for _, runtime := range decoded.Runtimes {
		if seen[runtime.RuntimeID] || !validCommonRuntime(runtime) {
			return fail()
		}
		seen[runtime.RuntimeID] = true
		if !selected.grant.Runtimes.has(runtime.RuntimeID) || !selected.peer.SessionRuntimes.has(runtime.RuntimeID) {
			continue
		}
		runtime.Capabilities = commonConnectionCapabilities(commonPeerCapabilities(runtime.Capabilities, selected.grant), runtime.Capabilities, selected.grant)
		projected.Runtimes = append(projected.Runtimes, runtime)
		for _, cap := range runtime.Capabilities {
			if !caps[cap] {
				caps[cap] = true
				projected.Capabilities = append(projected.Capabilities, cap)
			}
		}
	}
	sort.Strings(projected.Capabilities)
	return projected, nil
}

func (s *Server) commonPeerRead(w http.ResponseWriter, r *http.Request, owner string, status bool) {
	r = withCatalogCoverage(r)
	selected := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if selected.peer.ID == "local" {
		if status {
			s.commonTerminalStatus(w, r, owner)
		} else {
			s.commonTerminalSessions(w, r, owner)
		}
		return
	}
	cursor, ok := nativeSessionQuery(r)
	if !ok || !protocol.ValidOpaqueID(r.PathValue("runtime")) ||
		status && (r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("id"))) {
		writeError(w, 400, "invalid_session_query")
		return
	}
	timeout := 10 * time.Second
	if !status {
		timeout = commonCatalogForwardTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	r = r.WithContext(ctx)
	code, raw, err := s.commonPeerRequest(r.Context(), selected, "GET", "/session-access/v1", "", nil)
	if err != nil || code != 200 {
		writePeerDescriptionError(w, code, err)
		return
	}
	description, err := decodeCommonPeerDescription(raw, selected)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	var runtime *commonRuntime
	for _, candidate := range description.Runtimes {
		if candidate.RuntimeID == r.PathValue("runtime") {
			value := candidate
			runtime = &value
			break
		}
	}
	if runtime == nil {
		writeError(w, 404, "runtime_not_found")
		return
	}
	capability := "session.list"
	path := runtimeBasePath(runtime.RuntimeID) + "/sessions"
	if status {
		capability = "session.status"
		path += "/" + url.PathEscape(r.PathValue("id"))
	}
	if !containsCapability(runtime.Capabilities, capability) {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	code, raw, err = s.commonPeerRequest(r.Context(), selected, "GET", path, cursor, nil)
	if err != nil || code != 200 {
		if code == 401 || code == 403 || code == 404 || code == 409 {
			writeError(w, code, "peer_read_rejected")
			return
		}
		writeError(w, 502, "peer_api_unavailable")
		return
	}
	var projected any
	if status {
		var body struct {
			Contract     string        `json:"contract"`
			Session      commonSession `json:"session"`
			ObservedAtMS int64         `json:"observed_at_ms"`
			ReceivedAtMS int64         `json:"received_at_ms"`
		}
		if json.Unmarshal(raw, &body) != nil || body.Contract != protocol.Contract || body.Session.ID != r.PathValue("id") ||
			!commonPeerRow(&body.Session, *runtime, selected.grant) {
			writeError(w, 502, "peer_contract_unavailable")
			return
		}
		body.ReceivedAtMS = time.Now().UnixMilli()
		projected = body
	} else {
		var body struct {
			Contract     string           `json:"contract"`
			Sessions     []commonSession  `json:"sessions"`
			Coverage     *catalogCoverage `json:"coverage,omitempty"`
			NextCursor   *string          `json:"next_cursor"`
			ObservedAtMS int64            `json:"observed_at_ms"`
			ReceivedAtMS int64            `json:"received_at_ms"`
		}
		if json.Unmarshal(raw, &body) != nil || body.Contract != protocol.Contract || body.Sessions == nil ||
			!catalogCoverageAllowed(r, body.Coverage) || len(body.Sessions) > 100 || body.NextCursor != nil && len(*body.NextCursor) > 512 {
			writeError(w, 502, "peer_contract_unavailable")
			return
		}
		seen := map[string]bool{}
		for i := range body.Sessions {
			row := &body.Sessions[i]
			if seen[row.ID] || !commonPeerRow(row, *runtime, selected.grant) {
				writeError(w, 502, "peer_contract_unavailable")
				return
			}
			seen[row.ID] = true
		}
		body.ReceivedAtMS = time.Now().UnixMilli()
		projected = body
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	writeJSON(w, 200, projected)
}
