package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/credentialhub"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

var serverEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func sessionPeerCredential(p serverPeer) string {
	if p.SessionTokenEnv != "" || p.SessionCredential != "" {
		return serverCredential(p.SessionTokenEnv, p.SessionCredential)
	}
	return serverCredential(p.TokenEnv, p.Credential)
}

func serverCredential(env, saved string) string {
	if saved != "" {
		return saved
	}
	return os.Getenv(env)
}

func validServerCredential(env, saved string) bool {
	if saved == "" {
		return serverEnvName.MatchString(env)
	}
	return env == "" && validSavedCredential(saved)
}

func validSavedCredential(value string) bool {
	if len(value) < 32 || len(value) > 4096 {
		return false
	}
	for _, c := range value {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}

// Explicit response types keep credentials out of every directory read API.
type managedPeer struct {
	SessionCredentialReady   bool               `json:"session_credential_ready"`
	SessionOwner             string             `json:"session_owner,omitempty"`
	SessionPrincipal         protocol.Principal `json:"session_principal,omitempty"`
	SessionRuntimes          sessionGrantSet    `json:"session_runtimes,omitempty"`
	SavedConnections         bool               `json:"saved_connections,omitempty"`
	CoordinationHandoff      bool               `json:"coordination_handoff,omitempty"`
	CoordinationWork         bool               `json:"coordination_work,omitempty"`
	CoordinationReservations bool               `json:"coordination_reservations,omitempty"`
	CoordinationMessages     bool               `json:"coordination_messages,omitempty"`
	CoordinationOwner        string             `json:"coordination_owner,omitempty"`
	ID                       string             `json:"id"`
	Name                     string             `json:"name"`
	URL                      string             `json:"url"`
	AllowHTTP                bool               `json:"allow_http"`
	TokenEnv                 string             `json:"token_env"`
	CredentialReady          bool               `json:"credential_ready"`
	ExpectedNodeID           string             `json:"expected_node_id,omitempty"`
	Identity                 nodeIdentity       `json:"identity"`
}
type managedGrant struct {
	Presentation             presentationGrantPolicy `json:"presentation,omitempty,omitzero"`
	Scopes                   sessionGrantSet         `json:"scopes,omitempty"`
	Runtimes                 sessionGrantSet         `json:"runtimes,omitempty"`
	Kind                     string                  `json:"kind,omitempty"`
	NativeBridge             bool                    `json:"native_bridge,omitempty"`
	ExpiresAt                string                  `json:"expires_at,omitempty"`
	SavedConnections         bool                    `json:"saved_connections,omitempty"`
	CredentialSharing        bool                    `json:"credential_sharing"`
	CoordinationHandoff      bool                    `json:"coordination_handoff,omitempty"`
	CoordinationWork         bool                    `json:"coordination_work,omitempty"`
	CoordinationReservations bool                    `json:"coordination_reservations,omitempty"`
	CoordinationMessages     bool                    `json:"coordination_messages,omitempty"`
	SourceNode               string                  `json:"source_node_id,omitempty"`
	SourceOwner              string                  `json:"source_owner,omitempty"`
	Coordination             bool                    `json:"coordination,omitempty"`
	ID                       string                  `json:"id"`
	Owner                    string                  `json:"owner"`
	TokenEnv                 string                  `json:"token_env"`
	CredentialReady          bool                    `json:"credential_ready"`
}

func (s *Server) getServerDirectory(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	d, err := s.serverDirectory()
	if err != nil {
		writeError(w, 500, "Cannot read servers.yaml; correct its configuration before managing servers")
		return
	}
	peers := []managedPeer{}
	grants := []managedGrant{}
	for _, p := range d.Servers {
		peers = append(peers, managedPeer{SessionCredentialReady: p.SessionOwner != "" && validSavedCredential(sessionPeerCredential(p)), SessionOwner: p.SessionOwner, SessionPrincipal: p.SessionPrincipal, SessionRuntimes: p.SessionRuntimes, SavedConnections: p.SavedConnections, CoordinationHandoff: p.CoordinationHandoff, CoordinationWork: p.CoordinationWork, CoordinationReservations: p.CoordinationReservations, CoordinationMessages: p.CoordinationMessages, CoordinationOwner: p.CoordinationOwner, ID: p.ID, Name: p.Name, URL: p.URL, AllowHTTP: p.AllowHTTP, TokenEnv: p.TokenEnv, CredentialReady: validSavedCredential(serverCredential(p.TokenEnv, p.Credential)), Identity: p.Identity, ExpectedNodeID: p.ExpectedNodeID})
	}
	for _, g := range d.Grants {
		grants = append(grants, managedGrant{Presentation: g.Presentation, Scopes: g.Scopes, Runtimes: g.Runtimes, CredentialSharing: g.CredentialSharing, Kind: g.Kind, NativeBridge: g.NativeBridge, ExpiresAt: g.ExpiresAt, SavedConnections: g.SavedConnections, CoordinationHandoff: g.CoordinationHandoff, CoordinationWork: g.CoordinationWork, CoordinationReservations: g.CoordinationReservations, CoordinationMessages: g.CoordinationMessages, SourceNode: g.SourceNode, SourceOwner: g.SourceOwner, Coordination: g.Coordination, ID: g.ID, Owner: g.Owner, TokenEnv: g.TokenEnv, CredentialReady: validSavedCredential(serverCredential(g.TokenEnv, g.Credential))})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"servers": peers, "grants": grants})
}

// A blank credential preserves the existing source when token_env is unchanged.
// Supplying a credential switches to private, file-backed storage atomically.
func updateServerCredential(env, credential string, oldEnv, oldCredential string) (string, string) {
	if credential != "" {
		return "", credential
	}
	if env == oldEnv {
		return env, oldCredential
	}
	return env, ""
}

type directoryValidation struct{ error }

func (s *Server) changeServerDirectory(w http.ResponseWriter, change func(*serverDirectory) error) bool {
	err := storage.UpdateConfigOrCreate(s.store, "servers.yaml", serverDirectory{Version: 1}, func(d *serverDirectory) error {
		if err := change(d); err != nil {
			return directoryValidation{err}
		}
		if err := validateServerDirectory(*d); err != nil {
			return directoryValidation{err}
		}
		return nil
	})
	if err != nil {
		var validation directoryValidation
		if errors.As(err, &validation) {
			writeError(w, 400, validation.Error())
		} else {
			writeError(w, 500, "Cannot save servers.yaml; check the server configuration file")
		}
		return false
	}
	w.WriteHeader(http.StatusNoContent)
	return true
}

func (s *Server) saveServerPeer(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	var body struct {
		SessionCredential        *string             `json:"session_credential"`
		SessionOwner             *string             `json:"session_owner"`
		SessionPrincipal         *protocol.Principal `json:"session_principal"`
		SessionRuntimes          *sessionGrantSet    `json:"session_runtimes"`
		SavedConnections         *bool               `json:"saved_connections"`
		CoordinationHandoff      *bool               `json:"coordination_handoff"`
		CoordinationWork         *bool               `json:"coordination_work"`
		CoordinationReservations *bool               `json:"coordination_reservations"`
		CoordinationMessages     *bool               `json:"coordination_messages"`
		CoordinationOwner        *string             `json:"coordination_owner"`
		ExpectedNodeID           *string             `json:"expected_node_id"`
		Name                     string              `json:"name"`
		URL                      string              `json:"url"`
		AllowHTTP                bool                `json:"allow_http"`
		TokenEnv                 string              `json:"token_env"`
		Credential               string              `json:"credential"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.SessionCredential != nil && !validSavedCredential(*body.SessionCredential) {
		writeError(w, 400, "Native session credential must contain 32–4096 printable ASCII characters without spaces")
		return
	}
	if body.Credential != "" && !validSavedCredential(body.Credential) {
		writeError(w, 400, "Credential must contain 32–4096 printable ASCII characters without spaces")
		return
	}
	if body.CoordinationOwner != nil && *body.CoordinationOwner != "" && !s.federationOwnerAllowed(*body.CoordinationOwner) {
		writeError(w, 400, "Coordination mapping must name an existing local account")
		return
	}
	if body.SessionOwner != nil && *body.SessionOwner != "" && !s.federationOwnerAllowed(*body.SessionOwner) {
		writeError(w, 400, "Common session mapping must name an existing local account")
		return
	}
	// Native credential rotation is explicit and read-only preflighted outside
	// the config lock. A coordination-only grant cannot be marked native-ready.
	var checked *serverPeer
	if body.SessionCredential != nil {
		d, err := s.serverDirectory()
		if err != nil {
			writeError(w, 503, "peer_directory_unavailable")
			return
		}
		for _, p := range d.Servers {
			if p.ID == r.PathValue("server") {
				prior := p
				checked = &prior
				break
			}
		}
		if checked == nil || checked.SessionOwner != owner || checked.SessionOwner == "" || strings.TrimSpace(body.URL) != checked.URL {
			writeError(w, 400, "Native credential rotation requires an existing session enrollment at the same destination")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		code, raw, err := s.commonPeerRequest(ctx, commonPeerSelection{peer: *checked, token: *body.SessionCredential}, "GET", "/session-access/v1", "", nil)
		if err != nil || code != 200 {
			writePeerDescriptionError(w, code, err)
			return
		}
		var desc commonPeerDescription
		if json.Unmarshal(raw, &desc) != nil || desc.Contract != protocol.Contract || desc.Principal != checked.SessionPrincipal || desc.Runtimes == nil {
			writeError(w, 400, "Native session grant returned a different identity or invalid contract")
			return
		}
		for _, id := range checked.SessionRuntimes.values() {
			found := false
			for _, runtime := range desc.Runtimes {
				if runtime.RuntimeID == id && validCommonRuntime(runtime) &&
					containsCapability(runtime.Capabilities, "session.list") && containsCapability(runtime.Capabilities, "session.status") {
					found = true
				}
			}
			if !found {
				writeError(w, 400, "Native session grant is missing an enrolled runtime audience or session-read permission")
				return
			}
		}
	}
	s.changeServerDirectory(w, func(d *serverDirectory) error {
		p := serverPeer{ID: r.PathValue("server"), Name: strings.TrimSpace(body.Name), URL: strings.TrimSpace(body.URL), AllowHTTP: body.AllowHTTP, TokenEnv: body.TokenEnv, Credential: body.Credential}
		if body.ExpectedNodeID != nil {
			p.ExpectedNodeID = *body.ExpectedNodeID
		}
		if body.SessionOwner != nil {
			p.SessionOwner = *body.SessionOwner
		}
		if body.SessionPrincipal != nil {
			p.SessionPrincipal = *body.SessionPrincipal
		}
		if body.SessionRuntimes != nil {
			p.SessionRuntimes = *body.SessionRuntimes
		}
		if body.SavedConnections != nil {
			p.SavedConnections = *body.SavedConnections
		}
		if body.CoordinationOwner != nil {
			p.CoordinationOwner = *body.CoordinationOwner
		}
		if body.CoordinationHandoff != nil {
			p.CoordinationHandoff = *body.CoordinationHandoff
		}
		if body.CoordinationWork != nil {
			p.CoordinationWork = *body.CoordinationWork
		}
		if body.CoordinationReservations != nil {
			p.CoordinationReservations = *body.CoordinationReservations
		}
		if body.CoordinationMessages != nil {
			p.CoordinationMessages = *body.CoordinationMessages
		}
		for i, old := range d.Servers {
			if old.ID == p.ID {
				if checked != nil && old != *checked {
					return errors.New("Peer changed during native credential validation; refresh and retry")
				}
				if body.SessionOwner == nil {
					p.SessionOwner = old.SessionOwner
				}
				if body.SessionPrincipal == nil && p.SessionOwner == old.SessionOwner {
					p.SessionPrincipal = old.SessionPrincipal
				}
				if body.SessionRuntimes == nil && p.SessionOwner == old.SessionOwner {
					p.SessionRuntimes = old.SessionRuntimes
				}

				p.TokenEnv, p.Credential = updateServerCredential(body.TokenEnv, body.Credential, old.TokenEnv, old.Credential)
				if p.URL == old.URL && p.SessionOwner == old.SessionOwner && p.SessionPrincipal == old.SessionPrincipal && p.SessionOwner != "" {
					p.SessionTokenEnv, p.SessionCredential = old.SessionTokenEnv, old.SessionCredential
					// An ordinary fleet credential edit must not replace an existing
					// native grant with a coordination-only grant. Keep each purpose
					// separate without changing any receiving grant's permissions.
					if p.SessionTokenEnv == "" && p.SessionCredential == "" &&
						(p.TokenEnv != old.TokenEnv || p.Credential != old.Credential) {
						p.SessionTokenEnv, p.SessionCredential = old.TokenEnv, old.Credential
					}
				} else if old.SessionOwner != "" && p.SessionOwner != "" {
					return errors.New("Clear native session enrollment before changing its destination or account")
				}
				if body.SessionCredential != nil {
					p.SessionTokenEnv, p.SessionCredential = "", *body.SessionCredential
				}
				if body.SavedConnections == nil && p.URL == old.URL && p.TokenEnv == old.TokenEnv && p.Credential == old.Credential {
					p.SavedConnections = old.SavedConnections
				}
				if body.CoordinationHandoff == nil && (body.CoordinationOwner == nil || *body.CoordinationOwner == old.CoordinationOwner) {
					p.CoordinationHandoff = old.CoordinationHandoff
				}
				if body.CoordinationWork == nil && (body.CoordinationOwner == nil || *body.CoordinationOwner == old.CoordinationOwner) {
					p.CoordinationWork = old.CoordinationWork
				}
				if body.CoordinationReservations == nil && (body.CoordinationOwner == nil || *body.CoordinationOwner == old.CoordinationOwner) {
					p.CoordinationReservations = old.CoordinationReservations
				}
				if body.CoordinationMessages == nil && (body.CoordinationOwner == nil || *body.CoordinationOwner == old.CoordinationOwner) {
					p.CoordinationMessages = old.CoordinationMessages
				}
				p.Identity = old.Identity
				if body.CoordinationOwner == nil {
					p.CoordinationOwner = old.CoordinationOwner
				}
				if body.ExpectedNodeID == nil && p.URL == old.URL {
					p.ExpectedNodeID = old.ExpectedNodeID
				}
				if p.URL == old.URL {
					p.DiscoveredAddress = old.DiscoveredAddress
				}
				p.CredentialEpoch = newCredentialEpoch()
				d.Servers[i] = p
				return nil
			}
		}
		if checked != nil {
			return errors.New("Peer was removed during native credential validation; refresh and retry")
		}
		if p.Credential != "" {
			p.TokenEnv = ""
		}
		if body.SessionCredential != nil {
			p.SessionCredential = *body.SessionCredential
		}
		p.CredentialEpoch = newCredentialEpoch()
		d.Servers = append(d.Servers, p)
		return nil
	})
}

func (s *Server) deleteServerPeer(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	s.changeServerDirectory(w, func(d *serverDirectory) error {
		for i, p := range d.Servers {
			if p.ID == r.PathValue("server") {
				d.Servers = append(d.Servers[:i], d.Servers[i+1:]...)
				return nil
			}
		}
		return errors.New("Server is no longer configured; refresh the directory")
	})
}

func (s *Server) saveServerGrant(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	var body struct {
		Presentation             *presentationGrantPolicy `json:"presentation"`
		Kind                     *string                  `json:"kind"`
		Scopes                   *sessionGrantSet         `json:"scopes"`
		Runtimes                 *sessionGrantSet         `json:"runtimes"`
		NativeBridge             *bool                    `json:"native_bridge"`
		ExpiresAt                *string                  `json:"expires_at"`
		SavedConnections         *bool                    `json:"saved_connections"`
		CredentialSharing        *bool                    `json:"credential_sharing"`
		CoordinationHandoff      *bool                    `json:"coordination_handoff"`
		CoordinationWork         *bool                    `json:"coordination_work"`
		CoordinationReservations *bool                    `json:"coordination_reservations"`
		CoordinationMessages     *bool                    `json:"coordination_messages"`
		SourceNode               *string                  `json:"source_node_id"`
		SourceOwner              *string                  `json:"source_owner"`
		Coordination             *bool                    `json:"coordination"`
		Owner                    string                   `json:"owner"`
		TokenEnv                 string                   `json:"token_env"`
		Credential               string                   `json:"credential"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if !s.federationOwnerAllowed(body.Owner) {
		writeError(w, 400, "Owner must be an existing account on this server (anonymous in trusted mode)")
		return
	}
	if body.Credential != "" && !validSavedCredential(body.Credential) {
		writeError(w, 400, "Credential must contain 32–4096 printable ASCII characters without spaces")
		return
	}
	change := func(d *serverDirectory) error {
		g := serverGrant{CredentialEpoch: newCredentialEpoch(), ID: r.PathValue("grant"), Owner: body.Owner, TokenEnv: body.TokenEnv, Credential: body.Credential}
		if body.Presentation != nil {
			g.Presentation = *body.Presentation
		}
		if body.Kind != nil {
			g.Kind = *body.Kind
		}
		if body.Scopes != nil {
			g.Scopes = *body.Scopes
		}
		if body.Runtimes != nil {
			g.Runtimes = *body.Runtimes
		}
		if body.NativeBridge != nil {
			g.NativeBridge = *body.NativeBridge
		}
		if body.ExpiresAt != nil {
			g.ExpiresAt = *body.ExpiresAt
		}
		if body.SavedConnections != nil {
			g.SavedConnections = *body.SavedConnections
		}
		if body.CredentialSharing != nil {
			g.CredentialSharing = *body.CredentialSharing
		}
		if body.Coordination != nil {
			g.Coordination = *body.Coordination
		}
		if body.CoordinationHandoff != nil {
			g.CoordinationHandoff = *body.CoordinationHandoff
		}
		if body.CoordinationWork != nil {
			g.CoordinationWork = *body.CoordinationWork
		}
		if body.CoordinationReservations != nil {
			g.CoordinationReservations = *body.CoordinationReservations
		}
		if body.CoordinationMessages != nil {
			g.CoordinationMessages = *body.CoordinationMessages
		}
		if body.SourceNode != nil {
			g.SourceNode = *body.SourceNode
		}
		if body.SourceOwner != nil {
			g.SourceOwner = *body.SourceOwner
		}
		for i, old := range d.Grants {
			if old.ID == g.ID {
				if body.Presentation == nil && old.Owner == g.Owner {
					g.Presentation = old.Presentation
				}
				if body.Kind == nil {
					g.Kind = old.Kind
				}
				if serverGrantKind(g) != serverGrantKind(old) || (serverGrantKind(old) == nativeBridgeGrantKind || serverGrantKind(old) == sessionClientGrantKind) && old.Owner != g.Owner {
					return errors.New("Grant purpose and client owner are immutable; replace the grant deliberately")
				}
				if body.Scopes == nil && old.Owner == g.Owner {
					g.Scopes = old.Scopes
				}
				if body.Runtimes == nil && old.Owner == g.Owner {
					g.Runtimes = old.Runtimes
				}
				if body.NativeBridge == nil {
					g.NativeBridge = old.NativeBridge
				}
				if body.ExpiresAt == nil {
					g.ExpiresAt = old.ExpiresAt
				}
				if body.CredentialSharing == nil {
					g.CredentialSharing = old.CredentialSharing
				}
				same := old.Owner == g.Owner && (body.SourceNode == nil || *body.SourceNode == old.SourceNode) && (body.SourceOwner == nil || *body.SourceOwner == old.SourceOwner)
				if body.SavedConnections == nil && old.Owner == g.Owner {
					g.SavedConnections = old.SavedConnections
				}
				if body.SourceNode == nil {
					g.SourceNode = old.SourceNode
				}
				if body.SourceOwner == nil {
					g.SourceOwner = old.SourceOwner
				}
				if body.CoordinationHandoff == nil && same {
					g.CoordinationHandoff = old.CoordinationHandoff
				}
				if body.CoordinationWork == nil && same {
					g.CoordinationWork = old.CoordinationWork
				}
				if body.CoordinationReservations == nil && same {
					g.CoordinationReservations = old.CoordinationReservations
				}
				if body.CoordinationMessages == nil && same {
					g.CoordinationMessages = old.CoordinationMessages
				}
				if body.Coordination != nil && !*body.Coordination {
					g.CoordinationMessages = false
					g.CoordinationReservations = false
					g.CoordinationHandoff = false
					g.CoordinationWork = false
				}
				if body.Coordination == nil && old.Owner == g.Owner {
					g.Coordination = old.Coordination
				}
				g.TokenEnv, g.Credential = updateServerCredential(body.TokenEnv, body.Credential, old.TokenEnv, old.Credential)
				d.Grants[i] = g
				return nil
			}
		}
		if g.Credential != "" {
			g.TokenEnv = ""
		}
		d.Grants = append(d.Grants, g)
		return nil
	}
	if body.Scopes != nil && body.Scopes.has("connection.open") {
		current, err := s.serverDirectory()
		if err != nil {
			writeError(w, 503, "grant_configuration_unavailable")
			return
		}
		proposed := current
		if proposed.Version == 0 {
			proposed.Version = 1
		}
		proposed.Grants = append([]serverGrant(nil), current.Grants...)
		proposed.Servers = append([]serverPeer(nil), current.Servers...)
		if err = change(&proposed); err == nil {
			err = validateServerDirectory(proposed)
		}
		if err != nil {
			writeError(w, 400, "invalid_connection_grant")
			return
		}
		previouslyEnrolled := false
		for _, grant := range current.Grants {
			if grant.Scopes.has("connection.open") {
				previouslyEnrolled = true
				break
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		if previouslyEnrolled {
			_, err = s.store.OriginalOperationsIdentity(ctx)
		} else {
			_, err = s.store.InitializeOriginalOperations(ctx)
		}
		cancel()
		if err != nil {
			writeError(w, 409, "original_operation_state_unavailable")
			return
		}
		if !s.federationAccess(w, owner) {
			return
		}
	}
	s.changeServerDirectory(w, change)
}

func (s *Server) deleteServerGrant(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	s.changeServerDirectory(w, func(d *serverDirectory) error {
		for i, g := range d.Grants {
			if g.ID == r.PathValue("grant") {
				d.Grants = append(d.Grants[:i], d.Grants[i+1:]...)
				return nil
			}
		}
		return errors.New("Grant is no longer configured; refresh the directory")
	})
}

func newCredentialEpoch() string {
	return credentialhub.Fingerprint(struct{ Nonce string }{Nonce: randomCredentialNonce()})
}
