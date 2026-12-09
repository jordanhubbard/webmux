package httpapi

import (
	"context"
	"encoding/json"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// Pins come from authenticated administrator selection using a verified source.
// They select project context only. No synthetic terminal membership is created,
// and neither a pin nor a peer snapshot grants native input authority.
func (s *Server) nativePeerProjects(owner string) []string {
	if !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) {
		return nil
	}
	node, err := s.coordinationNode()
	if err != nil {
		return nil
	}
	inventory, err := s.sessionCoord.service.TaskInventory(node, owner, "", "", 1)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, pin := range inventory.Authorities {
		if pin.Owner == owner && plane.ValidProjectSelector(pin.Project) {
			out = append(out, pin.Project)
		}
	}
	return out
}

func (s *Server) nativeProjectContext(parent context.Context, owner, project string) *plane.NativeProjectContext {
	if !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) {
		return nil
	}
	node, err := s.coordinationNode()
	if err != nil {
		return nil
	}
	inventory, err := s.sessionCoord.service.TaskInventory(node, owner, project, "", 16)
	if err != nil {
		return nil
	}
	ctx, stop := context.WithTimeout(parent, 3*time.Second)
	defer stop()
	out := &plane.NativeProjectContext{Coverage: "enrolled-retained-tasks", Incomplete: true, Tasks: []plane.NativeProjectTask{}}
	checks := []func() error{}
	for _, task := range inventory.Tasks {
		if ctx.Err() != nil {
			break
		}
		if task.Spec.Transport != "native-codex" && task.Spec.Transport != "native-claude-advice" {
			continue
		}
		source, e := s.nativeSourceForRuntime(ctx, owner, task.Spec.Runtime, task.Spec.NativeSession, false)
		if e != nil {
			continue
		}
		if source.assert() != nil || source.input.Project == nil || source.input.Project.ID != project || source.spec.NativeIncarnation != task.Spec.NativeIncarnation || source.spec.NativeTask != task.Spec.NativeTask || source.spec.NativeRevision != task.Spec.NativeRevision || source.input.Ref != task.Spec.Original || source.spec.ScopeKind != task.Spec.ScopeKind {
			continue
		}
		var metadata struct {
			Status  string `json:"status"`
			Session struct {
				Status string `json:"native_status"`
			} `json:"session"`
		}
		_ = json.Unmarshal(source.task.Metadata, &metadata)
		state := metadata.Status
		if task.Spec.Runtime == "claude" {
			state = metadata.Session.Status
		}
		if state == "" {
			state = "unknown"
		}
		scope := task.Spec.ScopeKind
		if scope == "" {
			scope = "native_task"
		}
		checks = append(checks, source.assert)
		out.Tasks = append(out.Tasks, plane.NativeProjectTask{ID: task.ID, Runtime: task.Spec.Runtime, ScopeKind: scope, NativeState: state, PendingInput: task.Pending != nil})
	}
	if ctx.Err() != nil || !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) {
		return nil
	}
	for _, check := range checks {
		if check() != nil {
			return nil
		}
	}
	out.ObservedAt = time.Now().UTC()
	if !out.Valid() {
		return nil
	}
	return out
}
