package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const nativeSessionPageSize = 100

type nativeTerminalSelectionKey struct{}
type nativeTerminalSelection struct {
	Owner, ID  string
	Generation uint64
}
type nativeSessionView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Project   string `json:"project_label"`
	Kind      string `json:"kind"`
	Transport string `json:"transport"`
	State     string `json:"state"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Revision  string `json:"session_revision"`
}
type nativeSessionPage struct {
	Contract   string              `json:"contract"`
	Owner      string              `json:"owner"`
	Sessions   []nativeSessionView `json:"sessions"`
	NextCursor string              `json:"next_cursor,omitempty"`
}
type nativeSessionCursor struct {
	Offset     int    `json:"offset"`
	Membership string `json:"membership"`
	Seal       string `json:"seal"`
}

func (s *Server) nativeSessionHash(label string, parts ...any) (string, error) {
	if s.nativeBridgeSecret == ([32]byte{}) {
		return "", errors.New("native identity unavailable")
	}
	raw, err := json.Marshal([]any{label, parts})
	if err != nil || len(raw) > 256*1024 {
		return "", errors.New("native identity unavailable")
	}
	mac := hmac.New(sha256.New, s.nativeBridgeSecret[:])
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil)), nil
}
func (s *Server) nativeSessionRevision(g serverGrant, value session.NativeSelection) (string, error) {
	return s.nativeSessionHash("webmux-native-session/v1", g, serverCredential(g.TokenEnv, g.Credential), value.Session.Owner, value.Session.ID, value.Session.CreatedAt, value.Generation)
}
func (s *Server) currentTerminalGrant(r *http.Request, expected serverGrant) bool {
	current, ok := s.federationGrant(r)
	return ok && current == expected && (serverGrantKind(expected) != nativeBridgeGrantKind || s.nativeBridgeCurrent(r, expected))
}
func nativeSessionQuery(r *http.Request) (string, bool) {
	values := r.URL.Query()
	for key, v := range values {
		if key != "cursor" || len(v) != 1 || len(v[0]) > 512 {
			return "", false
		}
	}
	return values.Get("cursor"), true
}
func (s *Server) nativeSessionPageForGrant(owner string, g serverGrant, cursor string) (nativeSessionPage, int, error) {
	selected := s.sessions.NativeSelections(owner)
	membership := hmac.New(sha256.New, s.nativeBridgeSecret[:])
	for _, value := range selected {
		data, _ := json.Marshal([]any{value.Session.ID, value.Session.CreatedAt, value.Generation})
		_, _ = membership.Write(data)
	}
	stamp := hex.EncodeToString(membership.Sum(nil))
	offset := 0
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		var value nativeSessionCursor
		if err != nil || json.Unmarshal(raw, &value) != nil || value.Offset < 0 || value.Offset >= len(selected) || value.Membership != stamp {
			return nativeSessionPage{}, 409, errors.New("Terminal inventory changed; refresh this server")
		}
		seal, err := s.nativeSessionHash("webmux-native-session-page/v1", g, serverCredential(g.TokenEnv, g.Credential), owner, value.Offset, stamp)
		if err != nil || !hmac.Equal([]byte(seal), []byte(value.Seal)) {
			return nativeSessionPage{}, 409, errors.New("Terminal inventory changed; refresh this server")
		}
		offset = value.Offset
	}
	end := min(offset+nativeSessionPageSize, len(selected))
	page := nativeSessionPage{Contract: "webmux-native-sessions/v1", Owner: owner, Sessions: []nativeSessionView{}}
	for _, value := range selected[offset:end] {
		revision, err := s.nativeSessionRevision(g, value)
		if err != nil {
			return nativeSessionPage{}, 503, errors.New("Terminal identity is unavailable")
		}
		item := value.Session
		page.Sessions = append(page.Sessions, nativeSessionView{ID: item.ID, Title: item.Title, Project: item.ProjectLabel, Kind: item.Kind, Transport: item.Transport, State: item.State, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt, Revision: revision})
	}
	if end < len(selected) {
		seal, err := s.nativeSessionHash("webmux-native-session-page/v1", g, serverCredential(g.TokenEnv, g.Credential), owner, end, stamp)
		if err != nil {
			return nativeSessionPage{}, 503, errors.New("Terminal page identity is unavailable")
		}
		raw, _ := json.Marshal(nativeSessionCursor{Offset: end, Membership: stamp, Seal: seal})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return page, 200, nil
}
func (s *Server) nativeSessions(w http.ResponseWriter, r *http.Request, owner string) {
	cursor, ok := nativeSessionQuery(r)
	if !ok {
		writeError(w, 400, "Invalid terminal page selection")
		return
	}
	g, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok {
		writeError(w, 403, "Terminal owner grant required")
		return
	}
	page, status, err := s.nativeSessionPageForGrant(owner, g, cursor)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	if !s.currentTerminalGrant(r, g) {
		writeError(w, 403, "Terminal authority changed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, page)
}
func (s *Server) proxyNativeSessions(w http.ResponseWriter, r *http.Request, owner string) {
	cursor, ok := nativeSessionQuery(r)
	if !ok {
		writeError(w, 400, "Invalid terminal page selection")
		return
	}
	if r.PathValue("server") == "local" {
		s.nativeSessions(w, r, owner)
		return
	}
	peer, token, err := s.nativeAwarePeer(r, r.PathValue("server"))
	if err != nil {
		writeError(w, 503, "Connected server is unavailable")
		return
	}
	target, _ := url.Parse(peer.URL)
	target.Path = "/api/federation/native-sessions"
	target.RawQuery = ""
	target.Fragment = ""
	if cursor != "" {
		target.RawQuery = url.Values{"cursor": {cursor}}.Encode()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	outgoing, err := http.NewRequestWithContext(ctx, "GET", target.String(), nil)
	if err != nil {
		writeError(w, 503, "Connected server is unavailable")
		return
	}
	outgoing.Header = nodeScopeHeaders(peer, token)
	outgoing.Header.Set("Accept", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	defer transport.CloseIdleConnections()
	if peer.Identity != (nodeIdentity{}) {
		transport.DialTLSContext = s.nodePeerDialer(peer, token)
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(outgoing)
	if err != nil {
		writeError(w, 502, "Connected server terminal page is unavailable")
		return
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		status := 502
		if response.StatusCode == 409 {
			status = 409
		}
		writeError(w, status, "Connected server terminal page is unavailable or changed; refresh this server")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 512*1024+1))
	if err != nil || len(raw) > 512*1024 {
		writeError(w, 502, "Connected server terminal page exceeds its limit")
		return
	}
	var page nativeSessionPage
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&page) != nil || decoder.Decode(&struct{}{}) != io.EOF || page.Contract != "webmux-native-sessions/v1" || page.Owner == "" || page.Sessions == nil || len(page.Sessions) > nativeSessionPageSize || len(page.NextCursor) > 512 || peer.Identity != (nodeIdentity{}) && page.Owner != peer.Identity.Owner {
		writeError(w, 502, "Connected server terminal page contract is unavailable")
		return
	}
	g, _ := r.Context().Value(federationContextKey{}).(serverGrant)
	if _, _, err = s.nativeAwarePeer(r, peer.ID); err != nil || !s.currentTerminalGrant(r, g) {
		writeError(w, 409, "Connected server authority changed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, page)
}
func (s *Server) bindNativeTerminal(w http.ResponseWriter, r *http.Request, owner string) (*http.Request, bool) {
	expected := r.Header.Get("X-WebMux-Session-Revision")
	if expected == "" {
		writeError(w, 428, "A fresh terminal selection is required")
		return r, false
	}
	if len(expected) != 64 {
		writeError(w, 400, "Invalid terminal selection")
		return r, false
	}
	g, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !s.currentTerminalGrant(r, g) {
		writeError(w, 403, "Terminal owner grant changed")
		return r, false
	}
	selected, err := s.sessions.NativeSelection(owner, r.PathValue("id"))
	if err != nil {
		writeError(w, 404, "Terminal selection is unavailable")
		return r, false
	}
	revision, err := s.nativeSessionRevision(g, selected)
	if err != nil || !hmac.Equal([]byte(expected), []byte(revision)) {
		writeError(w, 409, "Terminal owner or execution changed; refresh this server")
		return r, false
	}
	value := nativeTerminalSelection{Owner: owner, ID: selected.Session.ID, Generation: selected.Generation}
	return r.WithContext(context.WithValue(r.Context(), nativeTerminalSelectionKey{}, value)), true
}
func (s *Server) nativeTerminalCurrent(r *http.Request) bool {
	expected, exists := r.Context().Value(nativeTerminalSelectionKey{}).(nativeTerminalSelection)
	if !exists {
		return true
	}
	current, err := s.sessions.NativeSelection(expected.Owner, expected.ID)
	return err == nil && current.Generation == expected.Generation
}
func (s *Server) federatedNativeTerminal(w http.ResponseWriter, r *http.Request, owner string) {
	bound, ok := s.bindNativeTerminal(w, r, owner)
	if !ok {
		return
	}
	s.terminalSocket(w, bound)
}
