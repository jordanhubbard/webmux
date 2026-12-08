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

func (s *Server) piProviders(owner string) []session.Session {
	out := []session.Session{}
	for _, v := range s.sessions.List(owner) {
		// These are lookup hints only. Every result needs a fresh authenticated
		// provider challenge; saved metadata can never grant native authority.
		hint := v.Recovery != nil && v.Recovery.Activity != nil && v.Recovery.Activity.CLI == "pi" || v.CoordinationActivity != nil && v.CoordinationActivity.CLI == "pi"
		if v.State == "connected" && coordinationLocal(v) && hint {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (s *Server) piSources(ctx context.Context, owner string) ([]session.PiWorkSource, bool) {
	out := []session.PiWorkSource{}
	partial := false
	providers := s.piProviders(owner)
	for i, v := range providers {
		if i >= 64 || ctx.Err() != nil {
			partial = true
			break
		}
		sources, p, e := s.sessions.ObservePiSources(ctx, owner, v.ID)
		if e != nil {
			partial = true
			continue
		}
		partial = partial || p
		out = append(out, sources...)
	}
	return out, partial
}
func (s *Server) piCoordinatorSource(ctx context.Context, owner, id string) (coordinatorNativeSource, error) {
	if !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) {
		return coordinatorNativeSource{}, errors.New("Pi coordinator is disabled")
	}
	probe, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	sources, partial := s.piSources(probe, owner)
	var selected *session.PiWorkSource
	for _, v := range sources {
		if v.Native.NativeSession == id {
			if selected != nil {
				return coordinatorNativeSource{}, errors.New("ambiguous native Pi conversation")
			}
			copy := v
			selected = &copy
		}
	}
	if selected == nil || partial {
		return coordinatorNativeSource{}, errors.New("fresh complete native Pi identity unavailable")
	}
	return s.piSource(ctx, owner, *selected)
}
func (s *Server) piSource(ctx context.Context, owner string, observed session.PiWorkSource) (coordinatorNativeSource, error) {
	if observed.Native.Pi == nil || !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) {
		return coordinatorNativeSource{}, errors.New("native Pi owner unavailable")
	}
	status := *observed.Native.Pi
	node, err := s.coordinationNode()
	if err != nil {
		return coordinatorNativeSource{}, err
	}
	provider := coordinationRef(node, observed.Session)
	binding := plane.PiAdviceBinding{Provider: provider, Invocation: observed.Native.Instance, Session: status.Session, Generation: status.Generation, Run: status.Run}
	if !binding.Valid() {
		return coordinatorNativeSource{}, errors.New("native Pi run unavailable")
	}
	project, err := plane.InspectRepository(ctx, observed.Native.Directory)
	if err != nil || project == nil || project.Source != "verified-git" {
		return coordinatorNativeSource{}, errors.New("verified Pi repository unavailable")
	}
	assert := func() error {
		current, e := s.sessions.Get(owner, provider.Session)
		if ctx.Err() != nil || e != nil || !s.coordinatorEnabled() || !s.federationOwnerAllowed(owner) || current.State != "connected" || coordinationRef(node, current) != provider {
			return errors.New("Pi owner or provider changed")
		}
		return nil
	}
	scope := "Conversation-scoped workflow advice for the existing Pi conversation " + status.Session + ". Preserve the user's original task, approval policy and required validation. No goal replacement, completion, stop or handoff authority is granted."
	taskID := "conversation:" + status.Session + ":" + observed.Instance
	spec := plane.TaskSpec{ScopeKind: "conversation_advice", Key: binding.SourceKey(), Scope: scope, Original: plane.Ref{Node: node, Owner: owner, Session: "pi:" + status.Session, Incarnation: observed.Instance[:32]}, ExecutionHost: node, Transport: "native-pi-advice", Runtime: "pi", NativeSession: status.Session, NativeTask: taskID, NativeRevision: evaluatorDigest(scope + "\n" + observed.Instance), NativeIncarnation: observed.Instance, Requirements: []string{"runtime:pi", "scope:conversation_advice"}}
	input := plane.NativeTaskInput{ScopeKind: spec.ScopeKind, Runtime: spec.Runtime, NativeSession: spec.NativeSession, NativeTask: taskID, NativeRevision: spec.NativeRevision, NativeIncarnation: spec.NativeIncarnation, MemberInput: plane.MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: node, Project: project, ProjectStatus: "verified-git", Interface: "native-pi-advice"}}
	metadata, _ := json.Marshal(map[string]any{"scope_kind": "conversation_advice", "phase": status.Phase, "run": status.Run, "instance": observed.Instance})
	task := nativeCoordinatorTask{ID: taskID, Revision: spec.NativeRevision, Instance: observed.Instance, Scope: scope, Metadata: metadata, CanSteer: status.Phase == "active"}
	task.Prepare = func(request, text string) (plane.TaskDispatch, error) {
		b := binding
		return plane.TaskDispatch{ID: request, Action: "steer", InputDigest: recovery.PiAdviceDigest(text), AdviceText: text, Pi: &b}, nil
	}
	makeAction := func(request, text, operation string) (recovery.PiAdviceAction, error) {
		retained, _, e := s.sessionCoord.service.NativeTaskRecord(node, owner, project.ID, spec, request)
		if e != nil || retained.Pending == nil || retained.Pending.ID != request || retained.Pending.Pi == nil || retained.Pending.AdviceText != text {
			return recovery.PiAdviceAction{}, errors.New("retained Pi dispatch unavailable")
		}
		d := retained.Pending
		claim := plane.TaskCommand{ID: d.BeginRequest, Task: retained.ID, Project: retained.Project, Revision: retained.Revision, Fence: d.Fence, Record: d.ID}
		if retained.Lease != nil {
			claim.Lease = retained.Lease.ID
			claim.Holder = retained.Lease.Holder
		}
		expected := status
		expected.Run = d.Pi.Run
		return recovery.PiAdviceAction{Expected: expected, Text: text, Permit: plane.PiDispatchPermit{Operation: operation, Binding: *d.Pi, InputDigest: d.InputDigest, Command: claim}}, nil
	}
	task.Steer = func(ctx context.Context, request, text string, permit func() error) (nativeSteeringReceipt, error) {
		action, e := makeAction(request, text, "steer")
		if e != nil {
			return nativeSteeringReceipt{}, errCodexNotDispatched
		}
		guard := func() error {
			if assert() != nil || permit == nil || permit() != nil {
				return recovery.ErrPiNotDispatched
			}
			return nil
		}
		r, e := s.sessions.PiAdvice(ctx, owner, observed, action, guard)
		if errors.Is(e, recovery.ErrPiNotDispatched) {
			e = errCodexNotDispatched
		}
		return nativeSteeringReceipt{Outcome: "uncertain", ClientID: request, Digest: r.Digest}, e
	}
	task.Readback = func(ctx context.Context, d plane.TaskDispatch, _ string) (nativeSteeringReadback, error) {
		out := nativeSteeringReadback{Receipt: nativeSteeringReceipt{Outcome: "unknown", ClientID: d.ID, Digest: d.InputDigest}}
		action, e := makeAction(d.ID, d.AdviceText, "receipt")
		if e != nil {
			return out, e
		}
		r, e := s.sessions.PiAdvice(ctx, owner, observed, action, assert)
		if e == nil && r.Outcome == "journaled" {
			out.Receipt.Outcome = "acknowledged"
			out.MessageID = r.Entry
		}
		return out, e
	}
	return coordinatorNativeSource{node: node, input: input, spec: spec, task: task, assert: assert, canMessage: true}, nil
}
func (s *Server) piEvaluatorObservations(parent context.Context, owner string, limit int, position map[string]uint64) []evaluator.Observation {
	out := []evaluator.Observation{}
	if limit <= 0 || !s.coordinatorEnabled() || len(s.piProviders(owner)) == 0 {
		return out
	}
	ctx, stop := context.WithTimeout(parent, 5*time.Second)
	defer stop()
	rows, partial := s.piSources(ctx, owner)
	seen := map[string]int{}
	for _, v := range rows {
		seen[v.Native.NativeSession]++
	}
	for checked := 0; checked < len(rows) && len(out) < min(limit, 4) && ctx.Err() == nil; checked++ {
		v := rows[observationIndex(position, "pi", len(rows))]
		source, e := s.piSource(ctx, owner, v)
		if e != nil {
			continue
		}
		text, _ := s.sessions.Scrollback(owner, v.Session.ID)
		ready := !partial && seen[v.Native.NativeSession] == 1 && source.task.CanSteer
		reason := ""
		if !ready {
			reason = "Native Pi inventory is partial, ambiguous or not in an active run; observation only."
		}
		retained, _, recordErr := s.sessionCoord.service.NativeTaskRecord(source.node, owner, source.input.Project.ID, source.spec, "")
		if recordErr != nil || retained.Pending != nil {
			ready = false
			reason = "Task authority or earlier uncertain delivery prevents new input."
		}
		out = append(out, evaluator.Observation{ID: "pi:" + v.Native.NativeSession, Kind: "pi_conversation_advice", BrokerSession: v.Session.ID, Host: s.name, State: v.Native.Pi.Phase, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Evidence: cleanEvaluatorEvidence(terminalReviewText(text, false)+"\n"+string(source.task.Metadata), 10000), CanSteer: ready, SteeringUnavailable: reason})
	}
	return out
}
func (s *Server) registerPiCoordinator(mux *router) {
	mux.Handle("GET /api/coordinator/pi/sessions", s.protected(false, s.coordinatorHandler(s.getPiCoordinatorSessions)))
}
func (s *Server) getPiCoordinatorSessions(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, stop := context.WithTimeout(r.Context(), 5*time.Second)
	defer stop()
	rows, partial := s.piSources(ctx, owner)
	items := []map[string]any{}
	for _, v := range rows {
		p := v.Native.Pi
		items = append(items, map[string]any{"id": p.Session, "broker_session": v.Session.ID, "native_instance": v.Instance, "phase": p.Phase, "run": p.Run, "scope": "conversation_advice"})
	}
	writeJSON(w, 200, map[string]any{"sessions": items, "partial": partial, "scope": "conversation_advice"})
}
