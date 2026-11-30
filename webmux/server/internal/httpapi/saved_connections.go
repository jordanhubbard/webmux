package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Saved-connection access is an explicit extension of an owner terminal grant.
// These DTOs intentionally exclude credential paths, passwords and key material.
type savedHostView struct {
	ID        string `json:"id"`
	Hostname  string `json:"hostname"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	Transport string `json:"transport"`
	KeyID     string `json:"key_id"`
}
type savedKeyView struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Encrypted   bool   `json:"encrypted"`
}
type savedConnectionCatalog struct {
	Contract            string          `json:"contract"`
	Owner               string          `json:"owner"`
	Revision            string          `json:"revision"`
	Hosts               []savedHostView `json:"hosts"`
	Keys                []savedKeyView  `json:"keys"`
	CredentialsExported bool            `json:"credentials_exported"`
}

const savedConnectionsLimit = 512 * 1024

func savedString(record catalogRecord, key string, maximum int) (string, error) {
	value, exists := record[key]
	if !exists || value == nil {
		return "", nil
	}
	text, ok := value.(string)
	if !ok || len(text) > maximum || strings.ContainsFunc(text, unicode.IsControl) {
		return "", errors.New("invalid saved connection metadata")
	}
	return text, nil
}
func (s *Server) savedConnectionCatalog(owner string) (savedConnectionCatalog, error) {
	var hosts hostsConfig
	var keys keysConfig
	version, err := s.store.ReadConfigSnapshot(map[string]any{"hosts.yaml": &hosts, "keys.yaml": &keys})
	if err != nil {
		return savedConnectionCatalog{}, err
	}
	return s.savedConnectionCatalogFrom(owner, hosts, keys, version)
}
func (s *Server) savedConnectionCatalogFrom(owner string, hosts hostsConfig, keys keysConfig, version string) (savedConnectionCatalog, error) {
	if hosts.Hosts == nil || keys.Keys == nil || len(hosts.Hosts) > 512 || len(keys.Keys) > 512 {
		return savedConnectionCatalog{}, errors.New("saved connection inventory limit")
	}
	// The opaque revision binds all stored connection/key selection metadata and
	// the receiving owner and observed snapshot version, including in-process ABA
	// writes. It is not a bearer capability or a credential digest.
	raw, err := json.Marshal([]any{"webmux-saved-connections/v1", owner, version, hosts, keys})
	if err != nil || len(version) != 64 || len(raw) > savedConnectionsLimit || s.nativeBridgeSecret == ([32]byte{}) {
		return savedConnectionCatalog{}, errors.New("saved connection revision unavailable")
	}
	mac := hmac.New(sha256.New, s.nativeBridgeSecret[:])
	_, _ = mac.Write(raw)
	result := savedConnectionCatalog{Contract: "webmux-saved-connections/v1", Owner: owner, Revision: hex.EncodeToString(mac.Sum(nil)), Hosts: []savedHostView{}, Keys: []savedKeyView{}}
	seen := map[string]bool{}
	for _, r := range hosts.Hosts {
		var h savedHostView
		if h.ID, err = savedString(r, "id", 64); err != nil || !federationID.MatchString(h.ID) || seen[h.ID] {
			return savedConnectionCatalog{}, errors.New("invalid saved host identity")
		}
		seen[h.ID] = true
		if h.Hostname, err = savedString(r, "hostname", 1024); err != nil || h.Hostname == "" {
			return savedConnectionCatalog{}, errors.New("invalid saved host")
		}
		if h.Username, err = savedString(r, "username", 256); err != nil {
			return savedConnectionCatalog{}, err
		}
		if h.Transport, err = savedString(r, "transport", 64); err != nil {
			return savedConnectionCatalog{}, err
		}
		if h.Transport == "" {
			h.Transport = "ssh"
		}
		if h.KeyID, err = savedString(r, "key_id", 64); err != nil || h.KeyID != "" && !federationID.MatchString(h.KeyID) {
			return savedConnectionCatalog{}, errors.New("invalid saved key identity")
		}
		h.Port = 22
		if p, ok := r["port"]; ok {
			switch n := p.(type) {
			case int:
				h.Port = n
			case int64:
				h.Port = int(n)
			default:
				return savedConnectionCatalog{}, errors.New("invalid saved port")
			}
		}
		if h.Port < 1 || h.Port > 65535 {
			return savedConnectionCatalog{}, errors.New("invalid saved port")
		}
		result.Hosts = append(result.Hosts, h)
	}
	seen = map[string]bool{}
	for _, r := range keys.Keys {
		var k savedKeyView
		if k.ID, err = savedString(r, "id", 64); err != nil || !federationID.MatchString(k.ID) || seen[k.ID] {
			return savedConnectionCatalog{}, errors.New("invalid saved key identity")
		}
		seen[k.ID] = true
		if k.Type, err = savedString(r, "type", 64); err != nil {
			return savedConnectionCatalog{}, err
		}
		if k.Description, err = savedString(r, "description", 512); err != nil {
			return savedConnectionCatalog{}, err
		}
		if value, ok := r["encrypted"]; ok {
			var valid bool
			k.Encrypted, valid = value.(bool)
			if !valid {
				return savedConnectionCatalog{}, errors.New("invalid saved key metadata")
			}
		}
		result.Keys = append(result.Keys, k)
	}
	return result, nil
}
func (s *Server) listSavedConnections(w http.ResponseWriter, r *http.Request, owner string) {
	expected, incoming := r.Context().Value(federationContextKey{}).(serverGrant)
	if incoming && !expected.SavedConnections {
		writeError(w, 403, "Saved connections are not shared with this peer")
		return
	}
	value, err := s.savedConnectionCatalog(owner)
	if err != nil {
		writeError(w, 503, "Saved connection metadata is unavailable")
		return
	}
	if incoming {
		current, valid := s.federationGrant(r)
		if !valid || current != expected {
			writeError(w, 403, "Saved connection authority changed")
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, value)
}
func (s *Server) proxySavedConnections(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	if r.PathValue("server") == "local" {
		s.listSavedConnections(w, r, owner)
		return
	}
	peer, token, err := s.nativeAwarePeer(r, r.PathValue("server"))
	if err != nil {
		writeError(w, 503, "Connected server is unavailable")
		return
	}
	if !peer.SavedConnections {
		writeError(w, 403, "Saved connections are not enabled for this server")
		return
	}
	target, _ := url.Parse(peer.URL)
	target.Path = "/api/federation/saved-connections"
	target.RawQuery = ""
	target.Fragment = ""
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	outgoing, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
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
		writeError(w, 502, "Connected server saved connections are unavailable")
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		status := 502
		if response.StatusCode == 403 {
			status = 403
		}
		writeError(w, status, "Connected server did not authorize saved connections")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, savedConnectionsLimit+1))
	if err != nil || len(raw) > savedConnectionsLimit {
		writeError(w, 502, "Connected server saved connections exceed their limit")
		return
	}
	var value savedConnectionCatalog
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&value); err != nil || decoder.Decode(&struct{}{}) != io.EOF || value.Contract != "webmux-saved-connections/v1" || value.CredentialsExported || len(value.Hosts) > 512 || len(value.Keys) > 512 || len(value.Revision) != 64 || value.Owner == "" {
		writeError(w, 502, "Connected server saved connection contract is unavailable")
		return
	}
	if _, err = hex.DecodeString(value.Revision); err != nil {
		writeError(w, 502, "Connected server saved connection revision is unavailable")
		return
	}
	if peer.Identity != (nodeIdentity{}) && value.Owner != peer.Identity.Owner {
		writeError(w, 502, "Connected server saved connection owner changed")
		return
	}
	current, currentToken, err := s.peer(peer.ID)
	if err != nil || current != peer || currentToken != token {
		writeError(w, 409, "Connected server authority changed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, value)
}
