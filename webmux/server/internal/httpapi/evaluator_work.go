package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

type workPlacementBinding struct {
	Peer          *peerWorkPlacementBinding `json:"peer,omitempty"`
	NativeSession string                    `json:"native_session"`
	WorkDigest    string                    `json:"work_sha256"`
	Assignment    string                    `json:"assignment"`
	Worker        plane.Ref                 `json:"worker"`
	OfferRevision uint64                    `json:"offer_revision"`
	Invocation    string                    `json:"invocation"`
}

func workPlacementDigest(a plane.WorkAssignment) string {
	raw, _ := json.Marshal([]any{a.ID, a.Owner, a.Project, a.Spec, a.ParentScope, a.ParentRuntime, a.ParentNativeSession, a.ParentNativeRevision, a.ParentNativeInstance, a.SourceWorktree})
	return evaluatorDigest(string(raw))
}

func workPlacementObservation(a plane.WorkAssignment, o plane.WorkOffer) evaluator.Observation {
	nativeSession := ""
	if o.Native != nil {
		nativeSession = o.Native.Session
	}
	binding, _ := json.Marshal(workPlacementBinding{NativeSession: nativeSession, WorkDigest: workPlacementDigest(a), Assignment: a.ID, Worker: o.Worker, OfferRevision: o.Revision, Invocation: o.Invocation})
	anticipated := a
	if anticipated.State == "proposed" {
		anticipated.Fence++
	}
	input := a.DeliveryInput
	if input == "" {
		input, _ = workDeliveryText(anticipated)
	}
	if input != "" {
		input = "WebMux independent evaluator: " + input
	}
	evidence, _ := json.Marshal(map[string]any{"work": a.Spec, "parent_scope_sha256": evaluatorDigest(a.ParentScope), "worker": o, "delivery_state": a.DeliveryState, "admission": "A candidate offer only. Fresh native, source and hardware checks are required before transactional capacity admission. This does not transfer the parent task."})
	return evaluator.Observation{ID: "work-placement:" + evaluatorDigest(string(binding)), Kind: "work-placement", Host: o.ExecutionHost, State: "proposed; admission required", Evidence: string(evidence), Binding: string(binding), ActionInput: input, CanSteer: input != ""}
}

// Selection reads retained owner proposals and opt-in offers. It does not
// launch/probe a CLI, scan another account or turn peer summaries into permits.
func (s *Server) workPlacementObservations(ctx context.Context, owner string, position map[string]uint64) []evaluator.Observation {
	out := []evaluator.Observation{}
	if ctx.Err() != nil || !s.coordinatorEnabled() {
		return out
	}
	node, err := s.coordinationNode()
	if err != nil {
		return out
	}
	rows, err := s.sessionCoord.service.PendingOwnerWork(node, owner)
	if err != nil || len(rows) == 0 {
		return out
	}
	// Already-admitted delivery is a deterministic maintenance duty, not another
	// model decision or a reason to starve later proposals in the review window.
	proposed := rows[:0]
	for _, a := range rows {
		if a.State == "proposed" {
			proposed = append(proposed, a)
		}
	}
	rows = proposed
	if len(rows) == 0 {
		return out
	}
	snapshots, err := s.coordinationSnapshots()
	if err != nil {
		return out
	}
	inputs := s.coordinationInputs(node, snapshots)
	// Scan a bounded rotating proposal window; an unavailable first project
	// cannot monopolize all later review cycles.
	for scanned := 0; scanned < min(16, len(rows)) && len(out) < 4 && ctx.Err() == nil; scanned++ {
		a := rows[observationIndex(position, "work-placement", len(rows))]

		if a.State != "proposed" || a.ParentRuntime != "codex" || a.ParentNativeSession == "" {
			continue
		}
		_, offers, e := s.sessionCoord.service.WorkCandidates(node, owner, a.Project, inputs)
		if e != nil {
			continue
		}
		sort.Slice(offers, func(i, j int) bool { return offers[i].Worker.Key() < offers[j].Worker.Key() })
		local := []evaluator.Observation{}
		for _, o := range offers {
			if o.ContextDigest != a.Spec.ContextDigest || o.Worktree == a.SourceWorktree || o.Native == nil || o.Native.Session == a.ParentNativeSession {
				continue
			}
			observation := workPlacementObservation(a, o)
			if len(observation.Evidence) > 24000 {
				continue
			} // Full scope is never silently truncated.
			local = append(local, observation)
		}
		remote := s.peerWorkPlacementObservations(node, a, position)
		// Interleave hosts with local options instead of filling the whole
		// model window with the first local worktree's offers.
		for len(out) < 4 && (len(local) > 0 || len(remote) > 0) {
			if len(local) > 0 {
				i := observationIndex(position, "work-local:"+a.ID, len(local))
				out = append(out, local[i])
				local = append(local[:i], local[i+1:]...)
			}
			if len(out) < 4 && len(remote) > 0 {
				out = append(out, remote[0])
				remote = remote[1:]
			}
		}
	}
	return out
}

func (s *Server) workSourceProof(ctx context.Context, owner string, worker plane.Ref, invocation string, candidate ...string) (plane.WorkerContext, coordinatorNativeSource, error) {
	node, nodeErr := s.coordinationNode()
	if nodeErr != nil || worker.Node != node || worker.Owner != owner || !s.coordinatorEnabled() {
		return plane.WorkerContext{}, coordinatorNativeSource{}, plane.ErrUnauthorized
	}
	hint := ""
	if len(candidate) == 1 {
		hint = candidate[0]
	}
	source, bound, err := s.observeWorkerSource(ctx, owner, worker, invocation, hint)
	if err != nil {
		return plane.WorkerContext{}, coordinatorNativeSource{}, err
	}
	s.refreshCoordinationBindings(ctx, []session.Session{source.Session})
	inputs := s.coordinationInputs(node, []session.Session{source.Session})
	if len(inputs) != 1 || inputs[0].Ref != worker {
		return plane.WorkerContext{}, coordinatorNativeSource{}, plane.ErrUnauthorized
	}
	proof, err := plane.InspectWorkContext(ctx, inputs[0], s.store.Home, coordinationLocal(source.Session))
	if err != nil {
		return proof, coordinatorNativeSource{}, err
	}
	native, err := s.boundWorkerNativeSource(ctx, owner, source, bound)
	if err != nil {
		return proof, native, err
	}
	if !native.canMessage || !native.task.canSteerWork() {
		return proof, native, plane.ErrAssignmentConflict
	}
	proof.Invocation, proof.Instance, proof.BrokerRun = source.Invocation, source.Instance, source.BrokerRun
	proof.ObservedAt, proof.ExpiresAt = source.ObservedAt, source.ObservedAt.Add(10*time.Second)
	proof.Native = workNativeIdentity(native)
	return proof, native, nil
}

func workDeliveryText(a plane.WorkAssignment) (string, error) {
	// This payload contains only retained scope and opaque receipt selectors. The
	// model chooses a bound target; it cannot author commands or replace scope.
	message := struct {
		Contract   string `json:"contract"`
		Assignment string `json:"assignment"`
		Fence      uint64 `json:"fence"`
		Project    string `json:"project_id"`
		Parent     string `json:"parent_task_id"`
		Scope      string `json:"scope"`
		Context    string `json:"context_sha256"`
		Policy     string `json:"policy"`
	}{"webmux-work-delivery/v1", a.ID, a.Fence, a.Project, a.Spec.Parent, a.Spec.Scope, a.Spec.ContextDigest, "Preserve your original goal, required reviews and validation. This is an explicitly authorized independent work unit, not a parent-task transfer. Use the local webmux_assignment_report tool to acknowledge, then request running; execute only on a fresh start-once disposition. A historical receipt never authorizes another start. If scope conflicts with your goal or inputs are unavailable, refuse/report failure. Report result/failure through the same local tool; a report is not independent completion. No fleet polling or other worker control is required."}
	raw, err := json.Marshal(message)
	if err != nil || len(raw) > 14000 {
		return "", plane.ErrInvalid
	}
	return string(raw), nil
}

func (s *Server) placeObservedWork(ctx context.Context, owner string, o evaluator.Observation, current func() error) (string, error) {
	var binding workPlacementBinding
	if o.Kind != "work-placement" || json.Unmarshal([]byte(o.Binding), &binding) != nil || o.ID != "work-placement:"+evaluatorDigest(o.Binding) || binding.Peer == nil && binding.Worker.Owner != owner {
		return "", evaluatorRefused("Placement target is not bound to this owner observation.")
	}
	if current == nil {
		current = func() error { return nil }
	}
	if binding.Peer != nil {
		return s.placeObservedPeerWork(ctx, owner, o, binding, current)
	}
	node, err := s.coordinationNode()
	if err != nil || binding.Worker.Node != node {
		return "", evaluatorRefused("Remote assignment admission is unavailable; no remote capacity was inferred.")
	}
	a, err := s.sessionCoord.service.WorkAssignment(node, owner, binding.Assignment)
	if err != nil {
		return "", evaluatorRefused("Work proposal is unavailable for this owner.")
	}
	if binding.WorkDigest != workPlacementDigest(a) {
		return "", evaluatorRefused("The observed immutable work scope or original parent binding changed.")
	}
	if a.State == "admitted" && a.Worker != nil && *a.Worker == binding.Worker && a.OfferRevision == binding.OfferRevision && a.WorkerInvocation == binding.Invocation {
		return s.deliverWorkAssignment(ctx, a, current)
	}
	if a.State != "proposed" {
		return "", evaluatorRefused("This proposal has already advanced; no new placement was made.")
	}
	// Refuse oversized wire scope before reserving capacity.
	if _, err = workDeliveryText(a); err != nil {
		return "", evaluatorRefused("The complete work scope exceeds the native delivery bound.")
	}
	parent, err := s.nativeSourceForRuntime(ctx, owner, a.ParentRuntime, a.ParentNativeSession, false)
	if err != nil || parent.task.Revision != a.ParentNativeRevision || parent.task.Instance != a.ParentNativeInstance || parent.task.Scope != a.ParentScope || parent.input.Project == nil || parent.input.Project.ID != a.Project || parent.input.Project.Worktree != a.SourceWorktree {
		return "", evaluatorRefused("The original parent goal, project or native incarnation changed.")
	}
	proof, native, err := s.workSourceProof(ctx, owner, binding.Worker, binding.Invocation, binding.NativeSession)
	if err != nil {
		return "", evaluatorRefused("Fresh selected-worker identity or committed inputs are unavailable.")
	}
	sample := s.hardwareObservation()
	if sample == nil {
		return "", evaluatorRefused("Fresh local hardware measurements are unavailable.")
	}
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), node, func(inputs []plane.MemberInput) error {
		if parent.assert() != nil || current() != nil || ctx.Err() != nil {
			return plane.ErrUnauthorized
		}
		var e error
		a, e = s.sessionCoord.service.AdmitWork(node, owner, a.ID, binding.Worker, binding.OfferRevision, inputs, proof, *sample)
		return e
	})
	if err != nil {
		return "", evaluatorRefused("Capacity, offer, worker, context or project authority changed; no assignment was admitted.")
	}
	return s.deliverObservedWorkAssignment(ctx, a, proof, native, current)
}

// Admission is durable before delivery. Retrying this operation uses the SAME
// native request identity, whose existing task ledger permits one attempt only.
func (s *Server) deliverWorkAssignment(ctx context.Context, a plane.WorkAssignment, current func() error) (string, error) {
	if a.Worker == nil || a.Native == nil || a.State != "admitted" || a.DeliveryState == "acknowledged" || a.DeliveryState == "refused" {
		return "", evaluatorRefused("No pending admitted delivery is available.")
	}
	proof, native, err := s.workSourceProof(ctx, a.Owner, *a.Worker, a.WorkerInvocation, a.Native.Session)
	if err != nil {
		return "", evaluatorRefused("Fresh admitted worker identity is unavailable; capacity remains reserved.")
	}
	return s.deliverObservedWorkAssignment(ctx, a, proof, native, current)
}

func (s *Server) deliverObservedWorkAssignment(ctx context.Context, a plane.WorkAssignment, proof plane.WorkerContext, native coordinatorNativeSource, current func() error) (string, error) {
	if !s.coordinatorEnabled() || a.Worker == nil || a.Native == nil || a.State != "admitted" || proof.Ref != *a.Worker || proof.Invocation != a.WorkerInvocation || !proof.Local || proof.ExecutionHost != a.Authority || proof.Project != a.Project || time.Now().After(proof.ExpiresAt) || proof.Instance != a.WorkerInstance || proof.ContextDigest != a.Spec.ContextDigest || proof.Worktree != a.Worktree || proof.Native == nil || *proof.Native != *a.Native || *workNativeIdentity(native) != *a.Native {
		return "", evaluatorRefused("The admitted worker invocation, native goal or committed inputs changed; capacity remains reserved.")
	}
	text, err := workDeliveryText(a)
	if err != nil {
		return "", evaluatorRefused("Work scope cannot be delivered within the native bound.")
	}
	a, err = s.sessionCoord.service.PrepareWorkDelivery(a.Authority, a.Owner, a.ID, a.Fence, *a.Native, text)
	if err != nil {
		return "", evaluatorRefused("Cannot bind the exact work notification before dispatch.")
	}
	text = a.DeliveryInput
	if current == nil {
		current = func() error { return nil }
	}
	bindingCurrent := func() error {
		now := time.Now()
		if now.After(proof.ExpiresAt) || proof.ObservedAt.After(now.Add(5*time.Second)) || proof.ExpiresAt.Sub(proof.ObservedAt) > 10*time.Second {
			return plane.ErrAssignmentConflict
		}
		return current()
	}
	requestID := fmt.Sprintf("work-delivery-%s-%d", a.ID, a.Fence)
	receipt, sendErr := s.steerObservedNativeSubject(ctx, a.Owner, native, text, requestID, bindingCurrent)
	outcome := "acknowledged"
	if sendErr != nil {
		outcome = "uncertain"

	}
	_, recordErr := s.sessionCoord.service.RecordWorkDelivery(a.Authority, a.Owner, a.ID, a.Fence, *a.Native, outcome, evaluatorDigest(receipt+"\n"+outcome))
	if recordErr != nil {
		return receipt, errors.New("Work notification evidence could not be retained; capacity remains reserved and native input is not replayed")
	}
	detail := fmt.Sprintf("assignment=%s fence=%d delivery=%s; notification does not prove execution or completion; %s", a.ID, a.Fence, outcome, receipt+"; exact_native_input="+"WebMux independent evaluator: "+text)
	if sendErr != nil {
		return strings.TrimSpace(detail), errors.New("Native assignment delivery is unconfirmed; reconcile the retained request without resending input")
	}
	return strings.TrimSpace(detail), nil
}

// Caller can hold the mode effect gate. Do not create an engine or recursively
// acquire that gate here; the always-on owner worker creates missing engines.
func (s *Server) wakeWorkReviewer(owner string) {
	s.evaluatorMu.Lock()
	engine := s.evaluators[owner]
	s.evaluatorMu.Unlock()
	if engine != nil {
		_ = engine.WakeWork()
	}
}

// Proposals must fit their complete native wire representation. Rejecting this
// before retention avoids an accepted work unit that can never be delivered.
func workScopeDeliverable(scope string) bool {
	a := plane.WorkAssignment{ID: strings.Repeat("f", 64), Project: strings.Repeat("f", 64), Fence: 1, Spec: plane.WorkSpec{Parent: strings.Repeat("f", 64), Scope: scope, ContextDigest: strings.Repeat("f", 64)}}
	_, err := workDeliveryText(a)
	return err == nil
}
