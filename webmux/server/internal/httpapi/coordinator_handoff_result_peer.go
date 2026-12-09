package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

func (s *Server) handoffResultGuard(ctx context.Context, owner string, task plane.CoordinatorTask, assert func() error) (func() error, error) {
	h := task.Handoff
	if h == nil || !h.DestinationRoute.Valid() || h.DestinationRoute.Node != h.Destination.Node || h.DestinationRoute.Owner != h.Destination.Owner || assert == nil {
		return nil, errPeerHandoffScope
	}
	if ctx.Err() != nil || assert() != nil {
		return nil, plane.ErrUnauthorized
	}
	peer, credential, ok := s.handoffSourceConnection(owner, h.DestinationRoute)
	if !ok {
		return nil, errPeerHandoffScope
	}
	return func() error {
		if ctx.Err() != nil || assert() != nil {
			return plane.ErrUnauthorized
		}
		fresh, secret, ok := s.handoffSourceConnection(owner, h.DestinationRoute)
		if !ok || fresh != peer || secret != credential {
			return errPeerHandoffScope
		}
		return nil
	}, nil
}
func (s *Server) fetchHandoffResult(ctx context.Context, owner string, task plane.CoordinatorTask, assert func() error) (plane.HandoffFinalSnapshot, error) {
	var out plane.HandoffFinalSnapshot
	current, err := s.handoffResultGuard(ctx, owner, task, assert)
	if err != nil {
		return out, err
	}
	h := task.Handoff
	response, close, err := s.requestHandoffPeer(ctx, owner, h.DestinationRoute, coordinationHandoffReceiverPath, handoffSourceRequest{Operation: "result", Task: task.ID, Handoff: h.ID, Fence: task.Handoff.Fence, Checkpoint: h.Checkpoint})
	if err != nil {
		return out, err
	}
	defer close()
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 || current() != nil {
		return out, errPeerHandoffScope
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || !out.Valid(task) {
		return plane.HandoffFinalSnapshot{}, errPeerHandoffScope
	}
	return out, nil
}

// store is allocated by the original authority's configuration, never received
// from the destination. Import verifies every archive/manifest/accounting hash.
func (s *Server) importHandoffResult(ctx context.Context, owner string, task plane.CoordinatorTask, final plane.HandoffFinalSnapshot, store string, assert func() error) (checkpoint.Imported, error) {
	var empty checkpoint.Imported
	if !final.Valid(task) || task.Handoff.Result == nil || task.Handoff.State != "result-ready" {
		return empty, errPeerHandoffScope
	}
	current, err := s.handoffResultGuard(ctx, owner, task, assert)
	if err != nil {
		return empty, err
	}
	if _, err := os.Lstat(filepath.Join(store, final.Capsule.SHA256)); err == nil {
		return checkpoint.VerifyImported(ctx, store, final.Capsule, checkpoint.Limits{}, current)
	} else if !os.IsNotExist(err) {
		return empty, err
	}
	h := task.Handoff
	response, close, err := s.requestHandoffPeer(ctx, owner, h.DestinationRoute, coordinationHandoffReceiverPath, handoffSourceRequest{Operation: "result-capsule", Task: task.ID, Handoff: h.ID, Fence: task.Handoff.Fence, Checkpoint: h.Checkpoint})
	if err != nil {
		return empty, err
	}
	defer close()
	defer response.Body.Close()
	if response.ContentLength != final.Capsule.Bytes || response.Header.Get("X-WebMux-Checkpoint-SHA256") != final.Capsule.SHA256 {
		return empty, errPeerHandoffScope
	}
	return checkpoint.Import(ctx, store, final.Capsule, checkedHandoffReader{io.LimitReader(response.Body, final.Capsule.Bytes+1), current}, checkpoint.Limits{}, current)
}
