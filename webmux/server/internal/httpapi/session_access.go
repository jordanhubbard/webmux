package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

const terminalRuntimeID = "webmux"

type commonRuntime struct {
	AuthenticatedPrincipal *protocol.Principal `json:"authenticated_principal,omitempty"`
	AuthorityID            string              `json:"authority_id"`
	HostID                 string              `json:"host_id"`
	RuntimeID              string              `json:"runtime_id"`
	RuntimeIncarnation     string              `json:"runtime_incarnation"`
	Owner                  protocol.Principal  `json:"owner"`
	Kind                   string              `json:"kind"`
	DisplayName            string              `json:"display_name"`
	Capabilities           []string            `json:"capabilities"`
}
type commonSession struct {
	NativeMachineID string             `json:"native_machine_id,omitempty"`
	LastHeartbeatAt string             `json:"last_heartbeat_at,omitempty"`
	ID              string             `json:"id"`
	Kind            string             `json:"kind"`
	DisplayName     string             `json:"display_name"`
	Selection       protocol.Selection `json:"selection"`
	Capabilities    []string           `json:"capabilities"`
	NativeStatus    string             `json:"native_status"`
	Reachability    string             `json:"reachability"`
}

func terminalCapabilities(g serverGrant) []string {
	caps := []string{}
	if g.Scopes.has("session.read") {
		caps = append(caps, "session.list", "session.status")
	}
	if g.Scopes.has("terminal.observe") {
		caps = append(caps, "terminal.observe")
	}
	if g.Scopes.has("terminal.observe") && g.Scopes.has("terminal.input") {
		caps = append(caps, "terminal.input")
	}
	return caps
}
func (s *Server) commonTerminalRuntime(owner string, g serverGrant) (commonRuntime, error) {
	policy, err := discovery.LoadNodePolicy(s.store)
	if err != nil {
		return commonRuntime{}, errors.New("runtime_identity_unavailable")
	}
	authority := "webmux:" + policy.ID
	subject := sha256.Sum256([]byte(owner))
	incarnation, err := s.nativeSessionHash("cooperating-runtime/v1")
	if err != nil {
		return commonRuntime{}, err
	}
	name, err := os.Hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		return commonRuntime{}, errors.New("host_identity_unavailable")
	}
	capabilities := commonConnectionCapabilities(terminalCapabilities(g), []string{"connection.list", "connection.open", "operation.read"}, g)
	if presentationPolicyActive(g, time.Now()) {
		capabilities = commonConnectionCapabilities(capabilities, []string{"view.list", "view.open"}, g)
	}
	value := commonRuntime{AuthorityID: authority, HostID: policy.ID, RuntimeID: terminalRuntimeID,
		RuntimeIncarnation: incarnation, Owner: protocol.Principal{AuthorityID: authority, SubjectID: "account:" + hex.EncodeToString(subject[:])},
		Kind: "webmux.terminal", DisplayName: strings.TrimSuffix(name, ".local"), Capabilities: capabilities}
	if !value.Owner.Valid() {
		return commonRuntime{}, errors.New("runtime_identity_unavailable")
	}
	return value, nil
}
func (s *Server) commonTerminalSession(owner string, g serverGrant, value session.NativeSelection) (commonSession, error) {
	runtime, err := s.commonTerminalRuntime(owner, g)
	if err != nil {
		return commonSession{}, err
	}
	epoch, err := s.nativeSessionHash("cooperating-authority-epoch/v1", g, serverCredential(g.TokenEnv, g.Credential))
	if err != nil {
		return commonSession{}, err
	}
	incarnation, err := s.nativeSessionHash("cooperating-terminal-incarnation/v1", value.Session.ID, value.Session.CreatedAt, value.Generation)
	if err != nil {
		return commonSession{}, err
	}
	revision, err := s.nativeSessionRevision(g, value)
	if err != nil {
		return commonSession{}, err
	}
	selected := protocol.Selection{Contract: protocol.Contract, AuthorityID: runtime.AuthorityID, AuthorityEpoch: epoch,
		HostID: runtime.HostID, RuntimeID: runtime.RuntimeID, RuntimeIncarnation: runtime.RuntimeIncarnation,
		Owner: runtime.Owner, SessionID: value.Session.ID, SessionIncarnation: incarnation, Revision: revision,
		ExpiresAtMS: time.Now().Add(30 * time.Second).UnixMilli()}
	if selected.Validate() != nil {
		return commonSession{}, errors.New("native_identity_unavailable")
	}
	name := strings.Join(strings.Fields(value.Session.Title), " ")
	if len(name) > 512 {
		name = name[:512]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
	}
	return commonSession{ID: value.Session.ID, Kind: "terminal", DisplayName: name, Selection: selected,
		Capabilities: terminalCapabilities(g), NativeStatus: value.Session.State, Reachability: "unknown"}, nil
}
func (s *Server) commonDescribe(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "invalid_runtime_query")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	runtimes := []commonRuntime{}
	failures := []map[string]string{}
	runtime, err := s.commonTerminalRuntime(owner, g)
	if err != nil {
		writeError(w, 503, "runtime_identity_unavailable")
		return
	}
	principal := runtime.Owner
	runtime.AuthenticatedPrincipal = &principal
	if g.Runtimes.has(terminalRuntimeID) {
		runtimes = append(runtimes, runtime)
	}
	if g.Runtimes.has(codexRuntimeID) {
		v, e := s.commonCodexRuntime(r, owner, g)
		if e == nil {
			runtimes = append(runtimes, v.runtime)
		} else if !errors.Is(e, errCodexNotEnrolled) {
			failures = append(failures, map[string]string{"runtime_id": codexRuntimeID, "error": "codex_runtime_unavailable"})
		}
	}
	config, err := s.sessionRuntimeProfiles()
	if err != nil {
		failures = append(failures, map[string]string{"runtime_id": "configured", "error": "provider_configuration_unavailable"})
	} else {
		for _, p := range config.Providers {
			if p.WebMuxOwner != owner || !g.Runtimes.has(p.RuntimeID) {
				continue
			}
			token := serverCredential(p.TokenEnv, p.Credential)
			if !validSavedCredential(token) {
				failures = append(failures, map[string]string{"runtime_id": p.RuntimeID, "error": "provider_credential_unavailable"})
				continue
			}
			remote, err := s.runtimeHTTPDescribe(r, p, token, g)
			if err != nil {
				failures = append(failures, map[string]string{"runtime_id": p.RuntimeID, "error": err.Error()})
				continue
			}
			runtimes = append(runtimes, remote)
		}
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	capabilities := []string{"fleet.read"}
	seen := map[string]bool{"fleet.read": true}
	for _, runtime := range runtimes {
		for _, cap := range runtime.Capabilities {
			if !seen[cap] {
				seen[cap] = true
				capabilities = append(capabilities, cap)
			}
		}
	}
	sort.Strings(capabilities)
	writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "runtimes": runtimes,
		"authenticated_principal": principal, "capabilities": capabilities, "runtime_errors": failures, "observed_at_ms": time.Now().UnixMilli()})
}
func (s *Server) commonTerminalSessions(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") == codexRuntimeID {
		s.commonCodexRead(w, r, owner, false)
		return
	}
	if r.PathValue("runtime") != terminalRuntimeID {
		s.commonHTTPRead(w, r, owner, false)
		return
	}
	cursor, ok := nativeSessionQuery(r)
	if !ok {
		writeError(w, 400, "invalid_cursor")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	page, status, err := s.nativeSessionPageForGrant(owner, g, cursor)
	if err != nil {
		writeError(w, status, "session_inventory_changed_or_unavailable")
		return
	}
	rows := []commonSession{}
	for _, metadata := range page.Sessions {
		native, err := s.sessions.NativeSelection(owner, metadata.ID)
		if err != nil {
			writeError(w, 409, "selection_changed")
			return
		}
		row, err := s.commonTerminalSession(owner, g, native)
		if err != nil {
			writeError(w, 503, "native_identity_unavailable")
			return
		}
		rows = append(rows, row)
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	var next any
	if page.NextCursor != "" {
		next = page.NextCursor
	}
	writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "sessions": rows, "next_cursor": next, "observed_at_ms": time.Now().UnixMilli()})
}
func (s *Server) commonTerminalStatus(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") == codexRuntimeID {
		s.commonCodexRead(w, r, owner, true)
		return
	}
	if r.PathValue("runtime") != terminalRuntimeID {
		s.commonHTTPRead(w, r, owner, true)
		return
	}
	if r.URL.RawQuery != "" || !federationID.MatchString(r.PathValue("id")) {
		writeError(w, 400, "invalid_session_query")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	native, err := s.sessions.NativeSelection(owner, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "session_not_found")
		return
	}
	row, err := s.commonTerminalSession(owner, g, native)
	if err != nil {
		writeError(w, 503, "native_identity_unavailable")
		return
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "session": row, "observed_at_ms": time.Now().UnixMilli()})
}
func (s *Server) commonTerminalStream(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != terminalRuntimeID {
		writeError(w, 404, "runtime_not_found")
		return
	}
	for key, values := range r.URL.Query() {
		if key != "snapshot_profile" || len(values) != 1 || len(values[0]) > 128 {
			writeError(w, 400, "invalid_terminal_option")
			return
		}
	}
	headers := r.Header.Values("X-Session-Selection")
	if len(headers) == 0 {
		writeError(w, 428, "fresh_selection_required")
		return
	}
	if len(headers) != 1 {
		writeError(w, 400, "invalid_selection")
		return
	}
	selected, err := protocol.DecodeSelection([]byte(headers[0]))
	if err != nil {
		writeError(w, 400, "invalid_selection")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	native, err := s.sessions.NativeSelection(owner, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "session_not_found")
		return
	}
	current, err := s.commonTerminalSession(owner, g, native)
	if err != nil {
		writeError(w, 503, "native_identity_unavailable")
		return
	}
	if protocol.MatchSelection(selected, current.Selection, time.Now().UnixMilli()) != nil {
		writeError(w, 409, "selection_changed_or_expired")
		return
	}
	release, ok := s.reserveNativeTerminalStream(g.ID)
	if !ok {
		writeError(w, 503, "terminal_capacity")
		return
	}
	defer release()
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "session_authority_changed")
		return
	}
	bound := nativeTerminalSelection{Owner: owner, ID: native.Session.ID, Generation: native.Generation}
	s.terminalSocket(w, r.WithContext(context.WithValue(r.Context(), nativeTerminalSelectionKey{}, bound)))
}
func (s *Server) registerSessionAccess(mux *router) {
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/activity", s.sessionAccessInbound(s.commonNativeActivity, "session.read", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions/{id}/task", s.sessionAccessInbound(s.commonNativeTask, "session.read", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions/{id}/items", s.sessionAccessInbound(s.commonCodexItems, "session.read", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/creations/{request}", s.sessionAccessInbound(s.commonCodexCreateReceipt, "operation.read", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions/{id}/reviews", s.sessionAccessInbound(s.commonNativeReviews, "session.read", true))
	mux.Handle("POST /session-access/v1/runtimes/{runtime}/sessions/{id}/reviews/{review}/response", s.sessionAccessInbound(s.commonNativeReviews, "session.respond", true))
	mux.Handle("POST /session-access/v1/runtimes/{runtime}/connections/{id}/open", s.sessionAccessInbound(s.commonConnectionOpen, "connection.open", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/connections", s.sessionAccessInbound(func(w http.ResponseWriter, r *http.Request, owner string) { s.commonConnections(w, r, owner, false) }, "connection.list", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/connections/{id}", s.sessionAccessInbound(func(w http.ResponseWriter, r *http.Request, owner string) { s.commonConnections(w, r, owner, true) }, "connection.list", true))

	mux.Handle("POST /session-access/v1/runtimes/{runtime}/sessions", s.sessionAccessInbound(s.commonCodexCreate, "session.create", true))
	mux.Handle("POST /session-access/v1/runtimes/{runtime}/sessions/{id}/messages", s.sessionAccessInbound(s.commonHTTPMessage, "session.message", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/operations/{request}", s.sessionAccessInbound(s.commonHTTPReceipt, "session.read|operation.read", true))

	mux.Handle("GET /session-access/v1", s.sessionAccessInbound(s.commonDescribe, "fleet.read", false))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions", s.sessionAccessInbound(s.commonTerminalSessions, "session.read", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions/{id}", s.sessionAccessInbound(s.commonTerminalStatus, "session.read", true))
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/sessions/{id}/terminal", s.sessionAccessInbound(s.commonTerminalStream, "terminal.observe", true))
}
