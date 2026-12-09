package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (s *Server) registerCoordinatorTasks(mux *router) {
	s.registerCoordinatorWork(mux)
	s.registerHandoffPolicy(mux)
	s.registerMigrations(mux)
	mux.Handle("GET /api/coordinator/tasks", s.protected(false, s.coordinatorHandler(s.getCoordinatorTasks)))
	mux.Handle("POST /api/coordinator/task-authorities", s.protected(false, s.coordinatorHandler(s.pinCoordinatorTaskAuthority)))
	mux.Handle("POST /api/coordinator/tasks/adopt", s.protected(false, s.coordinatorHandler(s.adoptCoordinatorTask)))
}
func (s *Server) coordinatorTaskError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, plane.ErrTaskAuthority):
		writeError(w, 409, "This project has no local steering authority. Configure its explicit authority; observation remains available.")
	case errors.Is(err, plane.ErrTaskBusy), errors.Is(err, plane.ErrTaskConflict), errors.Is(err, plane.ErrTaskFence):
		writeError(w, 409, err.Error())
	case errors.Is(err, session.ErrNotFound):
		writeError(w, 404, "Session not found")
	case errors.Is(err, session.ErrCoordinatorTaskEvidence), errors.Is(err, session.ErrRecoveryConflict):
		writeError(w, 409, "Fresh authenticated native task identity is unavailable; observation only.")
	default:
		s.coordinationError(w, err)
	}
}

// The execution-host resolver supplies repository identity. Saved project labels
// and request bodies cannot assign themselves to another project's authority.
func (s *Server) coordinatorTaskProject(ctx context.Context, owner, id string, native *session.CoordinatorTaskEvidence) (string, plane.MemberInput, []plane.MemberInput, error) {
	snapshots, err := s.coordinationSnapshots()
	if err != nil {
		return "", plane.MemberInput{}, nil, err
	}
	selected := -1
	for i := range snapshots {
		if snapshots[i].ID == id && snapshots[i].Owner == owner {
			selected = i
			break
		}
	}
	if selected < 0 {
		return "", plane.MemberInput{}, nil, session.ErrNotFound
	}
	if native != nil {
		// This directory was returned through this same live provider's authenticated
		// native snapshot; remote transports still inspect Git on the execution host.
		snapshots[selected].CoordinationActivity = native.Session.CoordinationActivity
	}
	s.refreshCoordinationBindings(ctx, []session.Session{snapshots[selected]})
	node, err := s.coordinationNode()
	if err != nil {
		return "", plane.MemberInput{}, nil, err
	}
	inputs := s.coordinationInputs(node, snapshots)
	ref := coordinationRef(node, snapshots[selected])
	for _, input := range inputs {
		if input.Ref == ref && input.Active && input.Project != nil && input.Project.Source == "verified-git" {
			return node, input, inputs, nil
		}
	}
	return "", plane.MemberInput{}, nil, plane.ErrTaskAuthority
}
func (s *Server) getCoordinatorTasks(w http.ResponseWriter, r *http.Request, owner string) {
	node, err := s.coordinationNode()
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil {
			writeError(w, 400, "limit must be between 1 and 100")
			return
		}
	}
	view, err := s.sessionCoord.service.TaskInventory(node, owner, r.URL.Query().Get("project"), r.URL.Query().Get("cursor"), limit)
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, view)
}
func (s *Server) pinCoordinatorTaskAuthority(w http.ResponseWriter, r *http.Request, owner string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	if !s.federationAccess(w, owner) {
		return
	}
	var input struct {
		Session string `json:"session_id"`
		Server  string `json:"authority_server_id"`
	}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	if input.Session == "" || input.Server == "" {
		writeError(w, 400, "session_id and authority_server_id are required")
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	defer stop()
	var node string
	var subject plane.MemberInput
	if source, ok, e := s.coordinatorNativeReference(ctx, owner, input.Session); ok {
		err = e
		node = source.node
		subject = source.input.MemberInput
	} else {
		node, subject, _, err = s.coordinatorTaskProject(ctx, owner, input.Session, nil)
	}
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	authority := node
	if input.Server != "local" {
		peer, _, e := s.peer(input.Server)
		if e != nil || peer.CoordinationOwner != owner || !validNodePin(peer.Identity) {
			writeError(w, 409, "Select an explicitly verified coordination peer mapped to this account.")
			return
		}
		authority = peer.Identity.NodeID
	}
	pin, err := s.sessionCoord.service.PinTaskAuthority(node, owner, subject.Project.ID, authority)
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, pin)
}
func (s *Server) adoptCoordinatorTask(w http.ResponseWriter, r *http.Request, owner string) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	var input struct {
		Session string `json:"session_id"`
		Key     string `json:"work_key"`
		Request string `json:"request_id"`
	}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	if input.Session == "" || input.Request == "" {
		writeError(w, 400, "session_id and request_id are required")
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	defer stop()
	if source, ok, e := s.coordinatorNativeReference(ctx, owner, input.Session); ok {
		if e != nil {
			s.coordinatorTaskError(w, e)
			return
		}
		result, e := s.registerNativeCoordinatorTask(owner, input.Request, input.Key, source)
		if e != nil {
			s.coordinatorTaskError(w, e)
			return
		}
		writeJSON(w, 200, map[string]any{"registration": result, "native_observation": map[string]any{"source": "enrolled native daemon", "task_id": source.task.ID, "scope_kind": source.spec.ScopeKind}})
		return
	}
	result, native, err := s.adoptObservedCoordinatorTask(ctx, owner, input.Session, input.Key, input.Request)
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"registration": result, "native_observation": map[string]any{"state": native.State, "source": "authenticated execution-host task snapshot"}})
}

// Shared by explicit owner intake and autonomous steering. Native identity is
// resolved through the current provider, never supplied by a model or request.
func (s *Server) adoptObservedCoordinatorTask(ctx context.Context, owner, sessionID, workKey, requestID string) (plane.TaskResult, session.CoordinatorTaskEvidence, error) {
	native, err := s.sessions.ObserveCoordinatorTask(ctx, owner, sessionID)
	if err != nil {
		return plane.TaskResult{}, native, err
	}
	return s.registerObservedCoordinatorTask(ctx, owner, sessionID, workKey, requestID, native)
}

func (s *Server) registerObservedCoordinatorTask(ctx context.Context, owner, sessionID, workKey, requestID string, native session.CoordinatorTaskEvidence) (plane.TaskResult, session.CoordinatorTaskEvidence, error) {
	node, subject, inputs, err := s.coordinatorTaskProject(ctx, owner, sessionID, &native)
	if err != nil {
		return plane.TaskResult{}, native, err
	}
	key := workKey
	if key == "" {
		key = fmt.Sprintf("native:%s:%s:%s:%s", node, native.Runtime, native.NativeSession, native.NativeTask)
	}
	spec := plane.TaskSpec{Key: key, Scope: fmt.Sprintf("Preserve existing %s native task %s in conversation %s, including its original user scope and all required validation. This record neither starts nor duplicates that job.", native.Runtime, native.NativeTask, native.NativeSession), Original: subject.Ref, ExecutionHost: subject.ExecutionHost, Transport: subject.Transport, Runtime: native.Runtime, NativeSession: native.NativeSession, NativeTask: native.NativeTask, NativeRevision: native.NativeRevision, NativeIncarnation: native.NativeIncarnation, Requirements: []string{"runtime:" + native.Runtime}}
	result, err := s.sessionCoord.service.ExecuteTask(node, owner, inputs, plane.TaskCommand{ID: requestID, Action: "register", Project: subject.Project.ID, Spec: &spec})
	return result, native, err
}
