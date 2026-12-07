package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

var errPeerWorkAdmissionRejected = errors.New("peer assignment admission refused; exclusion evidence required before reselection")

var errPeerWorkScope = errors.New("peer assignment authorization unavailable")

// Resolve only the retained peer ID, account and TLS identity. Discovery expiry,
// credential rotation or connection failure must never select another route.
func (s *Server) peerWorkConnection(a plane.WorkAssignment) (serverPeer, string, bool) {
	p := a.PeerExecution
	if p == nil || a.PeerOrigin != nil || !p.Route.Valid() || !p.Envelope.Valid() || p.Envelope.Assignment != a.ID || p.Envelope.SourceOwner != a.Owner || p.Route.Project != a.Project || p.Route.Project != p.Envelope.Project || p.Route.Node != p.Envelope.Worker.Node || p.Route.Owner != p.Envelope.Worker.Owner || p.Route.Epoch != p.Envelope.DestinationEpoch {
		return serverPeer{}, "", false
	}
	node, err := s.coordinationNode()
	if err != nil || p.Envelope.SourceNode != node || a.Authority != node || !s.federationOwnerAllowed(a.Owner) {
		return serverPeer{}, "", false
	}
	directory, err := s.serverDirectory()
	if err != nil {
		return serverPeer{}, "", false
	}
	for _, peer := range directory.Servers {
		if peer.ID == p.Route.Peer && peer.CoordinationWork && peer.CoordinationOwner == a.Owner && validNodePin(peer.Identity) && peer.Identity.NodeID == p.Route.Node && peer.Identity.Owner == p.Route.Owner && peer.Identity.TLSKey == p.Route.TLSKey {
			u, err := url.Parse(peer.URL)
			credential := serverCredential(peer.TokenEnv, peer.Credential)
			if err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && validSavedCredential(credential) {
				return peer, credential, true
			}
		}
	}
	return serverPeer{}, "", false
}

// Every application request follows a node/account proof on the same pinned TLS
// connection. No redirects, ambient HTTP proxy or plaintext fallback are used.
// A reply is observation only; the destination never grants execution here.
func (s *Server) fetchPeerWorkReply(ctx context.Context, peer serverPeer, credential, operation string, e plane.PeerWorkEnvelope) (plane.PeerWorkReceipt, error) {
	var reply plane.PeerWorkReceipt
	if !e.Valid() || operation != "status" && operation != "admit" && operation != "cancel" || !peer.CoordinationWork || peer.CoordinationOwner != e.SourceOwner || !validNodePin(peer.Identity) || peer.Identity.NodeID != e.Worker.Node || peer.Identity.Owner != e.Worker.Owner || !validSavedCredential(credential) {
		return reply, errPeerWorkScope
	}
	target, err := url.Parse(peer.URL)
	if err != nil || target.Scheme != "https" || target.Host == "" || target.User != nil {
		return reply, errPeerWorkScope
	}
	target.Path, target.RawPath, target.RawQuery, target.Fragment = coordinationWorkPath, "", "", ""
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false) // A valid 8 KiB scope can exceed 32 KiB when HTML-escaped.
	if err = encoder.Encode(peerWorkExchange{Operation: operation, Envelope: e}); err != nil || body.Len() > 32<<10 {
		return reply, errors.New("invalid peer assignment request")
	}
	request, err := http.NewRequestWithContext(ctx, "POST", target.String(), &body)
	if err != nil {
		return reply, err
	}
	request.Header = nodeScopeHeaders(peer, credential)
	request.Header.Set("Content-Type", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	transport.DialTLSContext = s.nodePeerDialer(peer, credential)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("peer assignment redirect refused") }}
	response, err := client.Do(request)
	if err != nil {
		return reply, err
	}
	defer response.Body.Close()
	if response.StatusCode == 401 || response.StatusCode == 403 {
		return reply, errPeerWorkScope
	}
	if operation == "admit" && (response.StatusCode == 400 || response.StatusCode == 409 || response.StatusCode == 422) {
		return reply, errPeerWorkAdmissionRejected
	}
	if response.StatusCode != 200 {
		return reply, errors.New("peer assignment authority unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil {
		return reply, err
	}
	if len(data) > 64<<10 || json.Unmarshal(data, &reply) != nil || !reply.Valid(e) || operation == "cancel" && reply.State == "absent" {
		return plane.PeerWorkReceipt{}, errors.New("invalid peer assignment receipt")
	}
	return reply, nil
}
