package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/clauderuntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func (s *Server) claudeCoordinatorSource(ctx context.Context, owner, id string) (coordinatorNativeSource, error) {
	catalog, p, assert, err := s.claudeCatalog(ctx, owner)
	if err != nil {
		return coordinatorNativeSource{}, err
	}
	snapshot, err := catalog.Read(ctx, owner, id, assert)
	if err != nil {
		return coordinatorNativeSource{}, err
	}
	probe, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	node, err := s.coordinationNode()
	if err != nil {
		return coordinatorNativeSource{}, err
	}
	project, err := s.nativeSteeringProject(probe, owner, node, "claude", id, snapshot.Directory(), p.AllowMessages, assert)
	if err != nil {
		return coordinatorNativeSource{}, err
	}
	taskID := "conversation:" + id + ":" + snapshot.Instance
	scope := "Conversation-scoped workflow advice for the existing Claude conversation " + id + ". Preserve the user's current goal, approval policy and required validation. No exact-turn execution, task completion, source stop or handoff authority is granted."
	spec := plane.TaskSpec{ScopeKind: "conversation_advice", Key: "native:" + node + ":claude:" + taskID, Scope: scope, Original: plane.Ref{Node: node, Owner: owner, Session: "claude:" + id, Incarnation: snapshot.Instance[:32]}, ExecutionHost: node, Transport: "native-claude-advice", Runtime: "claude", NativeSession: id, NativeTask: taskID, NativeRevision: evaluatorDigest(scope + "\n" + snapshot.Instance), NativeIncarnation: snapshot.Instance, Requirements: []string{"runtime:claude", "scope:conversation_advice"}}
	input := plane.NativeTaskInput{ScopeKind: spec.ScopeKind, Runtime: spec.Runtime, NativeSession: id, NativeTask: taskID, NativeRevision: spec.NativeRevision, NativeIncarnation: snapshot.Instance, MemberInput: plane.MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: node, Project: project, ProjectStatus: project.Source, Interface: "native-peer-advice"}}
	metadata, _ := json.Marshal(map[string]any{"session": snapshot, "scope_kind": "conversation_advice", "exact_turn_control": false, "identity_scope": project.Source})
	task := nativeCoordinatorTask{ID: taskID, Revision: spec.NativeRevision, Instance: snapshot.Instance, Scope: scope, Metadata: metadata, CanSteer: snapshot.CanAdvise()}
	task.Prepare = func(request, text string) (plane.TaskDispatch, error) {
		intent, e := native.PrepareAdvice(request, text)
		if e != nil {
			return plane.TaskDispatch{}, e
		}
		return plane.TaskDispatch{ID: request, Action: "steer", InputDigest: intent.InputDigest, NativeSenderPID: intent.SenderPID, NativeSenderStart: intent.SenderStart, AdviceText: text}, nil
	}
	task.Steer = func(ctx context.Context, request, text string, permit func() error) (nativeSteeringReceipt, error) {
		guard := func() error {
			if assert() != nil || permit == nil || permit() != nil {
				return native.ErrNotDispatched
			}
			return nil
		}
		receipt, e := catalog.SendAdvice(ctx, owner, snapshot, request, text, guard)
		if errors.Is(e, native.ErrNotDispatched) {
			e = errCodexNotDispatched
		}
		return nativeSteeringReceipt{Outcome: receipt.Outcome, ClientID: request, Digest: receipt.InputDigest}, e
	}
	task.Readback = func(ctx context.Context, dispatch plane.TaskDispatch, cursor string) (nativeSteeringReadback, error) {
		intent := native.Advice{ID: dispatch.ID, InputDigest: dispatch.InputDigest, SenderPID: dispatch.NativeSenderPID, SenderStart: dispatch.NativeSenderStart}
		receipt, next, e := catalog.ReceiptPage(ctx, owner, snapshot, intent, dispatch.AdviceText, cursor, assert)
		out := nativeSteeringReadback{Next: next, Receipt: nativeSteeringReceipt{Outcome: "unknown", ClientID: dispatch.ID, Digest: dispatch.InputDigest}}
		if e == nil && receipt.Outcome == "delivered" {
			out.Receipt.Outcome = "acknowledged"
			out.MessageID = receipt.NativeUserID
		}
		return out, e
	}
	return coordinatorNativeSource{node: node, input: input, spec: spec, task: task, assert: assert, canMessage: p.AllowMessages}, nil
}

// The trusted observer supplies source identity; model output selects only a
// fixed intervention and cannot configure a provider, native path or process.
func (s *Server) claudeEvaluatorObservations(parent context.Context, owner string, limit int, position map[string]uint64) []evaluator.Observation {
	out := []evaluator.Observation{}
	if limit <= 0 || !s.coordinatorEnabled() {
		return out
	}
	ctx, stop := context.WithTimeout(parent, 4*time.Second)
	defer stop()
	catalog, p, assert, err := s.claudeCatalog(ctx, owner)
	if err != nil {
		return out
	}
	sort.Strings(p.SessionIDs)
	for scanned := 0; scanned < len(p.SessionIDs); scanned++ {
		if len(out) >= min(limit, 8) || ctx.Err() != nil {
			break
		}
		id := p.SessionIDs[observationIndex(position, "claude", len(p.SessionIDs))]
		snapshot, e := catalog.Read(ctx, owner, id, assert)
		if e != nil {
			continue
		}
		history, e := catalog.History(ctx, owner, snapshot, assert)
		if e != nil {
			continue
		}
		evidence, _ := json.Marshal(history)
		reason := "Native advice policy or a verified local authority is unavailable; observation only."
		canSteer := false
		if source, e := s.claudeCoordinatorSource(ctx, owner, id); e == nil {
			retained, _, recordErr := s.sessionCoord.service.NativeTaskRecord(source.node, owner, source.input.Project.ID, source.spec, "")
			if recordErr == nil {
				canSteer = source.canMessage && source.task.CanSteer
				reason = ""
				if !canSteer {
					reason = "Native conversation state is not qualified for advice, or advice is disabled; no input will be sent."
				}
			}
			metadata := map[string]any{"scope_kind": "conversation_advice", "exact_turn_control": false, "instance": snapshot.Instance, "scope": source.spec.Scope, "identity_scope": source.input.Project.Source}
			if recordErr == nil && retained.ID != "" {
				custody := retained
				custody.UnresolvedAdvice = nil
				metadata["custody"] = custody
				if len(retained.UnresolvedAdvice) != 0 {
					unknown := []map[string]string{}
					for _, advice := range retained.UnresolvedAdvice {
						unknown = append(unknown, map[string]string{"dispatch_id": advice.ID, "input_sha256": advice.InputDigest, "state": advice.State})
					}
					metadata["unresolved_advice"] = unknown
				}
				if retained.Pending != nil && !retained.CanQueueIndependentAdvice() {
					canSteer = false
					reason = "Earlier advice is still being admitted or the unknown-advice queue is full; no new input will be sent."
				} else if retained.Pending != nil || len(retained.UnresolvedAdvice) != 0 {
					metadata["advice_delivery_notice"] = "Earlier advice remains unknown. Never repeat it; only different guidance justified by new evidence may be proposed."
				}
			}
			raw, _ := json.Marshal(metadata)
			evidence = append(append(evidence, '\n'), raw...)
		}
		if assert() != nil {
			return []evaluator.Observation{}
		}
		out = append(out, evaluator.Observation{ID: "claude:" + id, Kind: "claude_conversation_advice", Host: s.name, State: snapshot.Status, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Evidence: cleanEvaluatorEvidence(string(evidence), 10000), CanSteer: canSteer, SteeringUnavailable: reason})
	}
	return out
}
func (s *Server) coordinatorNativeReference(ctx context.Context, owner, reference string) (coordinatorNativeSource, bool, error) {
	for _, runtime := range []string{"codex", "claude", "pi", "opencode"} {
		if strings.HasPrefix(reference, runtime+":") {
			source, err := s.nativeSourceForRuntime(ctx, owner, runtime, strings.TrimPrefix(reference, runtime+":"), false)
			return source, true, err
		}
	}
	return coordinatorNativeSource{}, false, fmt.Errorf("not a native reference")
}
