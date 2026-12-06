package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

const coordinationOwnerMessagesPath = "/api/federation/coordination/owner-messages"

// exchangeOwnerMessage serves a granted peer's owner-originated message. The
// peer authenticated as a server (HTTPS grant, pinned node identity) on behalf of
// one of its owners; the message is addressed to a session on this host by
// (node, session) and recorded from that peer's owner-api identity. The receipt is
// the same Result a local owner send returns. Retrying a request ID is idempotent.
func (s *Server) exchangeOwnerMessage(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.requireCoordinator(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !grant.Coordination || !grant.CoordinationMessages || r.TLS == nil || !plane.ValidSenderScope(grant.SourceNode, grant.SourceOwner) {
		writeError(w, 403, "This HTTPS grant does not permit messages from the selected node/account")
		return
	}
	var request plane.Request
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if !decodeJSON(w, r, &request) {
		return
	}
	request.Action = "message"
	if request.Kind == "" {
		request.Kind = "message"
	}
	node, err := s.coordinationNode()
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	var result plane.Result
	var sent plane.Message
	err = s.sessions.WithCoordinationSnapshot(func(all []session.Session) error {
		var e error
		result, sent, e = s.sessionCoord.service.SendFromPeerOwner(node, owner, plane.SenderScope{Node: grant.SourceNode, Owner: grant.SourceOwner, ReceiverOwner: owner}, s.coordinationInputs(node, all), request)
		return e
	})
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	if result.Status == "admitted" {
		s.publishCoordinationMessage(owner, sent.To.Session, "coordination.message", sent.ID, sent.State, sent.Kind)
	}
	writeJSON(w, 200, result)
}

// ownerMessagePeer finds the saved peer that fronts the target node for this
// owner, with its current credential. A peer must have the messages grant and the
// owner must be allowed to use federation.
func (s *Server) ownerMessagePeer(owner string, target plane.Ref) (serverPeer, string, bool) {
	directory, err := s.serverDirectory()
	if err != nil {
		return serverPeer{}, "", false
	}
	for _, peer := range directory.Servers {
		if peer.CoordinationMessages && peer.CoordinationOwner == owner && s.federationOwnerAllowed(owner) && validNodePin(peer.Identity) && peer.Identity.NodeID == target.Node && peer.Identity.Owner == target.Owner {
			if token := serverCredential(peer.TokenEnv, peer.Credential); validSavedCredential(token) {
				return peer, token, true
			}
		}
	}
	return serverPeer{}, "", false
}

// sendRemoteOwnerMessage forwards an owner's message to a session on a peer host.
// Delivery is synchronous and idempotent on the request ID: a failure here means
// the outcome is unknown, so the caller retries with the same request ID.
func (s *Server) sendRemoteOwnerMessage(ctx context.Context, owner string, request plane.Request) (plane.Result, int, string) {
	peer, token, ok := s.ownerMessagePeer(owner, *request.Target)
	if !ok {
		return plane.Result{Status: "recipient-unavailable"}, 200, ""
	}
	target, err := url.Parse(peer.URL)
	if err != nil || target.Scheme != "https" {
		return plane.Result{}, 502, "message peer requires HTTPS"
	}
	target.Path, target.RawPath, target.RawQuery, target.Fragment = coordinationOwnerMessagesPath, "", "", ""
	data, err := json.Marshal(request)
	if err != nil {
		return plane.Result{}, 500, "could not encode message"
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", target.String(), bytes.NewReader(data))
	if err != nil {
		return plane.Result{}, 500, "could not build request"
	}
	req.Header = nodeScopeHeaders(peer, token)
	req.Header.Set("Content-Type", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	transport.DialTLSContext = s.nodePeerDialer(peer, token)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("message redirect refused") }}
	resp, err := client.Do(req)
	if err != nil {
		return plane.Result{}, 502, "peer unreachable; retry with the same request_id"
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if resp.StatusCode == 400 {
		return plane.Result{}, 400, "peer refused the message"
	}
	var result plane.Result
	if resp.StatusCode != 200 || json.Unmarshal(body, &result) != nil || result.Status == "" {
		return plane.Result{}, 502, "peer did not accept the message; retry with the same request_id"
	}
	return result, 200, ""
}
