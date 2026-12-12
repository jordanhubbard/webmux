package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

// These closures are installed only by the native adapter. They never cross a
// JSON boundary, and cannot be manufactured by a model or an API request body.
type nativeCoordinatorTask struct {
	WorkerBinding                       func(context.Context, string, string, string, string) (workerbinding.Proof, error)
	Goal, CompletedGoal                 bool
	ObservedAt                          time.Time
	ResumeBinding                       string
	CanResumeGoal                       bool
	PrepareResume                       func(string) (plane.TaskDispatch, error)
	Resume                              func(context.Context, string, func() error) (nativeSteeringReceipt, error)
	ID, Revision, Instance, Turn, Scope string
	GoalStatus                          string
	Prepare                             func(string, string) (plane.TaskDispatch, error)
	Metadata                            json.RawMessage
	CanSteer                            bool
	Steer                               func(context.Context, string, string, func() error) (nativeSteeringReceipt, error)
	Readback                            func(context.Context, plane.TaskDispatch, string) (nativeSteeringReadback, error)
}

// canSteerWork preserves the active-goal requirement for placement, work delivery
// and migration. Guiding a current turn must not reactivate a blocked work goal.
func (t nativeCoordinatorTask) canSteerWork() bool {
	return t.CanSteer && (!t.Goal || t.GoalStatus == "active")
}

type nativeSteeringReceipt struct {
	GoalResume *plane.GoalResumeIntent `json:"goal_resume,omitempty"`
	Outcome    string                  `json:"outcome"`
	Turn       string                  `json:"turn_id,omitempty"`
	ClientID   string                  `json:"client_message_id"`
	Digest     string                  `json:"input_sha256"`
	NativeCode *int                    `json:"native_code,omitempty"`
}
type nativeSteeringReadback struct {
	Receipt              nativeSteeringReceipt
	MessageID            string
	Next                 *string
	OpenCodeStep         *recovery.OpenCodeStepReceipt `json:"opencode_step,omitempty"`
	WatchingOpenCodeStep bool                          `json:"watching_opencode_step,omitempty"`
}
type codexTaskCoordinator interface {
	CoordinatorTask(context.Context, string, codexNativeThread, func() error) (nativeCoordinatorTask, error)
	CoordinatorReadback(context.Context, string, codexNativeThread, func() error) (nativeCoordinatorTask, error)
}
type coordinatorNativeSource struct {
	node       string
	input      plane.NativeTaskInput
	spec       plane.TaskSpec
	task       nativeCoordinatorTask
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
	var task nativeCoordinatorTask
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
	node, err := s.coordinationNode()
	if err != nil {
		return out, err
	}
	project, err := s.nativeSteeringProject(ctx, owner, node, "codex", id, thread.Cwd, containsCapability(view.runtime.Capabilities, "session.message"), assert)
	if err != nil {
		return out, err
	}
	spec := nativeCoordinatorSpec(node, owner, id, task)
	subject := plane.MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: node, Project: project, ProjectStatus: project.Source, Interface: "native-task"}
	proof := plane.NativeTaskInput{MemberInput: subject, Runtime: "codex", NativeSession: id, NativeTask: task.ID, NativeRevision: task.Revision, NativeIncarnation: task.Instance}
	if assert() != nil || !s.coordinatorEnabled() {
		return out, errors.New("native task authority changed")
	}
	return coordinatorNativeSource{node: node, input: proof, spec: spec, task: task, assert: assert, canMessage: containsCapability(view.runtime.Capabilities, "session.message")}, nil
}

func (s *Server) registerNativeCoordinatorTask(owner, requestID, key string, source coordinatorNativeSource) (plane.TaskResult, error) {
	if source.assert == nil || source.assert() != nil {
		return plane.TaskResult{}, errors.New("native task authority changed")
	}
	retained, err := s.sessionCoord.service.RefreshNativeTaskRecord(source.node, owner, source.input, source.spec)
	if err != nil {
		return plane.TaskResult{}, err
	}
	if key != "" {
		source.spec.Key = key
	} else if retained.ID != "" {
		source.spec.Key = retained.Spec.Key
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

// This construction is shared by advisory observation and final admission. The
// latter always obtains fresh native proof and repeats every authority check.
func nativeCoordinatorSpec(node, owner, id string, task nativeCoordinatorTask) plane.TaskSpec {
	return plane.TaskSpec{Key: fmt.Sprintf("native:%s:codex:%s:%s", node, id, task.ID), Scope: task.Scope, Original: plane.Ref{Node: node, Owner: owner, Session: "codex:" + id, Incarnation: task.Instance[:32]}, ExecutionHost: node, Transport: "native-codex", Runtime: "codex", NativeSession: id, NativeTask: task.ID, NativeRevision: task.Revision, NativeIncarnation: task.Instance, Requirements: []string{"runtime:codex"}}
}

// Model context is advisory: it contains no dispatch permit. Missing pins,
// conflicting retained custody and unresolved sends are visible before a model
// proposes an intervention, reducing known-refused action churn.
func (s *Server) nativeCoordinatorAdvice(ctx context.Context, owner string, thread codexNativeThread, proof nativeCoordinatorTask, assert func() error) (map[string]any, bool, string) {
	advice := map[string]any{"state": "observation-only"}
	if len(proof.Instance) != 64 {
		return advice, false, "Native incarnation is unavailable."
	}
	probe, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	node, err := s.coordinationNode()
	if err != nil {
		return advice, false, "Coordinator node identity is unavailable."
	}
	profile, _, profileErr := s.codexRuntimeProfile(owner)
	project, err := s.nativeSteeringProject(probe, owner, node, "codex", thread.ID, thread.Cwd, profileErr == nil && profile.AllowMessages, assert)
	if err != nil {
		return advice, false, "Native steering identity is unavailable; observation only."
	}
	advice["identity_scope"] = project.Source
	advice["project_id"] = project.ID
	spec := nativeCoordinatorSpec(node, owner, thread.ID, proof)
	if assert == nil || assert() != nil || ctx.Err() != nil {
		return advice, false, "Native authority changed; observation only."
	}
	subject := plane.MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: node, Project: project, ProjectStatus: project.Source, Interface: "native-task"}
	observed := plane.NativeTaskInput{MemberInput: subject, Runtime: "codex", NativeSession: thread.ID, NativeTask: proof.ID, NativeRevision: proof.Revision, NativeIncarnation: proof.Instance}
	retained, err := s.sessionCoord.service.RefreshNativeTaskRecord(node, owner, observed, spec)
	if assert() != nil || ctx.Err() != nil {
		return advice, false, "Native authority changed; observation only."
	}
	if err != nil {
		if errors.Is(err, plane.ErrTaskAuthority) {
			return advice, false, "No matching local task authority. An administrator must select the project's steering authority; observation continues."
		}
		return advice, false, "Retained task custody is conflicting or unavailable; observation only."
	}
	if retained.ID != "" && retained.Authority != node {
		return s.continuationSteeringAdvice(owner, retained, assert)
	}
	advice["authority_node_id"] = node
	advice["state"] = "local authority; original job retained"
	if retained.ID != "" {
		advice["task_id"] = retained.ID
		advice["custodian"] = retained.Custodian
		advice["execution_state"] = retained.ExecutionState
		advice["fence"] = retained.Fence
		if retained.Handoff != nil {
			advice["state"] = "handoff frozen"
			advice["handoff"] = map[string]any{"id": retained.Handoff.ID, "state": retained.Handoff.State, "destination": retained.Handoff.Destination, "source_stop_verified": retained.Handoff.Stop != nil}
			return advice, false, "The original task is in a handoff. Ordinary steering and goal resume are frozen; inspect its retained handoff status."
		}
		if retained.Pending != nil {
			advice["pending_dispatch"] = retained.Pending
			return advice, false, "An earlier native dispatch is pending; deterministic readback must resolve it before another action."
		}
		if retained.Lease != nil && retained.Lease.Expires.After(time.Now()) {
			advice["reviewer_lease"] = retained.Lease
			if retained.Lease.Holder.Node != node || retained.Lease.Holder.Instance != evaluatorDigest(string(s.nativeBridgeSecret[:])+"\n"+owner) {
				return advice, false, "Another reviewer holds the steering lease; original execution custody remains intact."
			}
		}
	}
	return advice, true, ""
}
