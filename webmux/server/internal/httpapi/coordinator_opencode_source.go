package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func (s *Server) openCodeProviders(owner string) []session.Session {
	out := []session.Session{}
	for _, v := range s.sessions.List(owner) {
		// These are lookup hints only. Every result needs a fresh authenticated
		// provider challenge; saved metadata can never grant native authority.
		hint := v.Recovery != nil && v.Recovery.Activity != nil && v.Recovery.Activity.CLI == "opencode" || v.CoordinationActivity != nil && v.CoordinationActivity.CLI == "opencode"
		if v.State == "connected" && coordinationLocal(v) && hint {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (s *Server) openCodeSources(ctx context.Context, owner string) ([]session.OpenCodeWorkSource, bool) {
	out := []session.OpenCodeWorkSource{}
	partial := false
	providers := s.openCodeProviders(owner)
	for i, v := range providers {
		if i >= 64 || ctx.Err() != nil {
			partial = true
			break
		}
		sources, p, e := s.sessions.ObserveOpenCodeSources(ctx, owner, v.ID)
		if e != nil {
			partial = true
			continue
		}
		partial = partial || p
		out = append(out, sources...)
	}
	return out, partial
}
func (s *Server) openCodeCoordinatorSource(ctx context.Context, owner, id string) (coordinatorNativeSource, error) {
	if !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) {
		return coordinatorNativeSource{}, errors.New("OpenCode coordinator is disabled")
	}
	probe, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	sources, partial := s.openCodeSources(probe, owner)
	var selected *session.OpenCodeWorkSource
	for _, v := range sources {
		if v.Native.NativeSession == id {
			if selected != nil {
				return coordinatorNativeSource{}, errors.New("ambiguous native OpenCode conversation")
			}
			copy := v
			selected = &copy
		}
	}
	if selected == nil || partial {
		return coordinatorNativeSource{}, errors.New("fresh complete native OpenCode identity unavailable")
	}
	return s.openCodeSource(ctx, owner, *selected)
}
func (s *Server) openCodeSource(ctx context.Context, owner string, observed session.OpenCodeWorkSource) (coordinatorNativeSource, error) {
	if observed.Native.OpenCode == nil || !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) {
		return coordinatorNativeSource{}, errors.New("native OpenCode owner unavailable")
	}
	status := *observed.Native.OpenCode
	node, err := s.coordinationNode()
	if err != nil {
		return coordinatorNativeSource{}, err
	}
	provider := coordinationRef(node, observed.Session)
	binding := plane.OpenCodeAdviceBinding{Provider: provider, Invocation: observed.Native.Instance, Session: status.Session, Generation: status.Generation}
	if !binding.Valid() {
		return coordinatorNativeSource{}, errors.New("native OpenCode run unavailable")
	}
	assert := func() error {
		current, e := s.sessions.Get(owner, provider.Session)
		if ctx.Err() != nil || e != nil || !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) || current.State != "connected" || coordinationRef(node, current) != provider {
			return errors.New("OpenCode owner or provider changed")
		}
		return nil
	}
	project, err := s.nativeSteeringProject(ctx, owner, node, "opencode", status.Session, observed.Native.Directory, true, assert)
	if err != nil {
		return coordinatorNativeSource{}, err
	}

	scope := "Conversation-scoped workflow advice for the existing OpenCode conversation " + status.Session + ". Preserve the user's original task, approval policy and required validation. No goal replacement, completion, stop or handoff authority is granted."
	taskID := "conversation:" + status.Session + ":" + observed.Instance
	spec := plane.TaskSpec{ScopeKind: "conversation_advice", Key: binding.SourceKey(), Scope: scope, Original: plane.Ref{Node: node, Owner: owner, Session: "opencode:" + status.Session, Incarnation: observed.Instance[:32]}, ExecutionHost: node, Transport: "native-opencode-advice", Runtime: "opencode", NativeSession: status.Session, NativeTask: taskID, NativeRevision: evaluatorDigest(scope + "\n" + observed.Instance), NativeIncarnation: observed.Instance, Requirements: []string{"runtime:opencode", "scope:conversation_advice"}}
	input := plane.NativeTaskInput{ScopeKind: spec.ScopeKind, Runtime: spec.Runtime, NativeSession: spec.NativeSession, NativeTask: taskID, NativeRevision: spec.NativeRevision, NativeIncarnation: spec.NativeIncarnation, MemberInput: plane.MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: node, Project: project, ProjectStatus: project.Source, Interface: "native-opencode-advice"}}
	metadata, _ := json.Marshal(map[string]any{"scope_kind": "conversation_advice", "identity_scope": project.Source, "phase": status.Phase, "instance": observed.Instance})
	task := nativeCoordinatorTask{ID: taskID, Revision: spec.NativeRevision, Instance: observed.Instance, Scope: scope, Metadata: metadata, CanSteer: status.Phase == "active"}
	task.Prepare = func(request, text string) (plane.TaskDispatch, error) {
		b := binding
		return plane.TaskDispatch{ID: request, Action: "steer", InputDigest: recovery.OpenCodeAdviceDigest(text), AdviceText: text, OpenCode: &b}, nil
	}
	makeAction := func(request, text, operation string) (recovery.OpenCodeAdviceAction, error) {
		retained, d, e := s.sessionCoord.service.NativeTaskRecord(node, owner, project.ID, spec, request)
		if e != nil || d == nil || d.OpenCode == nil || *d.OpenCode != binding || d.AdviceText != text ||
			operation == "steer" && (retained.Pending == nil || retained.Pending.ID != request) {
			return recovery.OpenCodeAdviceAction{}, errors.New("retained OpenCode dispatch unavailable")
		}
		claim := plane.TaskCommand{ID: d.BeginRequest, Task: retained.ID, Project: retained.Project, Revision: retained.Revision, Fence: d.Fence, Record: d.ID}
		if retained.Lease != nil {
			claim.Lease = retained.Lease.ID
			claim.Holder = retained.Lease.Holder
		}
		expected := status
		return recovery.OpenCodeAdviceAction{Expected: expected, Text: text, Permit: plane.OpenCodeDispatchPermit{Operation: operation, Binding: *d.OpenCode, InputDigest: d.InputDigest, Command: claim}}, nil
	}
	task.Steer = func(ctx context.Context, request, text string, permit func() error) (nativeSteeringReceipt, error) {
		action, e := makeAction(request, text, "steer")
		if e != nil {
			return nativeSteeringReceipt{}, errCodexNotDispatched
		}
		guard := func() error {
			if assert() != nil || permit == nil || permit() != nil {
				return recovery.ErrOpenCodeNotDispatched
			}
			return nil
		}
		r, e := s.sessions.OpenCodeAdvice(ctx, owner, observed, action, guard)
		if errors.Is(e, recovery.ErrOpenCodeNotDispatched) {
			e = errCodexNotDispatched
		}
		if e == nil && r.Outcome == "queued" {
			return nativeSteeringReceipt{Outcome: "queued", ClientID: request, Digest: r.Digest}, nil
		}
		return nativeSteeringReceipt{Outcome: "uncertain", ClientID: request, Digest: r.Digest}, e
	}
	task.Readback = func(ctx context.Context, d plane.TaskDispatch, _ string) (nativeSteeringReadback, error) {
		out := nativeSteeringReadback{Receipt: nativeSteeringReceipt{Outcome: "unknown", ClientID: d.ID, Digest: d.InputDigest}}
		action, e := makeAction(d.ID, d.AdviceText, "receipt")
		if e != nil {
			return out, e
		}
		r, e := s.sessions.OpenCodeAdvice(ctx, owner, observed, action, assert)
		if e == nil && r.Outcome == "journaled" {
			out.Receipt.Outcome = "acknowledged"
			out.MessageID = r.Entry
			out.OpenCodeStep = r.Step
			out.WatchingOpenCodeStep = r.WatchingStep
		}
		return out, e
	}
	return coordinatorNativeSource{node: node, input: input, spec: spec, task: task, assert: assert, canMessage: true}, nil
}
func (s *Server) openCodeEvaluatorObservations(parent context.Context, owner string, limit int, position map[string]uint64) []evaluator.Observation {
	out := []evaluator.Observation{}
	if limit <= 0 || !s.coordinatorEnabled() || len(s.openCodeProviders(owner)) == 0 {
		return out
	}
	ctx, stop := context.WithTimeout(parent, 5*time.Second)
	defer stop()
	rows, partial := s.openCodeSources(ctx, owner)
	seen := map[string]int{}
	for _, v := range rows {
		seen[v.Native.NativeSession]++
	}
	for checked := 0; checked < len(rows) && len(out) < min(limit, 4) && ctx.Err() == nil; checked++ {
		v := rows[observationIndex(position, "opencode", len(rows))]
		source, e := s.openCodeSource(ctx, owner, v)
		if e != nil {
			continue
		}
		text, _ := s.sessions.Scrollback(owner, v.Session.ID)
		ready := !partial && seen[v.Native.NativeSession] == 1 && source.task.CanSteer
		reason := ""
		if !ready {
			reason = "Native OpenCode inventory is partial, ambiguous or not in an active run; observation only."
		}
		retained, _, recordErr := s.sessionCoord.service.NativeTaskRecord(source.node, owner, source.input.Project.ID, source.spec, "")
		if recordErr != nil || retained.Pending != nil {
			ready = false
			reason = "Task authority or earlier uncertain delivery prevents new input."
		}
		out = append(out, evaluator.Observation{ID: "opencode:" + v.Native.NativeSession, Kind: "opencode_conversation_advice", BrokerSession: v.Session.ID, Host: s.name, State: v.Native.OpenCode.Phase, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Evidence: cleanEvaluatorEvidence(terminalReviewText(text, false)+"\n"+string(source.task.Metadata), 10000), CanSteer: ready, SteeringUnavailable: reason})
	}
	return out
}
func (s *Server) registerOpenCodeCoordinator(mux *router) {
	mux.Handle("GET /api/coordinator/opencode/sessions", s.protected(false, s.coordinatorHandler(s.getOpenCodeCoordinatorSessions)))
}
func (s *Server) getOpenCodeCoordinatorSessions(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, stop := context.WithTimeout(r.Context(), 5*time.Second)
	defer stop()
	rows, partial := s.openCodeSources(ctx, owner)
	items := []map[string]any{}
	for _, v := range rows {
		p := v.Native.OpenCode
		items = append(items, map[string]any{"id": p.Session, "broker_session": v.Session.ID, "native_instance": v.Instance, "phase": p.Phase, "scope": "conversation_advice"})
	}
	writeJSON(w, 200, map[string]any{"sessions": items, "partial": partial, "scope": "conversation_advice"})
}
