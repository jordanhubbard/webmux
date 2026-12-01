package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

const presentationWindowTTL = 90 * time.Second

type presentationWindow struct {
	ID, Incarnation, Owner, Label string
	TokenHash                     [32]byte
	ExpiresAtMS                   int64
}
type presentationWindows struct {
	mu      sync.Mutex
	windows map[string]presentationWindow
}

func presentationID() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}
func presentationHash(value string) string {
	v := sha256.Sum256([]byte(value))
	return hex.EncodeToString(v[:])
}
func presentationScope(owner string, g serverGrant) string {
	return presentationHash("presentation/v1\x00" + owner + "\x00" + g.ID)
}

func (s *Server) registerPresentation(mux *http.ServeMux) {
	mux.Handle("POST /api/presentation/windows", s.protected(true, s.presentationRegister))
	mux.Handle("POST /api/presentation/windows/{window}/poll", s.protected(true, s.presentationPoll))
	mux.Handle("POST /api/presentation/windows/{window}/actions", s.protected(true, s.presentationAction))
	mux.Handle("POST /api/presentation/windows/{window}/close", s.protected(true, s.presentationClose))
	// The ordinary owner WebSocket authentication remains authoritative. The
	// operation key supplies only an exact-generation selection, never identity.
	mux.HandleFunc("GET /api/presentation/views/{operation}/terminal", s.presentationTerminal)
	mux.Handle("GET /session-access/v1/runtimes/{runtime}/windows", s.sessionAccessInbound(s.commonPresentationWindows, "view.list", true))
	mux.Handle("POST /session-access/v1/runtimes/{runtime}/windows/{window}/views", s.sessionAccessInbound(s.commonPresentationOpen, "view.open", true))
}

func presentationSameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	} // Authenticated non-browser native clients retain their existing boundary.
	parsed, err := url.Parse(origin)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host == r.Host && parsed.User == nil && parsed.Path == "" && parsed.RawQuery == "" && parsed.Fragment == ""
}
func (s *Server) presentationRegister(w http.ResponseWriter, r *http.Request, owner string) {
	if !presentationSameOrigin(r) || r.URL.RawQuery != "" {
		writeError(w, 403, "presentation_origin_denied")
		return
	}
	var body struct {
		Label string `json:"label"`
	}
	if !decodeJSONLimit(w, r, &body, 1024) {
		return
	}
	body.Label = strings.TrimSpace(body.Label)
	if body.Label == "" || len(body.Label) > 100 || strings.ContainsFunc(body.Label, unicode.IsControl) {
		writeError(w, 400, "invalid_window_label")
		return
	}
	id, err := presentationID()
	if err != nil {
		writeError(w, 503, "window_registration_unavailable")
		return
	}
	incarnation, err := presentationID()
	if err != nil {
		writeError(w, 503, "window_registration_unavailable")
		return
	}
	token, err := presentationID()
	if err != nil {
		writeError(w, 503, "window_registration_unavailable")
		return
	}
	now := time.Now()
	registry := &s.presentation
	registry.mu.Lock()
	if registry.windows == nil {
		registry.windows = map[string]presentationWindow{}
	}
	count := 0
	for key, value := range registry.windows {
		if value.ExpiresAtMS <= now.UnixMilli() {
			delete(registry.windows, key)
		} else if value.Owner == owner {
			count++
		}
	}
	if len(registry.windows) >= 32 || count >= 8 {
		registry.mu.Unlock()
		writeError(w, 429, "window_capacity")
		return
	}
	value := presentationWindow{ID: id, Incarnation: incarnation, Owner: owner, Label: body.Label, TokenHash: sha256.Sum256([]byte(token)), ExpiresAtMS: now.Add(presentationWindowTTL).UnixMilli()}
	registry.windows[id] = value
	registry.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, map[string]any{"contract": protocol.PresentationContract, "window_id": id, "window_incarnation": incarnation, "token": token, "label": body.Label, "expires_at_ms": value.ExpiresAtMS})
}
func (s *Server) presentationWindow(owner, id, incarnation string) (presentationWindow, bool) {
	s.presentation.mu.Lock()
	defer s.presentation.mu.Unlock()
	value, ok := s.presentation.windows[id]
	return value, ok && value.Owner == owner && (incarnation == "" || value.Incarnation == incarnation) && value.ExpiresAtMS > time.Now().UnixMilli()
}
func (s *Server) presentationReceiver(w http.ResponseWriter, r *http.Request, owner string, heartbeat bool) (presentationWindow, bool) {
	if !presentationSameOrigin(r) || r.URL.RawQuery != "" {
		writeError(w, 403, "presentation_origin_denied")
		return presentationWindow{}, false
	}
	token := r.Header.Get("X-WebMux-Window-Token")
	if len(token) != 48 {
		writeError(w, 403, "window_authority_denied")
		return presentationWindow{}, false
	}
	expected := sha256.Sum256([]byte(token))
	s.presentation.mu.Lock()
	defer s.presentation.mu.Unlock()
	value, ok := s.presentation.windows[r.PathValue("window")]
	if !ok || value.Owner != owner || value.ExpiresAtMS <= time.Now().UnixMilli() || subtle.ConstantTimeCompare(expected[:], value.TokenHash[:]) != 1 {
		writeError(w, 403, "window_authority_denied")
		return presentationWindow{}, false
	}
	if heartbeat {
		value.ExpiresAtMS = time.Now().Add(presentationWindowTTL).UnixMilli()
		s.presentation.windows[value.ID] = value
	}
	return value, true
}
func (s *Server) presentationClose(w http.ResponseWriter, r *http.Request, owner string) {
	value, ok := s.presentationReceiver(w, r, owner, false)
	if !ok {
		return
	}
	s.presentation.mu.Lock()
	delete(s.presentation.windows, value.ID)
	s.presentation.mu.Unlock()
	w.WriteHeader(204)
}
func (s *Server) presentationWindowSelection(owner string, g serverGrant, value presentationWindow) (protocol.ResourceSelection, error) {
	runtime, err := s.commonTerminalRuntime(owner, g)
	if err != nil {
		return protocol.ResourceSelection{}, err
	}
	epoch, err := s.nativeSessionHash("cooperating-authority-epoch/v1", g, serverCredential(g.TokenEnv, g.Credential))
	if err != nil {
		return protocol.ResourceSelection{}, err
	}
	revision, err := s.nativeSessionHash("presentation-window/v1", value.ID, value.Incarnation)
	if err != nil {
		return protocol.ResourceSelection{}, err
	}
	expiry := min(value.ExpiresAtMS, time.Now().Add(30*time.Second).UnixMilli())
	return protocol.ResourceSelection{Contract: protocol.ResourceContract, AuthorityID: runtime.AuthorityID, AuthorityEpoch: epoch, HostID: runtime.HostID, RuntimeID: terminalRuntimeID, RuntimeIncarnation: runtime.RuntimeIncarnation, Owner: runtime.Owner, ResourceKind: protocol.PresentationWindowKind, ResourceID: value.ID, ResourceIncarnation: value.Incarnation, Revision: revision, ExpiresAtMS: expiry}, nil
}
func (s *Server) commonPresentationWindows(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != terminalRuntimeID || r.URL.RawQuery != "" {
		writeError(w, 400, "unsupported_presentation_runtime")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	if !presentationPolicyActive(g, time.Now()) {
		writeError(w, 403, "presentation_not_granted")
		return
	}
	windows := []map[string]any{}
	sessions := []commonSession{}
	for _, id := range g.Presentation.Windows.values() {
		value, ok := s.presentationWindow(owner, id, "")
		if !ok {
			continue
		}
		selected, err := s.presentationWindowSelection(owner, g, value)
		if err != nil {
			writeError(w, 503, "window_identity_unavailable")
			return
		}
		windows = append(windows, map[string]any{"display_name": value.Label, "kind": "browser", "selection": selected})
	}
	for _, id := range g.Presentation.Sessions.values() {
		native, err := s.sessions.NativeSelection(owner, id)
		if err != nil {
			continue
		}
		selected, err := s.commonTerminalSession(owner, g, native)
		if err != nil {
			writeError(w, 503, "session_identity_unavailable")
			return
		}
		sessions = append(sessions, selected)
	}
	if !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "presentation_authority_changed")
		return
	}
	writeJSON(w, 200, map[string]any{"contract": protocol.PresentationContract, "windows": windows, "sessions": sessions})
}
func (s *Server) presentationSelection(owner string, g serverGrant, op protocol.ViewOpenOperation) (session.NativeSelection, error) {
	if !presentationPolicyActive(g, time.Now()) || !g.Scopes.has("view.open") || !g.Presentation.Windows.has(op.Window.ResourceID) || !g.Presentation.Sessions.has(op.Target.SessionID) || op.Target.RuntimeID != terminalRuntimeID || op.Window.RuntimeID != terminalRuntimeID {
		return session.NativeSelection{}, errors.New("presentation_not_granted")
	}
	value, ok := s.presentationWindow(owner, op.Window.ResourceID, op.Window.ResourceIncarnation)
	if !ok {
		return session.NativeSelection{}, errors.New("window_unavailable")
	}
	currentWindow, err := s.presentationWindowSelection(owner, g, value)
	if err != nil || protocol.MatchResourceSelection(op.Window, currentWindow, time.Now().UnixMilli()) != nil {
		return session.NativeSelection{}, errors.New("window_selection_changed")
	}
	native, err := s.sessions.NativeSelection(owner, op.Target.SessionID)
	if err != nil {
		return session.NativeSelection{}, errors.New("target_unavailable")
	}
	current, err := s.commonTerminalSession(owner, g, native)
	if err != nil || protocol.MatchSelection(op.Target, current.Selection, time.Now().UnixMilli()) != nil {
		return session.NativeSelection{}, errors.New("target_selection_changed")
	}
	return native, nil
}
func (s *Server) commonPresentationOpen(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != terminalRuntimeID || r.URL.RawQuery != "" {
		writeError(w, 400, "unsupported_presentation_runtime")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxViewOpenBytes))
	if err != nil {
		writeError(w, 413, "presentation_body_unavailable_or_too_large")
		return
	}
	op, err := protocol.DecodeViewOpenOperation(raw)
	if err != nil || op.Window.ResourceID != r.PathValue("window") {
		writeError(w, 400, "invalid_presentation_operation")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	if !presentationPolicyActive(g, time.Now()) || !g.Presentation.Windows.has(op.Window.ResourceID) || !g.Presentation.Sessions.has(op.Target.SessionID) {
		writeError(w, 403, "presentation_not_granted")
		return
	}
	canonical, _ := json.Marshal(op)
	digest := presentationHash(string(canonical))
	scope := presentationScope(owner, g)
	key := storage.PresentationOperationKey(scope, op.RequestID)
	prior, readErr := s.store.Presentation(r.Context(), key)
	if readErr == nil {
		if prior.Digest != digest || prior.Context != string(canonical) || prior.Owner != presentationHash(owner) {
			writeError(w, 409, "presentation_original_conflict")
			return
		}
		s.writePresentationReceipt(w, 200, prior)
		return
	}
	if !errors.Is(readErr, storage.ErrOriginalNotFound) {
		s.uncertainPresentation(w, op)
		return
	}
	native, err := s.presentationSelection(owner, g, op)
	if err != nil || !s.sessionAccessCurrent(r, g) {
		writeError(w, 409, "presentation_selection_or_authority_changed")
		return
	}
	viewID, err := presentationID()
	if err != nil {
		writeError(w, 503, "presentation_admission_unavailable")
		return
	}
	expiry, _ := time.Parse(time.RFC3339, g.Presentation.ExpiresAt)
	phase := "review"
	if g.Presentation.Mode == "automation" {
		phase = "queued"
	}
	receiver, online := s.presentationWindow(owner, op.Window.ResourceID, op.Window.ResourceIncarnation)
	if !online {
		writeError(w, 409, "presentation_window_unavailable")
		return
	}
	record := storage.PresentationOperation{ReceiverHash: hex.EncodeToString(receiver.TokenHash[:]), Account: owner, SessionID: native.Session.ID, Generation: native.Generation, Owner: presentationHash(owner), Scope: scope, GrantID: g.ID, RequestID: op.RequestID, Digest: digest, ViewID: viewID, WindowID: op.Window.ResourceID, WindowIncarnation: op.Window.ResourceIncarnation, Context: string(canonical), Phase: phase, ExpiresAtMS: min(expiry.UnixMilli(), op.Target.ExpiresAtMS, op.Window.ExpiresAtMS)}
	record, err = s.store.AdmitPresentation(r.Context(), record, storage.PresentationLimits{Total: g.Presentation.MaxViews, PerMinute: g.Presentation.PerMinute})
	if err != nil {
		if errors.Is(err, storage.ErrOriginalConflict) || errors.Is(err, storage.ErrOriginalCapacity) {
			writeError(w, 409, "presentation_admission_rejected")
			return
		}
		s.uncertainPresentation(w, op)
		return
	}
	if !s.sessionAccessCurrent(r, g) {
		s.uncertainPresentation(w, op)
		return
	}
	s.writePresentationReceipt(w, 202, record)
}
func (s *Server) uncertainPresentation(w http.ResponseWriter, op protocol.ViewOpenOperation) {
	writeJSON(w, 202, map[string]any{"contract": protocol.PresentationContract, "receipt": map[string]any{"request_id": op.RequestID, "phase": "uncertain", "context": op}})
}
func (s *Server) writePresentationReceipt(w http.ResponseWriter, status int, record storage.PresentationOperation) {
	op, err := protocol.DecodeViewOpenOperation([]byte(record.Context))
	if err != nil {
		writeError(w, 503, "presentation_receipt_unavailable")
		return
	}
	phase := record.Phase
	if phase == "claimed" {
		phase = "uncertain"
	} else if (phase == "queued" || phase == "review") && record.ExpiresAtMS <= time.Now().UnixMilli() {
		phase = "expired"
	}
	_, online := s.presentationWindow(record.Account, record.WindowID, record.WindowIncarnation)
	writeJSON(w, status, map[string]any{"contract": protocol.PresentationContract, "receipt": map[string]any{"request_id": record.RequestID, "view_id": record.ViewID, "phase": phase, "receiver_online": online, "context": op}})
}
func (s *Server) commonPresentationReceipt(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("runtime") != terminalRuntimeID || !protocol.ValidOpaqueID(r.PathValue("request")) {
		writeError(w, 400, "invalid_presentation_operation")
		return
	}
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	if !g.Scopes.has("operation.read") || !g.Scopes.has("view.open") || !presentationPolicyActive(g, time.Now()) {
		writeError(w, 403, "presentation_not_granted")
		return
	}
	record, err := s.store.Presentation(r.Context(), storage.PresentationOperationKey(presentationScope(owner, g), r.PathValue("request")))
	if err != nil {
		if errors.Is(err, storage.ErrOriginalNotFound) {
			writeError(w, 404, "presentation_original_unavailable")
		} else {
			writeError(w, 503, "presentation_receipt_unavailable")
		}
		return
	}
	op, err := protocol.DecodeViewOpenOperation([]byte(record.Context))
	runtime, runtimeErr := s.commonTerminalRuntime(owner, g)
	if err != nil || runtimeErr != nil || record.Account != owner || record.Owner != presentationHash(owner) || !g.Presentation.Windows.has(record.WindowID) || !g.Presentation.Sessions.has(record.SessionID) || op.Window.AuthorityID != runtime.AuthorityID || op.Window.HostID != runtime.HostID || op.Window.Owner != runtime.Owner || op.Target.AuthorityID != runtime.AuthorityID || op.Target.HostID != runtime.HostID || op.Target.Owner != runtime.Owner || !s.sessionAccessCurrent(r, g) {
		writeError(w, 403, "presentation_authority_changed")
		return
	}
	s.writePresentationReceipt(w, 200, record)
}
func (s *Server) presentationCurrent(record storage.PresentationOperation, owner string) (protocol.ViewOpenOperation, error) {
	if record.Account != owner || record.Owner != presentationHash(owner) {
		return protocol.ViewOpenOperation{}, errors.New("presentation_owner_changed")
	}
	op, err := protocol.DecodeViewOpenOperation([]byte(record.Context))
	if err != nil {
		return op, err
	}
	directory, err := s.serverDirectory()
	if err != nil {
		return op, err
	}
	for _, g := range directory.Grants {
		if g.ID == record.GrantID && g.Owner == owner {
			if !s.federationAdmin(owner) {
				return op, errors.New("presentation_owner_changed")
			}
			native, err := s.presentationSelection(owner, g, op)
			if err != nil || native.Generation != record.Generation || native.Session.ID != record.SessionID {
				return op, errors.New("presentation_authority_or_target_changed")
			}
			return op, nil
		}
	}
	return op, errors.New("presentation_grant_revoked")
}
func (s *Server) presentationRow(record storage.PresentationOperation) map[string]any {
	op, err := protocol.DecodeViewOpenOperation([]byte(record.Context))
	if err != nil {
		return nil
	}
	title := "Session view"
	if native, err := s.sessions.NativeSelection(record.Account, record.SessionID); err == nil {
		title = strings.Join(strings.Fields(native.Session.Title), " ")
	}
	return map[string]any{"operation_id": storage.PresentationOperationKey(record.Scope, record.RequestID), "view_id": record.ViewID, "title": title, "session_id": record.SessionID, "phase": record.Phase, "expires_at_ms": record.ExpiresAtMS, "request": op, "requester": record.GrantID}
}
func (s *Server) presentationPoll(w http.ResponseWriter, r *http.Request, owner string) {
	value, ok := s.presentationReceiver(w, r, owner, true)
	if !ok {
		return
	}
	records, err := s.store.PresentationsForWindow(r.Context(), presentationHash(owner), value.ID, value.Incarnation)
	if err != nil {
		writeError(w, 503, "presentation_receipts_unavailable")
		return
	}
	rows := []map[string]any{}
	for _, record := range records {
		if record.Phase != "review" && record.Phase != "queued" && record.Phase != "claimed" {
			continue
		}
		if record.Phase != "claimed" {
			if _, err := s.presentationCurrent(record, owner); err != nil {
				continue
			}
		}
		if row := s.presentationRow(record); row != nil {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i]["operation_id"].(string) < rows[j]["operation_id"].(string) })
	writeJSON(w, 200, map[string]any{"contract": protocol.PresentationContract, "requests": rows, "expires_at_ms": value.ExpiresAtMS})
}
func (s *Server) presentationAction(w http.ResponseWriter, r *http.Request, owner string) {
	if !presentationSameOrigin(r) || r.URL.RawQuery != "" {
		writeError(w, 403, "presentation_origin_denied")
		return
	}
	var body struct {
		OperationID string `json:"operation_id"`
		Action      string `json:"action"`
		ViewID      string `json:"view_id,omitempty"`
		Visible     bool   `json:"visible,omitempty"`
	}
	raw, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	fields, decodeErr := protocol.DecodeObject(raw, 2048, 4)
	if readErr != nil || decodeErr != nil || fields["operation_id"] == nil || fields["action"] == nil {
		writeError(w, 400, "invalid_presentation_action")
		return
	}
	for key := range fields {
		if key != "operation_id" && key != "action" && key != "view_id" && key != "visible" {
			writeError(w, 400, "invalid_presentation_action")
			return
		}
	}
	if json.Unmarshal(raw, &body) != nil {
		writeError(w, 400, "invalid_presentation_action")
		return
	}
	record, err := s.store.Presentation(r.Context(), body.OperationID)
	if err != nil || record.Account != owner || record.Owner != presentationHash(owner) || record.WindowID != r.PathValue("window") {
		writeError(w, 404, "presentation_request_unavailable")
		return
	}
	if body.Action == "rendered" {
		// A positive original-render acknowledgment grants no new effect. It may
		// settle a consumed intent after lease/selection expiry or server restart,
		// but only with the original document's private proof and exact view ID.
		token := r.Header.Get("X-WebMux-Window-Token")
		observed := presentationHash(token)
		if len(token) != 48 || subtle.ConstantTimeCompare([]byte(observed), []byte(record.ReceiverHash)) != 1 || body.ViewID != record.ViewID || !body.Visible {
			writeError(w, 403, "visible_view_ack_required")
			return
		}
		record, first, err := s.store.TransitionPresentation(r.Context(), body.OperationID, presentationHash(owner), record.WindowID, record.WindowIncarnation, "claimed", "rendered")
		if err != nil {
			writeError(w, 409, "presentation_transition_refused")
			return
		}
		writeJSON(w, 200, map[string]any{"contract": protocol.PresentationContract, "first": first, "request": s.presentationRow(record)})
		return
	}
	value, ok := s.presentationReceiver(w, r, owner, false)
	if !ok {
		return
	}
	if record.WindowIncarnation != value.Incarnation {
		writeError(w, 404, "presentation_request_unavailable")
		return
	}
	if body.Action == "claim" && (record.Phase == "claimed" || record.Phase == "rendered") {
		writeJSON(w, 200, map[string]any{"contract": protocol.PresentationContract, "first": false, "request": s.presentationRow(record)})
		return
	}
	if body.Action != "deny" {
		if _, err := s.presentationCurrent(record, owner); err != nil {
			writeError(w, 409, "presentation_authority_or_target_changed")
			return
		}
	}
	from, to := "", ""
	switch body.Action {
	case "approve":
		from, to = "review", "queued"
	case "deny":
		from, to = "review", "rejected"
	case "claim":
		from, to = "queued", "claimed"
	default:
		writeError(w, 400, "invalid_presentation_action")
		return
	}
	record, first, err := s.store.TransitionPresentation(r.Context(), body.OperationID, presentationHash(owner), value.ID, value.Incarnation, from, to)
	if err != nil {
		writeError(w, 409, "presentation_transition_refused")
		return
	}
	writeJSON(w, 200, map[string]any{"contract": protocol.PresentationContract, "first": first, "request": s.presentationRow(record)})
}
func (s *Server) presentationTerminal(w http.ResponseWriter, r *http.Request) {
	for key, values := range r.URL.Query() {
		if (key != "token" && key != "ticket" && key != "snapshot_profile") || len(values) != 1 || len(values[0]) > 4096 {
			writeError(w, 400, "invalid_presentation_terminal_option")
			return
		}
	}

	key := r.PathValue("operation")
	record, err := s.store.Presentation(r.Context(), key)
	if err != nil || (record.Phase != "claimed" && record.Phase != "rendered") {
		writeError(w, 404, "presentation_view_unavailable")
		return
	}
	if _, ok := s.presentationWindow(record.Account, record.WindowID, record.WindowIncarnation); !ok {
		writeError(w, 404, "presentation_window_unavailable")
		return
	}
	// Existing owner authentication and per-message generation checks remain in
	// terminalSocket. A remote view.open credential cannot authenticate here.
	r.SetPathValue("id", record.SessionID)
	bound := nativeTerminalSelection{Owner: record.Account, ID: record.SessionID, Generation: record.Generation}
	s.terminalSocket(w, r.WithContext(context.WithValue(r.Context(), nativeTerminalSelectionKey{}, bound)))
}
