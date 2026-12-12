package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/auth"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

// Federation configuration is administrator-managed. Read APIs never return
// credentials. Each inbound credential selects exactly one local session owner.
type serverPeer struct {
	// Native session access may use a narrower grant than fleet coordination.
	// Empty fields retain compatibility with a single shared credential.
	SessionTokenEnv          string             `yaml:"session_token_env,omitempty" json:"-"`
	SessionCredential        string             `yaml:"session_credential,omitempty" json:"-"`
	SessionOwner             string             `yaml:"session_owner,omitempty" json:"session_owner,omitempty"`
	SessionPrincipal         protocol.Principal `yaml:"session_principal,omitempty" json:"session_principal,omitempty"`
	SessionRuntimes          sessionGrantSet    `yaml:"session_runtimes,omitempty" json:"session_runtimes,omitempty"`
	SavedConnections         bool               `yaml:"saved_connections,omitempty" json:"saved_connections,omitempty"`
	CredentialEpoch          string             `yaml:"credential_epoch,omitempty" json:"-"`
	CoordinationHandoff      bool               `yaml:"coordination_handoff,omitempty" json:"coordination_handoff,omitempty"`
	CoordinationWork         bool               `yaml:"coordination_work,omitempty" json:"coordination_work,omitempty"`
	CoordinationReservations bool               `yaml:"coordination_reservations,omitempty" json:"coordination_reservations,omitempty"`
	CoordinationMessages     bool               `yaml:"coordination_messages,omitempty" json:"coordination_messages,omitempty"`
	CoordinationOwner        string             `yaml:"coordination_owner,omitempty" json:"coordination_owner,omitempty"`
	ID                       string             `yaml:"id" json:"id"`
	Name                     string             `yaml:"name" json:"name"`
	URL                      string             `yaml:"url" json:"-"`
	TokenEnv                 string             `yaml:"token_env,omitempty" json:"-"`
	Credential               string             `yaml:"credential,omitempty" json:"-"`
	AllowHTTP                bool               `yaml:"allow_http" json:"-"`
	ExpectedNodeID           string             `yaml:"expected_node_id,omitempty" json:"expected_node_id,omitempty"`
	Identity                 nodeIdentity       `yaml:"identity,omitempty" json:"identity"`
	DiscoveredAddress        string             `yaml:"discovered_address,omitempty" json:"-"`
}
type serverGrant struct {
	Presentation             presentationGrantPolicy `yaml:"presentation,omitempty" json:"presentation,omitempty,omitzero"`
	Scopes                   sessionGrantSet         `yaml:"scopes,omitempty" json:"scopes,omitempty"`
	Runtimes                 sessionGrantSet         `yaml:"runtimes,omitempty" json:"runtimes,omitempty"`
	Kind                     string                  `yaml:"kind,omitempty" json:"kind,omitempty"`
	NativeBridge             bool                    `yaml:"native_bridge,omitempty" json:"native_bridge,omitempty"`
	ExpiresAt                string                  `yaml:"expires_at,omitempty" json:"expires_at,omitempty"`
	SavedConnections         bool                    `yaml:"saved_connections,omitempty" json:"saved_connections,omitempty"`
	CredentialSharing        bool                    `yaml:"credential_sharing,omitempty" json:"credential_sharing,omitempty"`
	CredentialEpoch          string                  `yaml:"credential_epoch,omitempty" json:"-"`
	CoordinationHandoff      bool                    `yaml:"coordination_handoff,omitempty" json:"coordination_handoff,omitempty"`
	CoordinationWork         bool                    `yaml:"coordination_work,omitempty" json:"coordination_work,omitempty"`
	CoordinationReservations bool                    `yaml:"coordination_reservations,omitempty" json:"coordination_reservations,omitempty"`
	CoordinationMessages     bool                    `yaml:"coordination_messages,omitempty" json:"coordination_messages,omitempty"`
	SourceNode               string                  `yaml:"source_node_id,omitempty" json:"source_node_id,omitempty"`
	SourceOwner              string                  `yaml:"source_owner,omitempty" json:"source_owner,omitempty"`
	Coordination             bool                    `yaml:"coordination,omitempty" json:"coordination,omitempty"`
	ID                       string                  `yaml:"id"`
	Owner                    string                  `yaml:"owner"`
	TokenEnv                 string                  `yaml:"token_env,omitempty"`
	Credential               string                  `yaml:"credential,omitempty" json:"-"`
}
type serverDirectory struct {
	Version int           `yaml:"version"`
	Servers []serverPeer  `yaml:"servers"`
	Grants  []serverGrant `yaml:"grants"`
}

var federationID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (s *Server) serverDirectory() (serverDirectory, error) {
	var d serverDirectory
	err := s.store.ReadConfig("servers.yaml", &d)
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	return d, validateServerDirectory(d)
}

func validateServerDirectory(d serverDirectory) error {
	if d.Version != 1 {
		return errors.New("servers.yaml requires version: 1")
	}
	if len(d.Servers) > 32 || len(d.Grants) > 32 {
		return errors.New("server directory permits at most 32 peers and 32 grants")
	}
	seen := map[string]bool{"local": true, "all": true}
	identities := map[nodeIdentity]bool{}
	for _, p := range d.Servers {
		if !validSessionPeerAccess(p) {
			return errors.New("invalid owner-bound common session peer enrollment")
		}
		u, err := url.Parse(p.URL)
		if !federationID.MatchString(p.ID) || seen[p.ID] || p.Name == "" || !validServerCredential(p.TokenEnv, p.Credential) || err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "https" && !(u.Scheme == "http" && p.AllowHTTP)) {
			return errors.New("invalid server directory entry (unique ID, name, origin URL and credential or token_env required; HTTP requires allow_http)")
		}
		if (p.CoordinationMessages || p.CoordinationReservations || p.CoordinationWork || p.CoordinationHandoff) && p.CoordinationOwner == "" {
			return errors.New("coordination messages require a local coordination account mapping")
		}
		if p.CoordinationOwner != "" && (len(p.CoordinationOwner) > 256 || strings.ContainsFunc(p.CoordinationOwner, unicode.IsControl) || p.Identity == (nodeIdentity{}) || u.Scheme != "https") {
			return errors.New("coordination requires an enrolled HTTPS peer and a local account mapping")
		}
		if p.ExpectedNodeID != "" && (!validNodeHex(p.ExpectedNodeID, 16) || u.Scheme != "https" || (p.Identity != (nodeIdentity{}) && p.ExpectedNodeID != p.Identity.NodeID)) {
			return errors.New("invalid expected node identity; use the selected HTTPS node or enter a manual connection")
		}
		if p.Identity != (nodeIdentity{}) && (!validNodePin(p.Identity) || u.Scheme != "https") {
			return errors.New("invalid pinned server identity; HTTPS is required")
		}
		if p.Identity != (nodeIdentity{}) {
			// Certificate renewals do not create a second node/account identity.
			for enrolled := range identities {
				if enrolled.NodeID == p.Identity.NodeID && enrolled.Owner == p.Identity.Owner {
					return errors.New("duplicate verified node and receiving account")
				}
			}
			identities[p.Identity] = true
		}
		if p.DiscoveredAddress != "" {
			if address, err := netip.ParseAddr(p.DiscoveredAddress); err != nil || !address.IsValid() || p.Identity == (nodeIdentity{}) {
				return errors.New("invalid discovered peer address")
			}
		}
		seen[p.ID] = true
	}
	seen = map[string]bool{}
	tokens := map[string]bool{}
	for _, g := range d.Grants {
		if !validServerGrantPurpose(g) {
			return errors.New("invalid server grant purpose or expiry")
		}
		if g.CredentialSharing && (!plane.ValidSenderScope(g.SourceNode, g.SourceOwner) || g.CredentialEpoch == "") {
			return errors.New("credential sharing requires a source node/account and independent enrollment generation")
		}

		if (g.CoordinationMessages || g.CoordinationReservations || g.CoordinationWork || g.CoordinationHandoff) && (!g.Coordination || !plane.ValidSenderScope(g.SourceNode, g.SourceOwner)) {
			return errors.New("coordination messages require summary permission and a source node/account binding")
		}
		token := serverCredential(g.TokenEnv, g.Credential)
		if !federationID.MatchString(g.ID) || seen[g.ID] || g.Owner == "" || !validServerCredential(g.TokenEnv, g.Credential) || (token != "" && tokens[token]) {
			return errors.New("invalid or duplicate server grant")
		}
		seen[g.ID] = true
		if token != "" {
			tokens[token] = true
		}
	}
	return nil
}
func (s *Server) federationAccess(w http.ResponseWriter, owner string) bool {
	c, err := auth.LoadConfig(s.store)
	if err != nil {
		s.internalError(w, err)
		return false
	}
	if c.Auth.Mode != "none" && !auth.IsAdmin(c.Auth.Users, owner) {
		writeError(w, 403, "Administrator access is required for connected servers")
		return false
	}
	return true
}
func (s *Server) federationOwnerAllowed(owner string) bool {
	c, err := auth.LoadConfig(s.store)
	return err == nil && federationAccountAllowed(c, owner)
}
func federationAccountAllowed(c auth.Config, owner string) bool {
	return (c.Auth.Mode == "none" && owner == "anonymous") || (c.Auth.Mode == "local" && c.HasUser(owner))
}
func (s *Server) federationGrant(r *http.Request) (serverGrant, bool) {
	d, err := s.serverDirectory()
	if err != nil {
		return serverGrant{}, false
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == r.Header.Get("Authorization") || len(token) < 32 {
		return serverGrant{}, false
	}
	for _, g := range d.Grants {
		expected := serverCredential(g.TokenEnv, g.Credential)
		if activeServerGrant(g, time.Now()) && len(expected) >= 32 && subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1 && s.federationOwnerAllowed(g.Owner) && s.nodeRequestScope(r, g) {
			return g, true
		}
	}
	return serverGrant{}, false
}

type federationContextKey struct{}

func (s *Server) federationInbound(next authenticatedHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g, ok := s.federationGrant(r)
		if !ok {
			writeError(w, 401, "Invalid server credential or owner grant")
			return
		}
		if serverGrantKind(g) == nativeBridgeGrantKind && r.Context().Value(nativeBridgeRouteKey{}) != true {
			writeError(w, 403, "Native bridge credentials require the scoped native bridge API")
			return
		}
		if serverGrantKind(g) == sessionClientGrantKind && r.Context().Value(sessionClientRouteKey{}) != true {
			writeError(w, 403, "Session client credentials require the scoped session API")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), federationContextKey{}, g)), g.Owner)
	})
}
func (s *Server) listServers(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	d, err := s.serverDirectory()
	if err != nil {
		s.internalError(w, err)
		return
	}
	peers := []serverPeer{{ID: "local", Name: s.name}}
	peers = append(peers, d.Servers...)
	writeJSON(w, 200, map[string]any{"version": 1, "servers": peers})
}
func (s *Server) peer(id string) (serverPeer, string, error) {
	peer, credential, err := s.configuredPeer(id)
	if err == nil && peer.ExpectedNodeID != "" && peer.Identity == (nodeIdentity{}) {
		return serverPeer{}, "", errors.New("Verify the selected node identity before accessing its sessions")
	}
	return peer, credential, err
}

// Enrollment alone can read a pending selection's grant for the TLS challenge.
// Ordinary peer consumers must pass through peer's explicit-verification gate.
func (s *Server) configuredPeer(id string) (serverPeer, string, error) {
	d, err := s.serverDirectory()
	if err != nil {
		return serverPeer{}, "", err
	}
	for _, p := range d.Servers {
		if p.ID == id {
			token := serverCredential(p.TokenEnv, p.Credential)
			if len(token) < 32 {
				return p, "", errors.New("Server credential is unavailable. Open Manage servers and update the credential (at least 32 characters), or configure its environment variable and restart the service")
			}
			return p, token, nil
		}
	}
	return serverPeer{}, "", errors.New("server is not configured")
}

// The proxy exposes only this fixed session contract, never general config,
// account, coordinator or arbitrary upstream paths. Redirects are not followed.
func (s *Server) proxyServer(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	id, action := r.PathValue("id"), r.PathValue("action")
	if action != "" && action != "messages" && action != "reconnect" {
		writeError(w, 404, "Unknown server action")
		return
	}
	if r.PathValue("server") == "local" {
		s.localFederationAction(w, r, owner)
		return
	}
	peer, token, err := s.nativeAwarePeer(r, r.PathValue("server"))
	if err != nil {
		writeError(w, 503, err.Error())
		return
	}
	target, _ := url.Parse(peer.URL)
	path := "/api/federation/sessions"
	if id != "" {
		if !federationID.MatchString(id) {
			writeError(w, 400, "Invalid session ID")
			return
		}
		path += "/" + id
	}
	if action != "" {
		path += "/" + action
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.Clone(ctx)
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var transport *http.Transport
	if peer.Identity != (nodeIdentity{}) {
		transport = http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil // Identity binding requires a direct end-to-end TLS connection.
		transport.ForceAttemptHTTP2 = false
		transport.DialTLSContext = s.nodePeerDialer(peer, token)
		defer transport.CloseIdleConnections()
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.URL.Path = path
			p.Out.URL.RawPath = ""
			p.Out.URL.RawQuery = ""
			p.Out.Header = nodeScopeHeaders(peer, token)
			p.Out.Header.Set("Content-Type", "application/json")
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			writeError(w, 502, "Connected server is unavailable")
		},
		ModifyResponse: func(r *http.Response) error {
			// Do not expose upstream cookies, authentication challenges or redirects.
			if r.StatusCode >= 300 && r.StatusCode < 400 {
				return errors.New("server redirect refused")
			}
			if r.StatusCode == 401 || r.StatusCode == 403 {
				r.StatusCode = 502
				_ = r.Body.Close()
				body := `{"error":"Peer rejected the credential. Open Manage servers and verify it matches an incoming grant and an existing session owner on the receiving server."}`
				r.Body = io.NopCloser(strings.NewReader(body))
				r.ContentLength = int64(len(body))
			}
			r.Header = http.Header{"Content-Type": {"application/json"}}
			return nil
		},
	}
	if transport != nil {
		proxy.Transport = transport
	}
	proxy.ServeHTTP(w, r)
}
func (s *Server) localFederationAction(w http.ResponseWriter, r *http.Request, owner string) {
	switch {
	case r.PathValue("action") == "messages":
		s.federationMessage(w, r, owner)
	case r.PathValue("action") == "reconnect":
		s.reconnectSession(w, r, owner)
	case r.PathValue("id") == "" && r.Method == "GET":
		s.listSessions(w, r, owner)
	case r.PathValue("id") == "" && r.Method == "POST":
		s.createSession(w, r, owner)
	default:
		writeError(w, 404, "Unknown server action")
	}
}
func (s *Server) federationMessage(w http.ResponseWriter, r *http.Request, owner string) {
	var body struct {
		Message string `json:"message"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(strings.TrimSpace(body.Message)) == 0 || len(body.Message) > 16*1024 || strings.ContainsFunc(body.Message, unicode.IsControl) {
		writeError(w, 400, "Message must be one nonempty line, at most 16 KiB, without terminal control sequences")
		return
	}
	current, err := s.sessions.Get(owner, r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err, "Cannot send message")
		return
	}
	if current.State != "connected" {
		writeError(w, 409, "Session is not connected; message was not queued")
		return
	}
	source := "local:" + owner
	if grant, ok := r.Context().Value(federationContextKey{}).(serverGrant); ok {
		source = grant.ID
	}
	// Bracketed paste keeps embedded punctuation in the input buffer; Enter is
	// explicit. This is terminal input admission, never a processing receipt.
	data := "\x1b[200~[WebMux " + source + "] " + body.Message + "\x1b[201~\r"
	if err := s.sessions.InputIfConnected(owner, current.ID, data); err != nil {
		writeError(w, 409, "Session input is unavailable; message was not queued")
		return
	}
	s.event(map[string]any{"type": "server_message_queued", "source": source, "owner": owner, "session_id": current.ID})
	writeJSON(w, 202, map[string]any{"queued": true, "processed": false, "session_id": current.ID, "source": source})
}
func (s *Server) registerFederation(mux *router) {
	mux.Handle("GET /api/federation/native-sessions", s.federationInbound(s.nativeSessions))
	mux.Handle("GET /api/federation/native-term/{id}", s.federationInbound(s.federatedNativeTerminal))
	mux.Handle("POST /api/federation/saved-sessions", s.federationInbound(s.createSavedSSH))
	mux.Handle("GET /api/servers/{server}/saved-connections", s.protected(false, s.proxySavedConnections))
	mux.Handle("GET /api/federation/saved-connections", s.federationInbound(s.listSavedConnections))
	mux.Handle("POST "+coordinationMessagesPath, s.federationInbound(s.exchangeCoordinationMessage))
	mux.Handle("POST "+coordinationOwnerMessagesPath, s.federationInbound(s.exchangeOwnerMessage))
	mux.Handle("POST "+coordinationWorkPath, s.federationInbound(s.exchangePeerWork))
	mux.Handle("POST "+coordinationMigrationPath, s.federationInbound(s.receiveMigration))
	mux.Handle("POST "+coordinationHandoffPath, s.federationInbound(s.exportHandoffSource))
	mux.Handle("POST "+coordinationHandoffReceiverPath, s.federationInbound(s.exportHandoffReceiver))
	mux.Handle("POST "+coordinationHandoffSteeringPath, s.federationInbound(s.exchangeHandoffSteering))
	mux.Handle("POST "+coordinationReservationsPath, s.federationInbound(s.exchangeCoordinationReservation))
	mux.Handle("POST "+coordinationSnapshotPath, s.federationInbound(s.exportCoordinationSnapshot))
	mux.Handle("GET /api/servers", s.protected(false, s.listServers))
	mux.Handle("GET /api/server-directory", s.protected(false, s.getServerDirectory))
	mux.Handle("PUT /api/servers/{server}", s.protected(false, s.saveServerPeer))
	mux.Handle("DELETE /api/servers/{server}", s.protected(false, s.deleteServerPeer))
	mux.Handle("PUT /api/server-grants/{grant}", s.protected(false, s.saveServerGrant))
	mux.Handle("DELETE /api/server-grants/{grant}", s.protected(false, s.deleteServerGrant))
	for _, pattern := range []string{"GET /api/servers/{server}/sessions", "POST /api/servers/{server}/sessions", "POST /api/servers/{server}/sessions/{id}/{action}"} {
		mux.Handle(pattern, s.protected(false, s.proxyServer))
	}
	mux.HandleFunc("GET /api/servers/{server}/term/{id}", s.serverTerminal)
	for _, pattern := range []string{"GET /api/federation/sessions", "POST /api/federation/sessions", "POST /api/federation/sessions/{id}/{action}"} {
		mux.Handle(pattern, s.federationInbound(s.localFederationAction))
	}
	mux.Handle("GET /api/federation/term/{id}", s.federationInbound(func(w http.ResponseWriter, r *http.Request, _ string) { s.terminalSocket(w, r) }))
}

func (s *Server) serverTerminal(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("server") == "local" {
		s.terminalSocket(w, r)
		return
	}
	owner, mode, ok := s.socketIdentity(r)
	if !ok {
		writeError(w, 401, "Unauthorized")
		return
	}
	if !s.federationAccess(w, owner) {
		return
	}
	id := r.PathValue("id")
	if !federationID.MatchString(id) {
		writeError(w, 400, "Invalid session ID")
		return
	}
	plan, commonStream := r.Context().Value(commonPeerTerminalKey{}).(commonPeerTerminalPlan)
	var peer serverPeer
	var token string
	var err error
	if commonStream {
		selected := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
		peer, token = selected.peer, selected.token
		if !s.commonPeerCurrent(r) {
			writeError(w, 409, "peer_authority_changed")
			return
		}
	} else {
		peer, token, err = s.nativeAwarePeer(r, r.PathValue("server"))
	}
	if err != nil {
		writeError(w, 503, err.Error())
		return
	}
	target, _ := url.Parse(peer.URL)
	if target.Scheme == "https" {
		target.Scheme = "wss"
	} else {
		target.Scheme = "ws"
	}
	target.Path = "/api/federation/term/" + id
	if r.Context().Value(nativeBridgeRouteKey{}) == true {
		target.Path = "/api/federation/native-term/" + id
	}
	if commonStream {
		target.Path = plan.path
	}
	// Forward only the supported viewer options. The controller owns the
	// upstream destination and credential.
	viewerQuery := r.URL.Query()
	upstreamQuery := url.Values{}
	if profile := viewerQuery.Get("snapshot_profile"); profile != "" {
		upstreamQuery.Set("snapshot_profile", profile)
	}
	if !commonStream && r.Context().Value(nativeBridgeRouteKey{}) != true && viewerQuery.Get(viewerHeartbeatQuery) == "1" {
		upstreamQuery.Set(viewerHeartbeatQuery, "1")
	}
	target.RawQuery = upstreamQuery.Encode()
	dialer := &websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	if peer.Identity != (nodeIdentity{}) {
		dialer.NetDialTLSContext = s.nodePeerDialer(peer, token)
	}
	headers := nodeScopeHeaders(peer, token)
	if r.Context().Value(nativeBridgeRouteKey{}) == true {
		headers.Set("X-WebMux-Session-Revision", r.Header.Get("X-WebMux-Session-Revision"))
	}
	if commonStream {
		headers.Set("X-Session-Selection", plan.selection)
	}
	upstream, handshakeResponse, err := dialer.DialContext(r.Context(), target.String(), headers)
	if err != nil {
		if commonStream && handshakeResponse != nil {
			switch handshakeResponse.StatusCode {
			case 400, 401, 403, 404, 409, 428, 501:
				writeError(w, handshakeResponse.StatusCode, "peer_terminal_rejected")
				return
			}
		}
		writeError(w, 502, "Connected server terminal is unavailable")
		return
	}
	defer upstream.Close()
	if commonStream && !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	s.socketMu.Lock()
	if s.closing {
		s.socketMu.Unlock()
		writeError(w, 503, "Server is shutting down")
		return
	}
	s.socketWorkers.Add(1)
	s.socketMu.Unlock()
	defer s.socketWorkers.Done()
	downstream, err := (&websocket.Upgrader{HandshakeTimeout: 5 * time.Second}).Upgrade(w, r, nativeBridgeHandshakeHeaders(r, owner))
	if err != nil {
		return
	}
	defer downstream.Close()
	s.socketMu.Lock()
	if s.closing {
		s.socketMu.Unlock()
		return
	}
	if s.sockets == nil {
		s.sockets = map[*websocket.Conn]struct{}{}
	}
	s.sockets[downstream] = struct{}{}
	s.socketMu.Unlock()
	defer func() { s.socketMu.Lock(); delete(s.sockets, downstream); s.socketMu.Unlock() }()
	authorized := func() bool {
		if commonStream {
			return s.commonPeerCurrent(r)
		}
		if expected, exists := r.Context().Value(federationContextKey{}).(serverGrant); exists && serverGrantKind(expected) == nativeBridgeGrantKind && !s.nativeBridgeCurrent(r, expected) {
			return false
		}
		currentPeer, newToken, err := s.peer(peer.ID)
		peerMatches := sameTerminalPeer(currentPeer, peer)
		if r.Context().Value(nativeBridgeRouteKey{}) == true {
			peerMatches = currentPeer == peer
		}
		return err == nil && newToken == token && peerMatches && s.socketAuthorized(owner, mode) && s.federationAdmin(owner)
	}
	done := make(chan error, 2)
	bridge := func(dst, src *websocket.Conn) {
		for {
			kind, data, err := src.ReadMessage()
			if err != nil {
				done <- err
				return
			}
			if !authorized() {
				done <- errors.New("server access revoked")
				return
			}
			if src == downstream && commonStream {
				selected := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
				if kind != websocket.TextMessage || !nativeTerminalInputAllowed(data) || !selected.grant.Scopes.has("terminal.input") {
					closeSocket(downstream, 1008, "Unsupported common terminal input")
					done <- errors.New("unsupported common terminal input")
					return
				}
			}
			if src == downstream && r.Context().Value(nativeBridgeRouteKey{}) == true && (kind != websocket.TextMessage || !nativeTerminalInputAllowed(data)) {
				closeSocket(downstream, 1008, "Unsupported native terminal input")
				done <- errors.New("unsupported native terminal input")
				return
			}
			if err = dst.SetWriteDeadline(time.Now().Add(10 * time.Second)); err == nil {
				err = dst.WriteMessage(kind, data)
			}
			if err != nil {
				done <- err
				return
			}
		}
	}
	downstream.SetReadLimit(1 << 20)
	upstream.SetReadLimit(1 << 20)
	_ = upstream.SetReadDeadline(time.Now().Add(15 * time.Second))
	upstream.SetPongHandler(func(string) error { return upstream.SetReadDeadline(time.Now().Add(15 * time.Second)) })
	go bridge(upstream, downstream)
	go bridge(downstream, upstream)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			code, reason := 1001, "Server connection closed"
			var closed *websocket.CloseError
			if errors.As(err, &closed) {
				switch closed.Code {
				case 1000:
					code, reason = closed.Code, closed.Text
				case 1008:
					// A peer's policy rejection is not a controller login
					// failure. The browser reserves "Unauthorized" for local
					// authentication and otherwise signs out every viewer.
					code, reason = 1008, "Connected server access revoked"
					if closed.Text == session.ErrRendererUnsupported.Error() {
						code, reason = closed.Code, closed.Text
					}
				}
			}
			// Revocation can close the upstream before this controller's next
			// poll. Preserve the policy reason even if its close frame is lost.
			if !authorized() {
				code, reason = 1008, "Server access revoked"
			}
			closeSocket(downstream, code, reason)
			_ = upstream.Close()
			<-done
			return
		case <-ticker.C:
			if !authorized() {
				closeSocket(downstream, 1008, "Server access revoked")
				_ = upstream.Close()
				<-done
				<-done
				return
			}
			if err := upstream.WriteControl(websocket.PingMessage, nil, time.Now().Add(time.Second)); err != nil {
				code, reason := 1001, "Connected server is unavailable"
				if !authorized() {
					code, reason = 1008, "Server access revoked"
				}
				closeSocket(downstream, code, reason)
				_ = upstream.Close()
				<-done
				<-done
				return
			}
		}
	}
}
func (s *Server) federationAdmin(owner string) bool {
	c, err := auth.LoadConfig(s.store)
	return err == nil && (c.Auth.Mode == "none" || auth.IsAdmin(c.Auth.Users, owner))
}

// Credential-only enrollment fences do not change terminal ownership/lifetime.
func sameTerminalPeer(a, b serverPeer) bool {
	a.CredentialEpoch = ""
	b.CredentialEpoch = ""
	return a == b
}
