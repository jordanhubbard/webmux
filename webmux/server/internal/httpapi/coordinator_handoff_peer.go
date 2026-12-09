package httpapi

import (
	"context"
	"encoding/json"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"io"
	"net/http"
	"strconv"
	"time"
)

const coordinationHandoffPath = "/api/federation/coordination/handoff-source"

type handoffSourceRequest struct {
	Operation  string `json:"operation"`
	Task       string `json:"task_id"`
	Handoff    string `json:"handoff_id"`
	Fence      uint64 `json:"fence"`
	Checkpoint string `json:"checkpoint_sha256"`
}

func (q handoffSourceRequest) valid() bool {
	if q.Operation == "intake-status" {
		return validNodeHex(q.Task, 32) && q.Handoff != "" && len(q.Handoff) <= 128 && q.Fence == 0 && q.Checkpoint == ""
	}
	return (q.Operation == "status" || q.Operation == "capsule" || q.Operation == "ready" || q.Operation == "authorize" || q.Operation == "running" || q.Operation == "result" || q.Operation == "result-capsule") && validNodeHex(q.Task, 32) && q.Handoff != "" && len(q.Handoff) <= 128 && q.Fence > 0 && validNodeHex(q.Checkpoint, 32)
}
func (q handoffSourceRequest) matches(s plane.HandoffSnapshot) bool {
	if q.Operation == "intake-status" {
		return s.Task.Handoff != nil && s.Task.ID == q.Task && s.Task.Handoff.ID == q.Handoff
	}
	return s.Task.Handoff != nil && s.Task.ID == q.Task && s.Task.Handoff.ID == q.Handoff && s.Task.ValidHandoffFence() && s.Task.Handoff.Fence == q.Fence && s.Checkpoint.SHA256 == q.Checkpoint
}

type checkedHandoffReader struct {
	reader io.Reader
	assert func() error
}

func (r checkedHandoffReader) Read(p []byte) (int, error) {
	if err := r.assert(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// This endpoint only reads retained source authority and its sealed archive. A
// request cannot supply stop proof, select a file or execute a native operation.
func (s *Server) exportHandoffSource(w http.ResponseWriter, r *http.Request, owner string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.requireCoordinator(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !grant.Coordination || !grant.CoordinationHandoff || r.TLS == nil || !plane.ValidSenderScope(grant.SourceNode, grant.SourceOwner) {
		writeError(w, 403, "This HTTPS server grant does not permit existing-task migration")
		return
	}
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected migration query")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	var q handoffSourceRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || !q.valid() || q.Operation == "result" || q.Operation == "result-capsule" {
		writeError(w, 400, "Expected a bounded source status or checkpoint request")
		return
	}
	node, err := s.coordinationNode()
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	current := func() error {
		g, ok := s.federationGrant(r)
		if !ok || g != grant || ctx.Err() != nil {
			return plane.ErrUnauthorized
		}
		return nil
	}
	snapshot, file, err := s.localHandoffExport(ctx, node, owner, q.Task, current)
	if err != nil {
		s.peerWorkError(w, err)
		return
	}
	defer file.Close()
	if !q.matches(snapshot) || !snapshot.Valid(node, owner, grant.SourceNode, grant.SourceOwner) {
		writeError(w, 403, "The retained source handoff does not select this receiving node and account")
		return
	}
	if current() != nil {
		writeError(w, 401, "Migration grant is no longer authorized")
		return
	}
	if q.Operation != "status" && q.Operation != "intake-status" && q.Operation != "capsule" {
		snapshot, err = s.advancePeerHandoff(ctx, owner, snapshot, q, current)
		if err != nil {
			s.peerWorkError(w, err)
			return
		}
		writeJSON(w, 200, snapshot)
		return
	}
	if q.Operation == "status" || q.Operation == "intake-status" {
		writeJSON(w, 200, snapshot)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Length", strconv.FormatInt(snapshot.Checkpoint.Bytes, 10))
	w.Header().Set("X-WebMux-Checkpoint-SHA256", snapshot.Checkpoint.SHA256)
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(2 * time.Minute))
	stopWrite := context.AfterFunc(ctx, func() { _ = controller.SetWriteDeadline(time.Now()) })
	defer stopWrite()
	if _, err = io.Copy(w, checkedHandoffReader{io.LimitReader(file, snapshot.Checkpoint.Bytes), current}); err != nil {
		panic(http.ErrAbortHandler)
	}
}
