package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"io"
	"net/http"
	"strconv"
	"time"
)

const coordinationHandoffReceiverPath = "/api/federation/coordination/handoff-receiver"

// The source pulls receiver-local admission/native evidence. Incoming requests
// contain identifiers only: a caller cannot upload native readiness or start proof.
func (s *Server) exportHandoffReceiver(w http.ResponseWriter, r *http.Request, owner string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.requireCoordinator(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !grant.Coordination || !grant.CoordinationHandoff || r.TLS == nil || !plane.ValidSenderScope(grant.SourceNode, grant.SourceOwner) {
		writeError(w, 403, "This HTTPS grant does not permit receiver migration observations")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	var q handoffSourceRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if r.URL.RawQuery != "" || d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || !q.valid() || (q.Operation != "status" && q.Operation != "result" && q.Operation != "result-capsule") {
		writeError(w, 400, "Expected a receiver status or sealed result request")
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	defer stop()
	limit := 8 * time.Second
	if q.Operation == "result-capsule" {
		limit = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	current := func() error {
		g, ok := s.federationGrant(r)
		if !ok || g != grant || ctx.Err() != nil {
			return plane.ErrUnauthorized
		}
		return nil
	}
	rows, err := s.sessionCoord.service.DestinationHandoffs(owner)
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	for _, row := range rows {
		if row.Source.ID != q.Task || row.Source.Handoff.ID != q.Handoff || row.Source.Handoff.Fence != q.Fence || row.Checkpoint.SHA256 != q.Checkpoint {
			continue
		}
		if row.Source.Authority != grant.SourceNode || row.Source.Owner != grant.SourceOwner {
			writeError(w, 403, "The reservation is owned by a different source authority")
			return
		}

		if q.Operation != "status" {
			reply, file, err := s.localHandoffResultExport(ctx, owner, row, current)
			if err != nil {
				s.peerWorkError(w, err)
				return
			}
			defer file.Close()
			if current() != nil {
				writeError(w, 401, "Receiver result grant changed")
				return
			}
			if q.Operation == "result" {
				writeJSON(w, 200, reply)
				return
			}
			w.Header().Set("Content-Type", "application/x-tar")
			w.Header().Set("Content-Length", strconv.FormatInt(reply.Capsule.Bytes, 10))
			w.Header().Set("X-WebMux-Checkpoint-SHA256", reply.Capsule.SHA256)
			controller := http.NewResponseController(w)
			_ = controller.SetWriteDeadline(time.Now().Add(2 * time.Minute))
			stopWrite := context.AfterFunc(ctx, func() { _ = controller.SetWriteDeadline(time.Now()) })
			defer stopWrite()
			if _, err = io.Copy(w, checkedHandoffReader{io.LimitReader(file, reply.Capsule.Bytes), current}); err != nil {
				panic(http.ErrAbortHandler)
			}
			return
		}
		reply, err := s.observeHandoffReceiver(ctx, owner, row, current)
		if err != nil {
			s.peerWorkError(w, err)
			return
		}
		if current() != nil {
			writeError(w, 401, "Receiver observation grant changed")
			return
		}
		writeJSON(w, 200, reply)
		return
	}
	s.peerWorkError(w, plane.ErrTaskConflict)
}
func (s *Server) fetchHandoffReceiver(ctx context.Context, owner string, task plane.CoordinatorTask) (plane.HandoffReceiverSnapshot, error) {
	var out plane.HandoffReceiverSnapshot
	h := task.Handoff
	if h == nil || !h.DestinationRoute.Valid() || h.DestinationRoute.Node != h.Destination.Node || h.DestinationRoute.Owner != h.Destination.Owner {
		return out, errPeerHandoffScope
	}
	q := handoffSourceRequest{Operation: "status", Task: task.ID, Handoff: h.ID, Fence: task.Handoff.Fence, Checkpoint: h.Checkpoint}
	response, close, err := s.requestHandoffPeer(ctx, owner, h.DestinationRoute, coordinationHandoffReceiverPath, q)
	if err != nil {
		return out, err
	}
	defer close()
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 {
		return out, errPeerHandoffScope
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&out) != nil || d.Decode(new(any)) != io.EOF || !out.Valid(task) {
		return plane.HandoffReceiverSnapshot{}, errPeerHandoffScope
	}
	return out, nil
}

func (s *Server) advancePeerHandoff(ctx context.Context, owner string, snapshot plane.HandoffSnapshot, q handoffSourceRequest, current func() error) (plane.HandoffSnapshot, error) {
	task := snapshot.Task
	h := task.Handoff
	if h == nil || !h.DestinationRoute.Valid() || current == nil || ctx.Err() != nil {
		return snapshot, errPeerHandoffScope
	}
	if current() != nil {
		return snapshot, plane.ErrUnauthorized
	}
	policy, err := handoffpolicy.Load(s.store, owner)
	if err != nil || !policy.Allows(h.DestinationRoute.Peer, false) {
		return snapshot, handoffpolicy.ErrDenied
	}
	priorCurrent := current
	current = func() error {
		if err := priorCurrent(); err != nil {
			return err
		}
		fresh, err := handoffpolicy.Load(s.store, owner)
		if err != nil || fresh.Revision != policy.Revision || !fresh.Allows(h.DestinationRoute.Peer, false) {
			return handoffpolicy.ErrDenied
		}
		return nil
	}
	satisfied := false
	switch q.Operation {
	case "ready":
		satisfied = h.State == "destination-ready" || h.State == "destination-start-pending" || h.State == "destination-running" || h.State == "result-ready" || h.State == "complete"
	case "authorize":
		satisfied = h.State == "destination-start-pending" || h.State == "destination-running" || h.State == "result-ready" || h.State == "complete"
	case "running":
		satisfied = h.State == "destination-running" || h.State == "result-ready" || h.State == "complete"
	default:
		return snapshot, plane.ErrInvalid
	}
	if satisfied {
		return snapshot, nil
	}
	receiver, err := s.fetchHandoffReceiver(ctx, owner, task)
	if err != nil {
		return snapshot, err
	}
	if current() != nil {
		return snapshot, plane.ErrUnauthorized
	}
	sum := sha256.Sum256([]byte(h.ID + "\n" + q.Operation))
	request := "peer-handoff-" + hex.EncodeToString(sum[:])
	var result plane.TaskResult
	switch q.Operation {
	case "ready":
		if receiver.State != "prepared" || receiver.Started {
			return snapshot, plane.ErrTaskConflict
		}
		result, err = s.sessionCoord.service.RecordHandoffDestinationReady(task.Authority, owner, plane.HandoffDestinationReady{Request: request, Task: task.ID, ID: h.ID, Revision: task.Revision, Fence: task.Handoff.Fence, Destination: h.Destination, Checkpoint: h.Checkpoint, SourceAccounting: h.GoalAccounting, Continuation: receiver.Continuation})
	case "authorize":
		if h.Continuation == nil || receiver.State != "prepared" || receiver.Started || receiver.Continuation.Digest() != h.Continuation.Digest() {
			return snapshot, plane.ErrTaskConflict
		}
		result, err = s.sessionCoord.service.AuthorizeHandoffDestinationStart(task.Authority, owner, plane.HandoffDestinationCommand{Request: request, Task: task.ID, ID: h.ID, Revision: task.Revision, Fence: task.Handoff.Fence, Continuation: h.Continuation.Digest()})
	case "running":
		if h.Continuation == nil || !receiver.Started || receiver.Continuation.Digest() != h.Continuation.Digest() {
			return snapshot, plane.ErrTaskConflict
		}
		result, err = s.sessionCoord.service.RecordHandoffDestinationStarted(task.Authority, owner, plane.HandoffDestinationStarted{HandoffDestinationCommand: plane.HandoffDestinationCommand{Request: request, Task: task.ID, ID: h.ID, Revision: task.Revision, Fence: task.Handoff.Fence, Continuation: h.Continuation.Digest()}, Outcome: "postcondition_observed", Intent: receiver.Continuation.Goal})
	}
	if err != nil {
		return snapshot, err
	}
	if current() != nil {
		return snapshot, plane.ErrUnauthorized
	}
	snapshot.Task = result.Task
	return snapshot, nil
}

type peerHandoffAuthority struct {
	server *Server
	owner  string
}

func (a peerHandoffAuthority) command(ctx context.Context, r plane.DestinationHandoff, operation string) (plane.CoordinatorTask, error) {
	route := r.Launch.SourceRoute
	q := handoffSourceRequest{Operation: operation, Task: r.Source.ID, Handoff: r.Source.Handoff.ID, Fence: r.Source.Handoff.Fence, Checkpoint: r.Checkpoint.SHA256}
	response, close, err := a.server.requestHandoffSource(ctx, a.owner, route, q)
	if err != nil {
		return plane.CoordinatorTask{}, err
	}
	defer close()
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, (128<<10)+1))
	if err != nil || len(raw) > 128<<10 {
		return plane.CoordinatorTask{}, errPeerHandoffScope
	}
	var snapshot plane.HandoffSnapshot
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&snapshot) != nil || d.Decode(new(any)) != io.EOF || !q.matches(snapshot) || !snapshot.Valid(route.Node, route.Owner, r.Node, a.owner) || snapshot.Checkpoint != r.Checkpoint {
		return plane.CoordinatorTask{}, errPeerHandoffScope
	}
	return snapshot.Task, nil
}
func (a peerHandoffAuthority) Ready(ctx context.Context, r plane.DestinationHandoff) (plane.CoordinatorTask, error) {
	return a.command(ctx, r, "ready")
}
func (a peerHandoffAuthority) Authorize(ctx context.Context, r plane.DestinationHandoff) (plane.CoordinatorTask, error) {
	return a.command(ctx, r, "authorize")
}
func (a peerHandoffAuthority) Running(ctx context.Context, r plane.DestinationHandoff) (plane.CoordinatorTask, error) {
	return a.command(ctx, r, "running")
}
