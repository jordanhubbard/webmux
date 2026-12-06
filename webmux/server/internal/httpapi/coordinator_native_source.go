package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// These closures are installed only by the native adapter. They never cross a
// JSON boundary, and cannot be manufactured by a model or an API request body.
type codexCoordinatorTask struct {
	ID, Revision, Instance, Turn, Scope string
	Metadata                            json.RawMessage
	CanSteer                            bool
	Steer                               func(context.Context, string, string, func() error) (codexTaskReceipt, error)
	Readback                            func(context.Context, string, string, string, string) (codexTaskReadback, error)
}
type codexTaskReceipt struct {
	Outcome    string `json:"outcome"`
	Turn       string `json:"turn_id,omitempty"`
	ClientID   string `json:"client_message_id"`
	Digest     string `json:"input_sha256"`
	NativeCode *int   `json:"native_code,omitempty"`
}
type codexTaskReadback struct {
	Receipt   codexTaskReceipt
	MessageID string
	Next      *string
}
type codexTaskCoordinator interface {
	CoordinatorTask(context.Context, string, codexNativeThread, func() error) (codexCoordinatorTask, error)
	CoordinatorReadback(context.Context, string, codexNativeThread, func() error) (codexCoordinatorTask, error)
}
type coordinatorNativeSource struct {
	node       string
	input      plane.NativeTaskInput
	spec       plane.TaskSpec
	task       codexCoordinatorTask
	assert     func() error
	canMessage bool
}

// Caller owns the mode effects gate. Repository inspection runs on this host,
// where the explicitly enrolled native daemon executes the observed thread.
func (s *Server) coordinatorNativeSource(ctx context.Context, owner, id string) (coordinatorNativeSource, error) {
	return s.nativeTaskSource(ctx, owner, id, false)
}
func (s *Server) nativeTaskSource(ctx context.Context, owner, id string, readbackOnly bool) (coordinatorNativeSource, error) {
	var out coordinatorNativeSource
	g, err := s.evaluatorNativeGrant(owner)
	if err != nil {
		return out, err
	}
	r, err := http.NewRequestWithContext(ctx, "GET", "http://webmux.internal/", nil)
	if err != nil {
		return out, err
	}
	r.RemoteAddr = "127.0.0.1:0"
	r.Header.Set("Authorization", "Bearer "+g.Credential)
	r = r.WithContext(context.WithValue(r.Context(), sessionClientRouteKey{}, true))
	view, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		return out, err
	}
	adapter, ok := view.catalog.(codexTaskCoordinator)
	if !ok {
		return out, errors.New("native task coordination unsupported")
	}
	assert := s.codexAssertion(r, owner, g, view)
	thread, revision, err := view.catalog.Read(ctx, owner, id, assert)
	if err != nil || revision != view.revision {
		return out, errors.New("native session authority unavailable")
	}
	var task codexCoordinatorTask
	if readbackOnly {
		task, err = adapter.CoordinatorReadback(ctx, owner, thread, assert)
	} else {
		task, err = adapter.CoordinatorTask(ctx, owner, thread, assert)
	}
	if err != nil {
		return out, err
	}
	if len(task.Instance) != 64 || task.Readback == nil || !readbackOnly && (task.ID == "" || task.Revision == "" || task.Steer == nil) {
		return out, errors.New("native task identity unavailable")
	}
	project, err := plane.InspectRepository(ctx, thread.Cwd)
	if err == nil && (project == nil || project.Source != "verified-git") {
		err = errors.New("verified native repository unavailable")
	}
	if err != nil {
		return out, err
	}
	node, err := s.coordinationNode()
	if err != nil {
		return out, err
	}
	ref := plane.Ref{Node: node, Owner: owner, Session: "codex:" + id, Incarnation: task.Instance[:32]}
	subject := plane.MemberInput{Ref: ref, Active: true, Transport: "native-codex", ExecutionHost: node, Project: project, ProjectStatus: "verified-git", Interface: "native-task"}
	proof := plane.NativeTaskInput{MemberInput: subject, Runtime: "codex", NativeSession: id, NativeTask: task.ID, NativeRevision: task.Revision, NativeIncarnation: task.Instance}
	spec := plane.TaskSpec{Key: fmt.Sprintf("native:%s:codex:%s:%s", node, id, task.ID), Scope: task.Scope, Original: ref, ExecutionHost: node, Transport: subject.Transport, Runtime: "codex", NativeSession: id, NativeTask: task.ID, NativeRevision: task.Revision, NativeIncarnation: task.Instance, Requirements: []string{"runtime:codex"}}
	if assert() != nil || !s.coordinatorEnabled() {
		return out, errors.New("native task authority changed")
	}
	return coordinatorNativeSource{node: node, input: proof, spec: spec, task: task, assert: assert, canMessage: containsCapability(view.runtime.Capabilities, "session.message")}, nil
}

func (s *Server) registerNativeCoordinatorTask(owner, requestID, key string, source coordinatorNativeSource) (plane.TaskResult, error) {
	if key != "" {
		source.spec.Key = key
	} else {
		retained, _, e := s.sessionCoord.service.NativeTaskRecord(source.node, owner, source.input.Project.ID, source.spec, "")
		if e != nil {
			return plane.TaskResult{}, e
		}
		if retained.ID != "" {
			source.spec.Key = retained.Spec.Key
		}
	}
	if source.assert() != nil {
		return plane.TaskResult{}, errors.New("native task authority changed")
	}
	return s.sessionCoord.service.ExecuteNativeTask(source.node, owner, source.input, plane.TaskCommand{ID: requestID, Action: "register", Project: source.input.Project.ID, Spec: &source.spec})
}

func nativeTaskJSON(value any) string { raw, _ := json.Marshal(value); return string(raw) }
func nativeTaskReference(id string) (string, bool) {
	if !strings.HasPrefix(id, "codex:") {
		return "", false
	}
	native := strings.TrimPrefix(id, "codex:")
	return native, native != ""
}
