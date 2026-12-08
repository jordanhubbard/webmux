package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

var errPeerHandoffScope = errors.New("pinned existing-task migration authority unavailable")

type migrationPeerStatusError struct{ status int }

func (e migrationPeerStatusError) Error() string { return errPeerHandoffScope.Error() }
func (e migrationPeerStatusError) Unwrap() error { return errPeerHandoffScope }

func (s *Server) handoffSourceConnection(owner string, route plane.HandoffSourceRoute) (serverPeer, string, bool) {
	if !s.coordinatorEnabled() || !route.Valid() || !s.federationOwnerAllowed(owner) {
		return serverPeer{}, "", false
	}
	directory, err := s.serverDirectory()
	if err != nil {
		return serverPeer{}, "", false
	}
	for _, p := range directory.Servers {
		if p.ID == route.Peer && p.CoordinationHandoff && p.CoordinationOwner == owner && validNodePin(p.Identity) && p.Identity.NodeID == route.Node && p.Identity.Owner == route.Owner && p.Identity.TLSKey == route.TLSKey {
			u, err := url.Parse(p.URL)
			credential := serverCredential(p.TokenEnv, p.Credential)
			if err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && validSavedCredential(credential) {
				return p, credential, true
			}
		}
	}
	return serverPeer{}, "", false
}

// Every request proves the node/account/TLS pin before sending the bearer on
// that connection. Retained routes never follow discovery or HTTP redirects.
func (s *Server) requestHandoffSource(ctx context.Context, owner string, route plane.HandoffSourceRoute, q handoffSourceRequest) (*http.Response, func(), error) {
	return s.requestHandoffPeer(ctx, owner, route, coordinationHandoffPath, q)
}
func (s *Server) requestHandoffPeer(ctx context.Context, owner string, route plane.HandoffSourceRoute, endpoint string, q handoffSourceRequest) (*http.Response, func(), error) {
	if endpoint != coordinationHandoffPath && endpoint != coordinationHandoffReceiverPath {
		return nil, nil, errPeerHandoffScope
	}

	if !q.valid() || (endpoint == coordinationHandoffPath && (q.Operation == "result" || q.Operation == "result-capsule")) || (endpoint == coordinationHandoffReceiverPath && q.Operation != "status" && q.Operation != "result" && q.Operation != "result-capsule") {
		return nil, nil, errPeerHandoffScope
	}
	raw, err := json.Marshal(q)
	if err != nil || len(raw) > 2048 {
		return nil, nil, errPeerHandoffScope
	}
	limit := 8 * time.Second
	if q.Operation == "capsule" || q.Operation == "result-capsule" {
		limit = 2 * time.Minute
	}
	return s.requestMigrationPeerBody(ctx, owner, route, endpoint, raw, limit)
}

// Internal callers select only fixed migration endpoints. The same pinned node
// proof precedes credentials for control, archive and intake requests alike.
func (s *Server) requestMigrationPeerBody(ctx context.Context, owner string, route plane.HandoffSourceRoute, endpoint string, raw []byte, limit time.Duration) (*http.Response, func(), error) {
	if (endpoint != coordinationHandoffPath && endpoint != coordinationHandoffReceiverPath && endpoint != coordinationMigrationPath && endpoint != coordinationHandoffSteeringPath) || len(raw) > 16<<10 || limit <= 0 || limit > 2*time.Minute {
		return nil, nil, errPeerHandoffScope
	}
	peer, credential, ok := s.handoffSourceConnection(owner, route)
	if !ok {
		return nil, nil, errPeerHandoffScope
	}
	target, err := url.Parse(peer.URL)
	if err != nil {
		return nil, nil, err
	}
	target.Path, target.RawPath, target.RawQuery, target.Fragment = endpoint, "", "", ""
	ctx, cancel := context.WithTimeout(ctx, limit)
	req, err := http.NewRequestWithContext(ctx, "POST", target.String(), bytes.NewReader(raw))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	req.Header = nodeScopeHeaders(peer, credential)
	req.Header.Set("Content-Type", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	transport.DialTLSContext = s.nodePeerDialer(peer, credential)
	close := func() { cancel(); transport.CloseIdleConnections() }
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errPeerHandoffScope }}
	response, err := client.Do(req)
	if err != nil {
		close()
		return nil, nil, err
	}
	if response.StatusCode != 200 {
		// Only authenticated migration preflight errors carry a bounded public
		// reason. Ignore arbitrary peer text and preserve every lifecycle refusal.
		prerequisite := ""
		if endpoint == coordinationMigrationPath && response.StatusCode == http.StatusConflict {
			prerequisite = readMigrationPrerequisite(response.Body)
		}
		response.Body.Close()
		close()
		if current, secret, ok := s.handoffSourceConnection(owner, route); !ok || current != peer || secret != credential {
			return nil, nil, errPeerHandoffScope
		}
		if prerequisite != "" {
			return nil, nil, migrationPrerequisiteError{prerequisite}
		}
		return nil, nil, migrationPeerStatusError{status: response.StatusCode}
	}
	if current, secret, ok := s.handoffSourceConnection(owner, route); !ok || current != peer || secret != credential {
		response.Body.Close()
		close()
		return nil, nil, errPeerHandoffScope
	}
	return response, close, nil
}
func (s *Server) fetchHandoffSource(ctx context.Context, owner string, route plane.HandoffSourceRoute, q handoffSourceRequest) (plane.HandoffSnapshot, error) {
	var snapshot plane.HandoffSnapshot
	ctx, stop, err := s.coordinatorContext(ctx)
	if err != nil {
		return snapshot, err
	}
	defer stop()
	q.Operation = "status"
	response, close, err := s.requestHandoffSource(ctx, owner, route, q)
	if err != nil {
		return snapshot, err
	}
	defer close()
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (128<<10)+1))
	if err != nil || len(raw) > 128<<10 {
		return snapshot, errPeerHandoffScope
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	node, err := s.coordinationNode()
	if err != nil || d.Decode(&snapshot) != nil || d.Decode(new(any)) != io.EOF || !q.matches(snapshot) || !snapshot.Valid(route.Node, route.Owner, node, owner) {
		return plane.HandoffSnapshot{}, errPeerHandoffScope
	}
	return snapshot, nil
}

// No unreserved history may be fetched. Import checks the original archive,
// manifest and accounting hashes and never overwrites or executes work.
func (s *Server) importHandoffCapsule(ctx context.Context, owner, id string, assert func() error) (checkpoint.Imported, error) {
	var empty checkpoint.Imported
	ctx, stop, err := s.coordinatorContext(ctx)
	if err != nil {
		return empty, err
	}
	defer stop()
	reservation, err := s.sessionCoord.service.DestinationHandoff(owner, id)
	if err != nil || assert == nil || assert() != nil || (reservation.State != "reserved" && reservation.State != "prepare-pending") || !reservation.Launch.SourceRoute.Valid() {
		return empty, errPeerHandoffScope
	}
	route := reservation.Launch.SourceRoute
	peer, credential, ok := s.handoffSourceConnection(owner, route)
	if !ok {
		return empty, errPeerHandoffScope
	}
	current := func() error {
		if ctx.Err() != nil || assert() != nil {
			return errPeerHandoffScope
		}
		fresh, err := s.sessionCoord.service.DestinationHandoff(owner, id)
		if err != nil || !reflect.DeepEqual(fresh, reservation) {
			return errPeerHandoffScope
		}
		p, secret, ok := s.handoffSourceConnection(owner, route)
		if !ok || p != peer || secret != credential {
			return errPeerHandoffScope
		}
		return nil
	}
	// A lost import reply reconciles locally. Never re-fetch or overwrite an
	// existing workspace which might already contain subsequent native progress.
	if _, err := os.Lstat(filepath.Join(reservation.Launch.ImportStore, reservation.Checkpoint.SHA256)); err == nil {
		return checkpoint.VerifyImported(ctx, reservation.Launch.ImportStore, reservation.Checkpoint, checkpoint.Limits{}, current)
	} else if !os.IsNotExist(err) {
		return empty, err
	}
	q := handoffSourceRequest{Operation: "capsule", Task: reservation.Source.ID, Handoff: reservation.Source.Handoff.ID, Fence: reservation.Source.Handoff.Fence, Checkpoint: reservation.Checkpoint.SHA256}
	response, close, err := s.requestHandoffSource(ctx, owner, route, q)
	if err != nil {
		return empty, err
	}
	defer close()
	defer response.Body.Close()
	if response.ContentLength != reservation.Checkpoint.Bytes || response.Header.Get("X-WebMux-Checkpoint-SHA256") != q.Checkpoint {
		return empty, errPeerHandoffScope
	}
	return checkpoint.Import(ctx, reservation.Launch.ImportStore, reservation.Checkpoint, checkedHandoffReader{io.LimitReader(response.Body, reservation.Checkpoint.Bytes+1), current}, checkpoint.Limits{}, current)
}
