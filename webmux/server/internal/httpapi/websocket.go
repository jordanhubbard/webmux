package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/agent"
	"github.com/jordanhubbard/webmux/server/internal/auth"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (s *Server) closeSocketsAndSessions() error {
	s.closeOnce.Do(func() {
		s.socketMu.Lock()
		s.closing = true
		for connection := range s.sockets {
			_ = connection.Close()
		}
		s.socketMu.Unlock()
		s.clientMu.Lock()
		for _, client := range s.clientSockets {
			_ = client.conn.Close()
		}
		s.clientMu.Unlock()
		s.closeErr = errors.Join(s.browsers.Close(), s.sessions.Close(), s.vnc.Close(), s.rdp.Close(), s.uploads.Close())
		s.socketWorkers.Wait()
	})
	return s.closeErr
}

func (s *Server) socketIdentity(r *http.Request) (owner, mode string, ok bool) {
	if grant, exists := r.Context().Value(federationContextKey{}).(serverGrant); exists {
		return grant.Owner, "federation:" + grant.ID, true
	}
	config, err := auth.LoadConfig(s.store)
	if err != nil {
		return "", "", false
	}
	mode = config.Auth.Mode
	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		owner, ok = s.auth.ConsumeTicket(ticket)
		if !ok {
			return "", mode, false
		}
	} else if mode == "local" {
		owner, err = s.auth.Verify(r.URL.Query().Get("token"))
		if err != nil {
			return "", mode, false
		}
	}
	if mode == "none" {
		return "anonymous", mode, true
	}
	return owner, mode, config.HasUser(owner)
}
func (s *Server) socketAuthorized(owner, mode string) bool {
	if strings.HasPrefix(mode, "federation:") {
		d, err := s.serverDirectory()
		if err != nil || !s.federationOwnerAllowed(owner) {
			return false
		}
		for _, g := range d.Grants {
			if g.ID == strings.TrimPrefix(mode, "federation:") && g.Owner == owner && activeServerGrant(g, time.Now()) && len(serverCredential(g.TokenEnv, g.Credential)) >= 32 {
				return true
			}
		}
		return false
	}
	config, err := auth.LoadConfig(s.store)
	return err == nil && config.Auth.Mode == mode && (mode == "none" || config.HasUser(owner))
}

func writeSocketClose(connection *websocket.Conn, code int, reason string) error {
	// RFC 6455 leaves 123 bytes for the reason after the status code.
	if len(reason) > 123 {
		reason = reason[:123]
		for !utf8.ValidString(reason) {
			reason = reason[:len(reason)-1]
		}
	}
	return connection.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
}
func closeSocket(connection *websocket.Conn, code int, reason string) {
	_ = writeSocketClose(connection, code, reason)
	_ = connection.Close()
}
func rejectSocket(connection *websocket.Conn, message string) {
	_ = connection.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = connection.WriteJSON(session.Event{"type": "error", "message": message})
	closeSocket(connection, 1008, message)
}

func inputErrorMessage(err error) string {
	switch {
	case errors.Is(err, session.ErrRecoveryWaiting):
		return err.Error()
	case errors.Is(err, session.ErrNotFound):
		return "This terminal no longer exists. Input was not delivered."
	default:
		return "This terminal is not connected. Input was not delivered; reconnect to continue."
	}
}

const viewerHeartbeatQuery = "viewer_heartbeat"

func (s *Server) terminalSocket(w http.ResponseWriter, r *http.Request) {
	// Register before upgrading so shutdown also waits for in-flight handshakes.
	s.socketMu.Lock()
	if s.closing {
		s.socketMu.Unlock()
		writeError(w, 503, "Server is shutting down")
		return
	}
	s.socketWorkers.Add(1)
	s.socketMu.Unlock()
	defer s.socketWorkers.Done()
	// The default origin check accepts same-host browser origins and non-browser
	// clients without Origin. Compression remains disabled, as in the Node server.
	upgrader := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, ReadBufferSize: 4096, WriteBufferSize: 4096}
	nativeGrant, _ := r.Context().Value(federationContextKey{}).(serverGrant)
	connection, err := upgrader.Upgrade(w, r, nativeBridgeHandshakeHeaders(r, nativeGrant.Owner))
	if err != nil {
		return
	}
	defer connection.Close()
	s.socketMu.Lock()
	if s.closing {
		s.socketMu.Unlock()
		return
	}
	if s.sockets == nil {
		s.sockets = map[*websocket.Conn]struct{}{}
	}
	s.sockets[connection] = struct{}{}
	s.socketMu.Unlock()
	defer func() { s.socketMu.Lock(); delete(s.sockets, connection); s.socketMu.Unlock() }()
	connection.SetReadLimit(1 << 20)
	closing := newTerminalSocketClose(connection)
	owner, mode, ok := s.socketIdentity(r)
	if !ok {
		closing.Reject("Unauthorized")
		return
	}
	id := r.PathValue("id")
	authorized := func() bool {
		if bound, selected := r.Context().Value(nativeTerminalSelectionKey{}).(nativeTerminalSelection); selected && (bound.Owner != owner || bound.ID != id) {
			return false
		}
		if !s.nativeTerminalCurrent(r) {
			return false
		}
		if expected, exists := r.Context().Value(federationContextKey{}).(serverGrant); exists {
			if r.Context().Value(sessionClientRouteKey{}) == true && !s.sessionAccessCurrent(r, expected) {
				return false
			}
			current, valid := s.federationGrant(r)
			if serverGrantKind(expected) == nativeBridgeGrantKind && !s.nativeBridgeCurrent(r, expected) {
				return false
			}
			if !valid || current != expected {
				return false
			}
		}
		return s.socketAuthorized(owner, mode)
	}
	if !authorized() {
		closing.Reject("Unauthorized")
		return
	}
	var viewer *session.Viewer
	nativeSelection, nativeSelected := r.Context().Value(nativeTerminalSelectionKey{}).(nativeTerminalSelection)
	if nativeSelected {
		viewer, err = s.sessions.JoinWithProfileAtGeneration(owner, id, r.URL.Query().Get("snapshot_profile"), nativeSelection.Generation)
	} else {
		viewer, err = s.sessions.JoinWithProfile(owner, id, r.URL.Query().Get("snapshot_profile"))
	}
	if err != nil {
		var access *agent.AccessError
		if errors.As(err, &access) {
			closing.Reject(access.Message)
			if access.Status != 500 {
				if cleanupErr := s.sessions.EnforceAgentAccess(); cleanupErr != nil {
					s.logger.Warn("clean up denied agent session", "error", cleanupErr)
				}
			}
			return
		}
		if errors.Is(err, session.ErrRendererUnsupported) {
			closing.Reject(err.Error())
			return
		}
		message := "Session not found"
		if !errors.Is(err, session.ErrNotFound) {
			message = "Session unavailable"
		}
		closing.Reject(message)
		return
	}
	heartbeat := !nativeSelected && r.URL.Query().Get(viewerHeartbeatQuery) == "1"
	var toggles sync.WaitGroup
	var lastInputNotice time.Time
	toggleSlots := make(chan struct{}, 16)
	writerDone := make(chan struct{})
	stopWriter := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer func() {
			if !closing.Active() {
				_ = connection.Close()
			}
		}()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		write := func(payload []byte) error {
			if err := connection.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return err
			}
			// Keep each JSON value in one message even when output exceeds the write buffer.
			return connection.WriteMessage(websocket.TextMessage, payload)
		}
		for {
			if closing.Active() {
				return
			}
			select {
			case <-viewer.Done():
				code, reason := viewer.CloseReason()
				closing.Begin(code, reason)
				return
			default:
			}
			select {
			case <-closing.started:
				return
			case <-stopWriter:
				return
			case <-viewer.Done():
				code, reason := viewer.CloseReason()
				closing.Begin(code, reason)
				return
			case <-ticker.C:
				if !authorized() {
					closing.Begin(1008, "Unauthorized")
					return
				}
				if heartbeat && !closing.Active() {
					if err := write([]byte(`{"type":"viewer_heartbeat"}`)); err != nil {
						return
					}
				}
			case <-viewer.Ready():
				if closing.Active() {
					return
				}
				if nativeSelected && !authorized() {
					closing.Begin(1008, "Terminal execution changed")
					return
				}
				event := viewer.Take()
				payload, err := json.Marshal(event)
				if err != nil {
					return
				}
				if err := write(payload); err != nil {
					return
				}
			}
		}
	}()
	defer func() {
		close(stopWriter)
		_ = connection.Close()
		s.sessions.Leave(owner, id, viewer.ID)
		<-writerDone
		toggles.Wait()
	}()
	for {
		kind, payload, err := connection.ReadMessage()
		if err != nil {
			return
		}
		// This goroutine remains the sole reader during closing. Consume only
		// to receive the peer's Close response; never dispatch trailing input.
		if closing.Active() {
			continue
		}
		if kind == websocket.TextMessage && !utf8.Valid(payload) {
			closing.Begin(1007, "Invalid UTF-8")
			continue
		}
		if !authorized() {
			closing.Begin(1008, "Unauthorized")
			continue
		}
		if r.Context().Value(nativeBridgeRouteKey{}) == true && (kind != websocket.TextMessage || !nativeTerminalInputAllowed(payload)) {
			closing.Begin(1008, "Unsupported native terminal input")
			continue
		}
		if r.Context().Value(sessionClientRouteKey{}) == true && (kind != websocket.TextMessage ||
			!nativeTerminalInputAllowed(payload) || !nativeGrant.Scopes.has("terminal.input")) {
			closing.Begin(1008, "Terminal input is not granted or supported")
			continue
		}
		if r.Context().Value(nativeBridgeRouteKey{}) == true && (kind != websocket.TextMessage || !nativeTerminalInputAllowed(payload)) {
			closeSocket(connection, 1008, "Unsupported native terminal input")
			return
		}
		if r.Context().Value(sessionClientRouteKey{}) == true && (kind != websocket.TextMessage ||
			!nativeTerminalInputAllowed(payload) || !nativeGrant.Scopes.has("terminal.input")) {
			closeSocket(connection, 1008, "Terminal input is not granted or supported")
			return
		}
		var message struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Data      string `json:"data"`
			Cols      int    `json:"cols"`
			Rows      int    `json:"rows"`
		}
		if json.Unmarshal(payload, &message) != nil {
			continue
		}
		switch message.Type {
		case "clipboard_reply":
			_ = s.sessions.ClipboardReply(owner, id, viewer.ID, message.RequestID, message.Data)
		case "browser_ack":
			if err := s.sessions.AcknowledgeBrowser(owner, id, message.Data); err != nil {
				viewer.Notify(session.Event{"type": "input_error", "session_id": id, "message": "Could not remember that this sign-in link was opened; it may appear again after reconnecting."})
			}
		case "input":
			if message.Data != "" {
				var err error
				if nativeSelected {
					err = s.sessions.InputAtGeneration(owner, id, message.Data, nativeSelection.Generation)
				} else {
					err = s.sessions.InputIfConnected(owner, id, message.Data)
				}
				if errors.Is(err, session.ErrInputBusy) {
					closing.Begin(1013, "Terminal input is busy")
					continue
				}
				// Undeliverable input is reported to this viewer rather than
				// discarded silently. Bounded so held-down keys stay quiet.
				if err != nil && time.Since(lastInputNotice) >= time.Second {
					lastInputNotice = time.Now()
					viewer.Notify(session.Event{"type": "input_error", "session_id": id, "message": inputErrorMessage(err)})
				}
			}
		case "resize":
			if message.Cols > 0 && message.Cols <= 500 && message.Rows > 0 && message.Rows <= 200 {
				if nativeSelected {
					_ = s.sessions.ResizeAtGeneration(owner, id, message.Cols, message.Rows, nativeSelection.Generation)
				} else {
					_ = s.sessions.Resize(owner, id, message.Cols, message.Rows)
				}
			}
		case "focus":
			if nativeSelected {
				_ = s.sessions.FocusAtGeneration(owner, id, viewer.ID, nativeSelection.Generation)
			} else {
				_ = s.sessions.Focus(owner, id, viewer.ID)
			}
		case "transcript_toggle":
			select {
			case toggleSlots <- struct{}{}:
			default:
				closing.Begin(1013, "Transcript control is busy")
				continue
			}
			toggles.Add(1)
			go func() {
				defer toggles.Done()
				defer func() { <-toggleSlots }()
				_ = s.sessions.ToggleTranscript(owner, id, viewer.ID)
			}()
		}
	}
}
