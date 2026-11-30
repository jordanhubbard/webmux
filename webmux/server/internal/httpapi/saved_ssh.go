package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

type savedSSHRequest struct {
	CatalogRevision string  `json:"catalog_revision"`
	HostID          string  `json:"host_id"`
	KeyID           *string `json:"key_id,omitempty"`
	Cols            int     `json:"cols"`
	Rows            int     `json:"rows"`
}
type savedSSHReceipt struct {
	Revision string `json:"session_revision"`
	Contract string `json:"contract"`
	ID       string `json:"id"`
	State    string `json:"state"`
	Created  bool   `json:"created"`
}

func decodeSavedSSH(w http.ResponseWriter, r *http.Request) (savedSSHRequest, bool) {
	var input savedSSHRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		len(input.CatalogRevision) != 64 || !federationID.MatchString(input.HostID) ||
		input.KeyID != nil && *input.KeyID != "" && !federationID.MatchString(*input.KeyID) ||
		input.Cols < 1 || input.Cols > 500 || input.Rows < 1 || input.Rows > 200 {
		writeError(w, 400, "Choose a saved SSH connection with a fresh catalog revision")
		return input, false
	}
	return input, true
}
func (s *Server) selectSavedSSH(owner string, input savedSSHRequest) (session.CreateRequest, error) {
	var hosts hostsConfig
	var keys keysConfig
	version, err := s.store.ReadConfigSnapshot(map[string]any{"hosts.yaml": &hosts, "keys.yaml": &keys})
	if err != nil {
		return session.CreateRequest{}, errors.New("saved SSH catalog unavailable")
	}
	catalog, err := s.savedConnectionCatalogFrom(owner, hosts, keys, version)
	if err != nil || !hmac.Equal([]byte(catalog.Revision), []byte(input.CatalogRevision)) {
		return session.CreateRequest{}, errors.New("saved SSH selection changed")
	}
	var selected *savedHostView
	for i := range catalog.Hosts {
		if catalog.Hosts[i].ID == input.HostID {
			selected = &catalog.Hosts[i]
			break
		}
	}
	if selected == nil || selected.Transport != "ssh" || selected.Username == "" {
		return session.CreateRequest{}, errors.New("saved SSH host unavailable")
	}
	keyID := selected.KeyID
	if input.KeyID != nil {
		keyID = *input.KeyID
	}
	// Copy the selected private path from this same snapshot. The launcher never
	// rereads a changed key ID for this first launch. Paths stay server-side.
	keyPath := ""
	if keyID != "" {
		found := false
		for _, key := range keys.Keys {
			if key["id"] == keyID {
				keyPath, err = savedString(key, "private_key_path", 4096)
				if err != nil || keyPath == "" {
					return session.CreateRequest{}, errors.New("saved SSH key unavailable")
				}
				found = true
				break
			}
		}
		if !found {
			return session.CreateRequest{}, errors.New("saved SSH key unavailable")
		}
	}
	// Do not pass HostID: Broker.Create intentionally rereads a saved host by ID.
	// Explicit captured fields preserve this exact selection if the catalog edits.
	return session.CreateRequest{Hostname: selected.Hostname, Port: selected.Port, Username: selected.Username,
		Transport: "ssh", KeyID: keyID, ResolvedKeyPath: &keyPath, Cols: input.Cols, Rows: input.Rows}, nil
}
func (s *Server) authorizeSavedSSHFirstLaunch(r *http.Request, expected serverGrant, owner string, input savedSSHRequest, captured session.CreateRequest) error {
	current, valid := s.federationGrant(r)
	if r.Context().Err() != nil || !valid || current != expected || serverGrantKind(expected) == nativeBridgeGrantKind && !s.nativeBridgeCurrent(r, expected) {
		return errors.New("saved SSH authority changed")
	}
	selected, err := s.selectSavedSSH(owner, input)
	if err != nil || !sameCapturedConnection(captured, selected) {
		return errors.New("saved SSH selection changed")
	}
	return nil
}

func (s *Server) createSavedSSH(w http.ResponseWriter, r *http.Request, owner string) {
	expected, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !expected.SavedConnections {
		writeError(w, 403, "Saved SSH connections are not enabled")
		return
	}
	input, ok := decodeSavedSSH(w, r)
	if !ok {
		return
	}
	selection, err := s.selectSavedSSH(owner, input)
	if err != nil {
		writeError(w, 409, "Saved SSH selection changed or is unavailable; refresh the catalog")
		return
	}
	current, valid := s.federationGrant(r)
	if !valid || current != expected || serverGrantKind(expected) == nativeBridgeGrantKind && !s.nativeBridgeCurrent(r, expected) {
		writeError(w, 403, "Saved SSH authority changed")
		return
	}
	captured := selection
	selection.AuthorizeFirstLaunch = func() error {
		return s.authorizeSavedSSHFirstLaunch(r, expected, owner, input, captured)
	}
	value, err := s.sessions.Create(owner, selection)
	if err != nil {
		s.sessionError(w, err, "Saved SSH connection was not created")
		return
	}
	selected, selectionErr := s.sessions.NativeSelection(owner, value.ID)
	revision, revisionErr := s.nativeSessionRevision(expected, selected)
	if selectionErr != nil || revisionErr != nil || !s.currentTerminalGrant(r, expected) {
		writeError(w, 409, "Saved SSH creation result is unknown; refresh sessions")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// Creation is not a successful SSH authentication receipt. State may be error
	// or connecting; observe the terminal for prompts and connection progress.
	writeJSON(w, 201, savedSSHReceipt{Revision: revision, Contract: "webmux-saved-ssh/v1", ID: value.ID, State: value.State, Created: true})
}
func (s *Server) proxyCreateSavedSSH(w http.ResponseWriter, r *http.Request, owner string) {
	if r.PathValue("server") == "local" {
		s.createSavedSSH(w, r, owner)
		return
	}
	peer, token, err := s.nativeAwarePeer(r, r.PathValue("server"))
	if err != nil || !peer.SavedConnections {
		writeError(w, 403, "Saved SSH connections are not enabled for this server")
		return
	}
	input, ok := decodeSavedSSH(w, r)
	if !ok {
		return
	}
	raw, _ := json.Marshal(input)
	target, _ := url.Parse(peer.URL)
	target.Path = "/api/federation/saved-sessions"
	target.RawQuery = ""
	target.Fragment = ""
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	// A non-rewindable body, fresh direct connection and no redirects ensure that
	// a lost creation response cannot trigger transparent mutation replay.
	outgoing, err := http.NewRequestWithContext(ctx, "POST", target.String(), io.NopCloser(bytes.NewReader(raw)))
	if err != nil {
		writeError(w, 503, "Saved SSH connection is unavailable")
		return
	}
	outgoing.Header = nodeScopeHeaders(peer, token)
	outgoing.Header.Set("Content-Type", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	transport.DisableKeepAlives = true
	defer transport.CloseIdleConnections()
	if peer.Identity != (nodeIdentity{}) {
		transport.DialTLSContext = s.nodePeerDialer(peer, token)
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if g, exists := r.Context().Value(federationContextKey{}).(serverGrant); !exists || !s.nativeBridgeCurrent(r, g) {
		writeError(w, 403, "Saved SSH authority changed")
		return
	}
	response, err := client.Do(outgoing)
	if err != nil {
		writeError(w, 502, "Saved SSH creation result is unknown; refresh sessions before trying again")
		return
	}
	defer response.Body.Close()
	if response.StatusCode != 201 {
		status := 502
		if response.StatusCode == 400 || response.StatusCode == 403 || response.StatusCode == 409 {
			status = response.StatusCode
		}
		writeError(w, status, "Saved SSH connection was not confirmed; refresh sessions and the saved catalog before trying again")
		return
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil || len(payload) > 4096 {
		writeError(w, 502, "Saved SSH creation result is unknown; refresh sessions")
		return
	}
	var receipt savedSSHReceipt
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&receipt) != nil || decoder.Decode(&struct{}{}) != io.EOF || receipt.Contract != "webmux-saved-ssh/v1" || len(receipt.Revision) != 64 || !receipt.Created || !federationID.MatchString(receipt.ID) || (receipt.State != "connecting" && receipt.State != "connected" && receipt.State != "error" && receipt.State != "disconnected") {
		writeError(w, 502, "Saved SSH creation result is unknown; refresh sessions")
		return
	}
	g, _ := r.Context().Value(federationContextKey{}).(serverGrant)
	if _, _, err = s.nativeAwarePeer(r, peer.ID); err != nil || !s.nativeBridgeCurrent(r, g) {
		writeError(w, 409, "Saved SSH creation result is unknown because authority changed; refresh sessions")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, receipt)
}
