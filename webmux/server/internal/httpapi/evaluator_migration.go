package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
)

type migrationProposalGuard func(coordinatorNativeSource, handoffpolicy.View) error

type migrationPlacementBinding struct {
	Session        string                   `json:"native_session"`
	Scope          string                   `json:"original_spec_sha256"`
	Policy         string                   `json:"owner_policy_revision"`
	Validation     string                   `json:"acceptance_policy_sha256"`
	PeerKey        string                   `json:"peer_scope_key"`
	PeerGeneration uint64                   `json:"peer_scope_generation"`
	Route          plane.HandoffSourceRoute `json:"destination_route"`
}
type migrationPeerCandidate struct {
	binding  migrationPlacementBinding
	hardware hostmetrics.Snapshot
}

// This is an opportunity filter, not a resource reservation. The receiver must
// still preflight its actual worker configuration before any source pause.
func migrationMayImprove(source, dest hostmetrics.Snapshot, now time.Time) bool {
	if !source.Fresh(now) || !dest.Fresh(now) || source.OS != "linux" || dest.OS != source.OS || dest.Arch != source.Arch || source.CPU.Utilization.Value == nil || dest.CPU.Utilization.Value == nil || source.Memory.Available.Value == nil || dest.Memory.Available.Value == nil {
		return false
	}
	cpu := dest.CPU.Logical >= source.CPU.Logical && *source.CPU.Utilization.Value >= 80 && *dest.CPU.Utilization.Value <= 50
	memory := source.Memory.Total.Value != nil && dest.Memory.Total.Value != nil && *source.Memory.Total.Value > 0 && *dest.Memory.Total.Value > 0 && *source.Memory.Available.Value / *source.Memory.Total.Value < .2 && *dest.Memory.Available.Value / *dest.Memory.Total.Value > .4 && *dest.Memory.Available.Value > 2**source.Memory.Available.Value
	return cpu || memory
}
func migrationSpecDigest(spec plane.TaskSpec) string {
	raw, _ := json.Marshal(spec)
	return evaluatorDigest(string(raw))
}
func (s *Server) migrationPeerCandidates(owner string, source coordinatorNativeSource, settings handoffpolicy.View, local hostmetrics.Snapshot) []migrationPeerCandidate {
	out := []migrationPeerCandidate{}
	if source.input.Project == nil {
		return out
	}
	jobs, e := s.coordinationPeerJobs(nil, coordinationPeerProject{owner: owner, project: source.input.Project.ID})
	if e != nil {
		return out
	}
	cache := &s.sessionCoord.peers
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	now := time.Now()
	for _, job := range jobs {
		p := job.peer
		if !p.CoordinationHandoff || p.CoordinationOwner != owner || !settings.Allows(p.ID, false) || !validNodePin(p.Identity) || p.Identity.Owner != owner {
			continue
		}
		view, ok := cache.values[job.key]
		scope := cache.scopes[job.key]
		if !ok || scope == nil || scope.serial == 0 || view.State != "current" || view.Expires == nil || !now.Before(*view.Expires) || view.Snapshot == nil {
			continue
		}
		snapshot := view.Snapshot
		if !snapshot.MigrationReceiver || !snapshot.Enabled || !snapshot.Valid(p.Identity.NodeID, p.Identity.Owner, source.input.Project.ID) || snapshot.SourceNode != source.node || snapshot.SourceOwner != owner || snapshot.Hardware == nil || !migrationMayImprove(local, *snapshot.Hardware, now) {
			continue
		}
		route := plane.HandoffSourceRoute{Peer: p.ID, Node: p.Identity.NodeID, Owner: p.Identity.Owner, TLSKey: p.Identity.TLSKey}
		if !route.Valid() || route.Node == source.node {
			continue
		}
		out = append(out, migrationPeerCandidate{binding: migrationPlacementBinding{PeerKey: job.key, PeerGeneration: scope.serial, Route: route}, hardware: *snapshot.Hardware})
	}
	return out
}
func migrationPlacementObservation(source coordinatorNativeSource, settings handoffpolicy.View, validation string, local hostmetrics.Snapshot, candidate migrationPeerCandidate) evaluator.Observation {
	binding := candidate.binding
	binding.Session = source.spec.NativeSession
	binding.Scope = migrationSpecDigest(source.spec)
	binding.Policy = settings.Revision
	binding.Validation = validation
	raw, _ := json.Marshal(binding)
	// Sample timestamps are checked at selection and dispatch, not hashed as new
	// work. Only a bounded resource summary and complete original scope are shown.
	evidence, _ := json.Marshal(map[string]any{"original_scope": source.spec.Scope, "source": map[string]any{"cpu": local.CPU, "memory": local.Memory, "swap": local.Swap, "disk": local.Disk, "gpus": local.GPUs}, "destination": map[string]any{"cpu": candidate.hardware.CPU, "memory": candidate.hardware.Memory, "swap": candidate.hardware.Swap, "disk": candidate.hardware.Disk, "gpus": candidate.hardware.GPUs}, "migration": "An opportunity for the existing original goal, not independent work. Scope-bound validation and supervisor ownership are configured. Receiver readiness and actual workspace capacity remain unproven until preflight. Choose only when expected wall-time benefit exceeds checkpoint/transfer cost; preserve required platform constraints."})
	if len(evidence) > 24000 {
		return evaluator.Observation{}
	}
	input, _ := json.Marshal(map[string]any{"action": "migrate_original", "binding": binding})
	return evaluator.Observation{ID: "migration-placement:" + evaluatorDigest(string(raw)), Kind: "migration-placement", Host: binding.Route.Node, State: "candidate; receiver preflight required", Binding: string(raw), ActionInput: string(input), Evidence: string(evidence), CanSteer: true}
}
func (s *Server) migrationPlacementObservations(ctx context.Context, owner string, position map[string]uint64, observed []evaluator.Observation) []evaluator.Observation {
	out := []evaluator.Observation{}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if !s.coordinatorEnabled() || !s.migrationOwnerAuthorized(owner) || ctx.Err() != nil {
		return out
	}
	if _, e := s.migrationProfileGuard(owner); e != nil {
		return out
	}
	settings, e := handoffpolicy.Load(s.store, owner)
	if e != nil || !settings.Source || !settings.Automatic {
		return out
	}
	local := s.hardwareObservation()
	if local == nil || !local.Fresh(time.Now()) {
		return out
	}
	claims, e := s.sessionCoord.service.ManagedExecutions(owner)
	if e != nil || len(claims) == 0 {
		return out
	}
	plans, e := s.sessionCoord.service.MigrationPlans(owner)
	if e != nil {
		return out
	}
	visible := map[string]bool{}
	for _, o := range observed {
		if o.Kind == "codex" && o.CanSteer {
			visible[o.ID] = true
		}
	}
	// Rotate within this review's visible eligible claims. Independent rotations
	// over every host claim and a small session window could otherwise take days
	// to intersect on a busy server.
	available := claims[:0]
	for _, claim := range claims {
		if claim.SupervisorID == "" || !visible["codex:"+claim.Thread] {
			continue
		}
		retained := false
		for _, plan := range plans {
			retained = retained || plan.Proposal.Spec.NativeSession == claim.Thread && plan.Proposal.Spec.NativeIncarnation == claim.NativeInstance
		}
		if !retained {
			available = append(available, claim)
		}
	}
	claims = available
	for scanned := 0; scanned < min(2, len(claims)) && ctx.Err() == nil; scanned++ {
		claim := claims[observationIndex(position, "migration-source", len(claims))]
		source, ok, e := s.coordinatorNativeReference(ctx, owner, "codex:"+claim.Thread)
		if e != nil || !ok || !source.task.Goal || source.task.CompletedGoal || !source.task.canSteerWork() || source.spec.NativeIncarnation != claim.NativeInstance || source.spec.ScopeKind != "" || source.assert == nil {
			continue
		}
		validation, e := settings.ForScope(source.spec.NativeRevision)
		if e != nil || source.assert() != nil || s.preflightMigrationWorkspace(ctx, owner, source) != nil {
			continue
		}
		candidates := s.migrationPeerCandidates(owner, source, settings, *local)
		if len(candidates) == 0 {
			continue
		}
		candidate := candidates[observationIndex(position, "migration-peer:"+claim.Thread, len(candidates))]
		observation := migrationPlacementObservation(source, settings, validation.Digest(), *local, candidate)
		if observation.ID != "" {
			out = append(out, observation)
		}
	}
	return out
}
func (s *Server) migrateObservedWork(ctx context.Context, owner string, o evaluator.Observation, request string, current func() error) (string, error) {
	var binding migrationPlacementBinding
	if o.Kind != "migration-placement" || o.Intervention != "migrate_work" || json.Unmarshal([]byte(o.Binding), &binding) != nil || o.ID != "migration-placement:"+evaluatorDigest(o.Binding) || binding.Route.Owner != owner || current == nil || current() != nil {
		return "", evaluatorRefused("Migration is not bound to this current owner review.")
	}
	settings, e := handoffpolicy.Load(s.store, owner)
	if e != nil || !settings.Automatic || !settings.Source || settings.Revision != binding.Policy {
		return "", evaluatorRefused("Automatic migration permission changed.")
	}
	source, ok, e := s.coordinatorNativeReference(ctx, owner, "codex:"+binding.Session)
	if e != nil || !ok || migrationSpecDigest(source.spec) != binding.Scope || source.assert() != nil {
		return "", evaluatorRefused("The original native task scope or incarnation changed.")
	}
	validation, e := settings.ForScope(source.spec.NativeRevision)
	if e != nil || validation.Digest() != binding.Validation {
		return "", evaluatorRefused("The pinned result validation policy changed.")
	}
	local := s.hardwareObservation()
	if local == nil {
		return "", evaluatorRefused("Fresh source hardware is unavailable.")
	}
	found := false
	for _, candidate := range s.migrationPeerCandidates(owner, source, settings, *local) {
		b := candidate.binding
		if b.PeerKey == binding.PeerKey && b.PeerGeneration == binding.PeerGeneration && b.Route == binding.Route {
			found = true
			break
		}
	}
	if !found || current() != nil {
		return "", evaluatorRefused("The measured opportunity or authenticated peer scope changed.")
	}
	// Persist only the proposal here. Separate migration maintenance preflights the
	// receiver and drives native stop/transfer; no network transfer holds the
	// evaluator's mode-effect lock or model call slot.
	plan, e := s.proposeManagedMigration(ctx, owner, "codex:"+binding.Session, binding.Route.Peer, request, true, func(fresh coordinatorNativeSource, policy handoffpolicy.View) error {
		if current() != nil || policy.Revision != binding.Policy || migrationSpecDigest(fresh.spec) != binding.Scope {
			return plane.ErrUnauthorized
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("Original-task migration %s retained for task %s; receiver preflight is pending. No source pause, stop, custody transfer or completion is established by this proposal.", plan.Proposal.ID, plan.Proposal.Task), nil
}

// A configured receiver can publish read-only hardware even before it has a
// worker. This is scoped to an explicit owner/project authority pin, reciprocal
// handoff grant and local receiver setup; it is not readiness or spare capacity.
func (s *Server) migrationReceiverConfigured(node, owner, project string, grant serverGrant) bool {
	if !grant.CoordinationHandoff || !plane.ValidSenderScope(grant.SourceNode, grant.SourceOwner) {
		return false
	}
	if _, e := s.migrationProfileGuard(owner); e != nil {
		return false
	}
	profile, _, e := s.codexRuntimeProfile(owner)
	if e != nil || profile.Version != 3 {
		return false
	}
	route, e := s.migrationIncomingRoute(owner, grant)
	if e != nil {
		return false
	}
	policy, e := handoffpolicy.Load(s.store, owner)
	if e != nil || !policy.Allows(route.Peer, true) || policy.Worker == nil {
		return false
	}
	inventory, e := s.sessionCoord.service.TaskInventory(node, owner, project, "", 1)
	if e != nil {
		return false
	}
	for _, pin := range inventory.Authorities {
		if pin.Owner == owner && pin.Project == project && pin.Node == grant.SourceNode {
			return true
		}
	}
	return false
}
