package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
)

type commonPeerTerminalKey struct{}
type commonPeerTerminalPlan struct {
	path      string
	selection string
}

func (s *Server) commonPeerTerminal(w http.ResponseWriter, r *http.Request, owner string) {
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonTerminalStream(w, r, owner)
		return
	}
	if !protocol.ValidOpaqueID(r.PathValue("runtime")) || !protocol.ValidOpaqueID(r.PathValue("id")) {
		writeError(w, 400, "invalid_session")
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
	runtime, err := s.commonPeerRuntime(r, peer)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	if !containsCapability(runtime.Capabilities, "terminal.observe") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	if selected.AuthorityID != runtime.AuthorityID || selected.HostID != runtime.HostID ||
		selected.RuntimeID != runtime.RuntimeID || selected.RuntimeIncarnation != runtime.RuntimeIncarnation ||
		selected.Owner != runtime.Owner || selected.SessionID != r.PathValue("id") || selected.ExpiresAtMS <= time.Now().UnixMilli() {
		writeError(w, 409, "selection_changed_or_expired")
		return
	}
	release, ok := s.reserveNativeTerminalStream(peer.grant.ID)
	if !ok {
		writeError(w, 503, "terminal_capacity")
		return
	}
	defer release()
	if !s.commonPeerCurrent(r) {
		writeError(w, 409, "peer_authority_changed")
		return
	}
	encoded, _ := json.Marshal(selected)
	plan := commonPeerTerminalPlan{path: runtimeBasePath(runtime.RuntimeID) + "/sessions/" + url.PathEscape(selected.SessionID) + "/terminal", selection: string(encoded)}
	s.serverTerminal(w, r.WithContext(context.WithValue(r.Context(), commonPeerTerminalKey{}, plan)))
}
func commonPeerRow(row *commonSession, runtime commonRuntime, g serverGrant) bool {
	caps := row.Capabilities
	if !commonHTTPRow(row, runtime, g) {
		return false
	}
	row.Capabilities = commonPeerCapabilities(caps, g)
	return true
}
