package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

const nativeBridgeGrantKind = "native-bridge"

type nativeBridgeRouteKey struct{}
type nativeBridgeSelectionKey struct{}
type nativeBridgeSelection struct {
	serverID string
	peer     serverPeer
	token    string
	revision string
}
type nativeBridgeServerView struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	TargetRevision          string `json:"target_revision"`
	CredentialReady         bool   `json:"credential_ready"`
	SavedConnectionsEnabled bool   `json:"saved_connections_enabled"`
	NodeID                  string `json:"node_id,omitempty"`
	Owner                   string `json:"owner,omitempty"`
}

func serverGrantKind(g serverGrant) string {
	if g.Kind == "" {
		return "server"
	}
	return g.Kind
}
func validServerGrantPurpose(g serverGrant) bool {
	kind := serverGrantKind(g)
	if kind != "server" && kind != nativeBridgeGrantKind && kind != sessionClientGrantKind {
		return false
	}
	if !validSessionGrantScopes(g) {
		return false
	}
	if kind == nativeBridgeGrantKind && (g.Scopes != "" || g.Runtimes != "") {
		return false
	}
	// A local administrator may deliberately choose a non-expiring scoped
	// session client. Omitted expiry never changes its purpose or audiences.
	if kind == sessionClientGrantKind && (g.Scopes == "" || g.Runtimes == "" || g.CredentialSharing || g.Coordination || g.CoordinationMessages || g.CoordinationReservations || g.CoordinationWork || g.CoordinationHandoff || g.SourceNode != "" || g.SourceOwner != "" || g.SavedConnections) {
		return false
	}
	if kind != nativeBridgeGrantKind && g.NativeBridge {
		return false
	}
	if kind == nativeBridgeGrantKind && (g.ExpiresAt == "" || g.CredentialSharing || g.Coordination || g.CoordinationMessages || g.CoordinationReservations || g.CoordinationWork || g.CoordinationHandoff || g.SourceNode != "" || g.SourceOwner != "") {
		return false
	}
	if g.ExpiresAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, g.ExpiresAt); err != nil {
			return false
		}
	}
	return true
}
func activeServerGrant(g serverGrant, now time.Time) bool {
	if !validServerGrantPurpose(g) || serverGrantKind(g) == nativeBridgeGrantKind && !g.NativeBridge {
		return false
	}
	if g.ExpiresAt == "" {
		return true
	}
	expiry, err := time.Parse(time.RFC3339Nano, g.ExpiresAt)
	return err == nil && now.Before(expiry)
}
func (s *Server) nativeBridgeSeal(label, owner string, g serverGrant, p serverPeer, token string) (string, error) {
	if s.nativeBridgeSecret == ([32]byte{}) {
		return "", errors.New("native bridge identity unavailable")
	}
	raw, err := json.Marshal([]any{label, owner, g, serverCredential(g.TokenEnv, g.Credential), p, p.URL, token})
	if err != nil || len(raw) > 256*1024 {
		return "", errors.New("native bridge identity unavailable")
	}
	mac := hmac.New(sha256.New, s.nativeBridgeSecret[:])
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil)), nil
}
func (s *Server) nativeBridgeSelection(owner string, g serverGrant, p serverPeer) (nativeBridgeSelection, error) {
	token := ""
	if p.ID != "local" {
		token = serverCredential(p.TokenEnv, p.Credential)
	}
	revision, err := s.nativeBridgeSeal("webmux-native-bridge/target/v1", owner, g, p, token)
	return nativeBridgeSelection{serverID: p.ID, peer: p, token: token, revision: revision}, err
}
func (s *Server) nativeBridgeCurrent(r *http.Request, g serverGrant) bool {
	current, valid := s.federationGrant(r)
	return valid && current == g && serverGrantKind(current) == nativeBridgeGrantKind && current.NativeBridge && s.federationAdmin(current.Owner)
}

// Scope is marked only by this fixed native-bridge router, never by a caller
// header. A native token cannot borrow the ordinary federation or account APIs.
func (s *Server) nativeBridgeInbound(next authenticatedHandler, saved, target bool) http.Handler {
	inner := s.federationInbound(func(w http.ResponseWriter, r *http.Request, owner string) {
		g, _ := r.Context().Value(federationContextKey{}).(serverGrant)
		if serverGrantKind(g) != nativeBridgeGrantKind || !g.NativeBridge || !s.federationAccess(w, owner) {
			if serverGrantKind(g) != nativeBridgeGrantKind || !g.NativeBridge {
				writeError(w, 403, "Native bridge grant is required")
			}
			return
		}
		w.Header().Set("X-WebMux-Native-Account", base64.RawURLEncoding.EncodeToString([]byte(owner)))
		if saved && !g.SavedConnections {
			writeError(w, 403, "Saved connections are not enabled for this bridge")
			return
		}
		if target {
			id := r.PathValue("server")
			if !federationID.MatchString(id) || id == "all" {
				writeError(w, 400, "Choose an exact connected server")
				return
			}
			p := serverPeer{ID: "local", Name: s.name}
			if id != "local" {
				d, err := s.serverDirectory()
				if err != nil {
					writeError(w, 503, "Connected server directory is unavailable")
					return
				}
				found := false
				for _, candidate := range d.Servers {
					if candidate.ID == id {
						p = candidate
						found = true
						break
					}
				}
				if !found {
					writeError(w, 404, "Connected server is no longer configured")
					return
				}
			}
			selected, err := s.nativeBridgeSelection(owner, g, p)
			if err != nil {
				writeError(w, 503, "Connected server identity is unavailable")
				return
			}
			expected := r.Header.Get("X-WebMux-Target-Revision")
			if expected == "" {
				writeError(w, 428, "A fresh connected-server selection is required")
				return
			}
			if !hmac.Equal([]byte(expected), []byte(selected.revision)) {
				writeError(w, 409, "Connected server selection changed")
				return
			}
			if id != "local" && !validSavedCredential(selected.token) {
				writeError(w, 503, "Connected server credential is unavailable")
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), nativeBridgeSelectionKey{}, selected))
		}
		if !s.nativeBridgeCurrent(r, g) {
			writeError(w, 403, "Native bridge authority changed")
			return
		}
		next(w, r, owner)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), nativeBridgeRouteKey{}, true)))
	})
}

// Capture the original selected peer rather than looking up its ID again and
// silently retargeting if configuration changes between selection and dispatch.
func (s *Server) nativeAwarePeer(r *http.Request, id string) (serverPeer, string, error) {
	selected, ok := r.Context().Value(nativeBridgeSelectionKey{}).(nativeBridgeSelection)
	if !ok {
		return s.peer(id)
	}
	if id != selected.serverID || id == "local" {
		return serverPeer{}, "", errors.New("connected server selection changed")
	}
	current, token, err := s.peer(id)
	if err != nil || current != selected.peer || token != selected.token {
		return serverPeer{}, "", errors.New("connected server selection changed")
	}
	return selected.peer, selected.token, nil
}
func (s *Server) nativeBridgeDescribe(w http.ResponseWriter, r *http.Request, owner string) {
	g, _ := r.Context().Value(federationContextKey{}).(serverGrant)
	policy, err := discovery.LoadNodePolicy(s.store)
	if err != nil {
		writeError(w, 503, "Controller identity is unavailable")
		return
	}
	instance, err := s.nativeBridgeSeal("webmux-native-bridge/controller/v1", owner, g, serverPeer{}, "")
	if err != nil || !s.nativeBridgeCurrent(r, g) {
		writeError(w, 403, "Native bridge authority changed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"contract": "webmux-native-bridge/v1", "node_id": policy.ID, "account": owner, "instance": instance, "expires_at": g.ExpiresAt,
		"capabilities": map[string]bool{"server_inventory": true, "session_inventory": true, "saved_connection_catalog": g.SavedConnections, "terminal_attach": true, "terminal_input": true, "saved_ssh_create": g.SavedConnections, "credential_export": false, "account_administration": false, "codex_history": false, "codex_goals": false}})
}
func (s *Server) nativeBridgeServers(w http.ResponseWriter, r *http.Request, owner string) {
	g, _ := r.Context().Value(federationContextKey{}).(serverGrant)
	d, err := s.serverDirectory()
	if err != nil {
		writeError(w, 503, "Connected server directory is unavailable")
		return
	}
	peers := append([]serverPeer{{ID: "local", Name: s.name}}, d.Servers...)
	views := make([]nativeBridgeServerView, 0, len(peers))
	for _, p := range peers {
		selected, err := s.nativeBridgeSelection(owner, g, p)
		if err != nil {
			writeError(w, 503, "Connected server identity is unavailable")
			return
		}
		view := nativeBridgeServerView{ID: p.ID, Name: p.Name, TargetRevision: selected.revision, CredentialReady: p.ID == "local" || validSavedCredential(selected.token), SavedConnectionsEnabled: g.SavedConnections && (p.ID == "local" || p.SavedConnections), NodeID: p.Identity.NodeID, Owner: p.Identity.Owner}
		if p.ID == "local" {
			view.Owner = owner
		}
		views = append(views, view)
	}
	if !s.nativeBridgeCurrent(r, g) {
		writeError(w, 403, "Native bridge authority changed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"contract": "webmux-native-bridge-directory/v1", "version": 1, "servers": views})
}

// Native clients authenticate the WebSocket handshake with the scoped bearer
// header. No account ticket, query-string bearer or credential upgrade is used.
func (s *Server) nativeBridgeTerminal(w http.ResponseWriter, r *http.Request, owner string) {
	if !federationID.MatchString(r.PathValue("id")) {
		writeError(w, 400, "Invalid terminal selection")
		return
	}
	for key, values := range r.URL.Query() {
		if key != "snapshot_profile" || len(values) != 1 || len(values[0]) > 128 {
			writeError(w, 400, "Unsupported terminal option")
			return
		}
	}
	g, _ := r.Context().Value(federationContextKey{}).(serverGrant)
	release, ok := s.reserveNativeTerminalStream(g.ID)
	if !ok {
		writeError(w, 503, "Native terminal capacity is busy")
		return
	}
	defer release()
	if !s.nativeBridgeCurrent(r, g) {
		writeError(w, 403, "Native bridge authority changed")
		return
	}
	if r.Header.Get("X-WebMux-Session-Revision") == "" {
		writeError(w, 428, "A fresh terminal selection is required")
		return
	}
	if r.PathValue("server") == "local" {
		bound, ok := s.bindNativeTerminal(w, r, owner)
		if !ok {
			return
		}
		r = bound
	}
	s.serverTerminal(w, r)
}
func nativeTerminalInputAllowed(payload []byte) bool {
	if len(payload) > 32*1024 || !utf8.Valid(payload) {
		return false
	}
	var value struct {
		Type string `json:"type"`
		Data string `json:"data"`
		Cols int    `json:"cols"`
		Rows int    `json:"rows"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return false
	}
	switch value.Type {
	case "input":
		return len(value.Data) > 0 && len(value.Data) <= 16*1024 && value.Cols == 0 && value.Rows == 0
	case "resize":
		return value.Data == "" && value.Cols > 0 && value.Cols <= 500 && value.Rows > 0 && value.Rows <= 200
	case "focus":
		return value.Data == "" && value.Cols == 0 && value.Rows == 0
	}
	return false
}

func (s *Server) registerNativeBridge(mux *router) {
	mux.Handle("POST /api/native-bridge/servers/{server}/saved-sessions", s.nativeBridgeInbound(s.proxyCreateSavedSSH, true, true))
	mux.Handle("GET /api/native-bridge/servers/{server}/term/{id}", s.nativeBridgeInbound(s.nativeBridgeTerminal, false, true))
	mux.Handle("GET /api/native-bridge", s.nativeBridgeInbound(s.nativeBridgeDescribe, false, false))
	mux.Handle("GET /api/native-bridge/servers", s.nativeBridgeInbound(s.nativeBridgeServers, false, false))
	mux.Handle("GET /api/native-bridge/servers/{server}/sessions", s.nativeBridgeInbound(s.proxyNativeSessions, false, true))
	mux.Handle("GET /api/native-bridge/servers/{server}/saved-connections", s.nativeBridgeInbound(s.proxySavedConnections, true, true))
}

func nativeBridgeHandshakeHeaders(r *http.Request, owner string) http.Header {
	if r.Context().Value(nativeBridgeRouteKey{}) != true && r.Context().Value(sessionClientRouteKey{}) != true {
		return nil
	}
	return http.Header{"X-Webmux-Native-Account": {base64.RawURLEncoding.EncodeToString([]byte(owner))}}
}

func (s *Server) reserveNativeTerminalStream(grantID string) (func(), bool) {
	return s.reserveNativeCapacity(grantID, &s.nativeBridgeStreams)
}

// Status and control requests retain their own bounded capacity. Long-lived
// terminal streams must not prevent a client from observing or steering work.
func (s *Server) reserveNativeSessionRequest(grantID string) (func(), bool) {
	return s.reserveNativeCapacity(grantID, &s.nativeRequests)
}

// Activity cursor requests wait for changes. Give these bounded subscriptions
// their own pool so watching four hosts cannot starve status or steering.
func (s *Server) reserveNativeActivityRequest(grantID string) (func(), bool) {
	return s.reserveNativeCapacity(grantID, &s.nativeActivity)
}

func (s *Server) reserveNativeCapacity(grantID string, pool *map[string]int) (func(), bool) {
	s.socketMu.Lock()
	defer s.socketMu.Unlock()
	if *pool == nil {
		*pool = map[string]int{}
	}
	counts := *pool
	total := 0
	for _, count := range counts {
		total += count
	}
	if s.closing || total >= 32 || counts[grantID] >= 4 {
		return nil, false
	}
	counts[grantID]++
	return func() {
		s.socketMu.Lock()
		defer s.socketMu.Unlock()
		counts[grantID]--
		if counts[grantID] == 0 {
			delete(counts, grantID)
		}
	}, true
}
