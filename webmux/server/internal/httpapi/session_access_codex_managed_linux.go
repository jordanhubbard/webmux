//go:build linux

package httpapi

import (
	"context"
	"os"
	"strings"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

// registerManagedCodex is called by the local launcher/controller only. No API
// handler can supply a process identity, socket, execution domain or native
// ownership proof. The persistent claim is installed before publishing routing.
// On a lost registration reply, the claim still prevents shared-daemon fallback.
func (s *Server) registerManagedCodex(ctx context.Context, owner string, worker *native.ManagedWorker, thread native.Thread, project string, coordination bool, assert func() error) (plane.ManagedExecution, error) {
	return s.registerManagedCodexWithCommit(ctx, owner, worker, thread, project, coordination, assert, nil)
}

// registerManagedCodexDestination is a controller-only enrollment. Native goal
// evidence is read from the qualified private peer, never decoded from HTTP.
// The journal and original-task alias are committed before routing is retained.
func (s *Server) registerManagedCodexDestination(ctx context.Context, owner string, worker *native.ManagedWorker, thread native.Thread, assert func() error, reservation plane.DestinationHandoff, continuation plane.HandoffContinuation) (plane.ManagedExecution, error) {
	reservation.Continuation = &continuation // Proposed readiness; only the atomic ledger commit retains it.
	return s.registerManagedCodexWithCommit(ctx, owner, worker, thread, "", false, assert, &reservation)
}
func (s *Server) registerManagedCodexWithCommit(ctx context.Context, owner string, worker *native.ManagedWorker, thread native.Thread, project string, coordination bool, assert func() error, destination *plane.DestinationHandoff) (plane.ManagedExecution, error) {
	var empty plane.ManagedExecution
	profile, key, err := s.codexRuntimeProfile(owner)
	if err != nil || profile.Version < 2 || !profile.ManagedExecutions || worker == nil || profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) || assert == nil {
		return empty, errCodexUnavailable
	}
	if destination != nil && (profile.Version != 3 || destination.Owner != owner || destination.Thread != thread.ID || destination.Continuation == nil) {
		return empty, errCodexUnavailable
	}
	guard := func() error {
		_, current, err := s.codexRuntimeProfile(owner)
		if err != nil || current != key || assert() != nil || worker.Check() != nil {
			return errCodexUnavailable
		}
		return nil
	}
	sources := make([]native.ReservationSource, 0, len(profile.Reservations))
	for _, source := range profile.Reservations {
		sources = append(sources, native.ReservationSource{Path: source.Path, ApplicationID: source.ApplicationID, Contract: source.Contract})
	}
	catalog, snapshot, err := worker.CatalogForThread(ctx, native.Enrollment{WebMuxOwner: owner, NativeUID: *profile.NativeUID, Reservations: sources}, thread, guard)
	if err != nil {
		return empty, err
	}
	peer, remote := worker.Peer(), worker.RemoteArguments()
	if len(remote) != 2 || !strings.HasPrefix(remote[1], "unix://") || guard() != nil {
		return empty, errCodexUnavailable
	}
	claim := plane.ManagedExecution{Owner: owner, Thread: thread.ID, ThreadCreated: thread.CreatedAt, NativeInstance: snapshot.NativeInstance, Socket: strings.TrimPrefix(remote[1], "unix://"), Directory: snapshot.Thread.Cwd, Project: project, Coordination: coordination, NativeHome: worker.NativeHome(), PID: peer.PID, StartTicks: peer.StartTicks, BinarySHA256: peer.BinarySHA256, Domain: peer.Domain}
	claim.SupervisorID, claim.SupervisorDirectory = worker.Supervision().ID, worker.Supervision().Directory
	if destination == nil {
		err = s.sessionCoord.service.RegisterManagedExecution(claim)
	} else {
		if !snapshot.CanResumeGoal() || plane.GoalResumeIntent(snapshot.GoalResumeIntent()).Digest() != destination.Continuation.Goal.Digest() {
			return empty, errCodexUnavailable
		}
		_, err = s.sessionCoord.service.RecordDestinationPrepared(destination.Node, owner, destination.ID, destination.Revision, claim, *destination.Continuation)
	}
	if err != nil {
		return empty, err
	}
	if guard() != nil {
		return claim, errCodexUnavailable
	}
	registry := &s.managedCodex
	registry.mu.Lock()
	defer registry.mu.Unlock()
	// Never invoke the caller's grant callback while holding this lock: normal
	// catalog refresh holds commonCodex.mu while checking registry liveness.
	if registry.closed {
		return claim, errCodexUnavailable
	}
	if registry.bindings == nil {
		registry.bindings = map[string]*codexManagedBinding{}
	}
	id := managedCodexKey(owner, thread.ID)
	if previous := registry.bindings[id]; previous != nil {
		if previous.claim != claim || previous.current() != nil {
			return claim, errCodexUnavailable
		}
		if previous.profile == key {
			return claim, nil
		}
		// A fresh enrollment may restore access after operator policy changes.
		// Replace only routing metadata for this same verified worker; do not
		// close the shared native connection behind an in-flight old view. Its
		// retained profile guard will reject the new binding at dispatch.
	}
	registry.bindings[id] = &codexManagedBinding{claim: claim, catalog: &codexCatalogAdapter{worker.NativeClient(), catalog}, current: worker.Check, release: worker.Close, profile: key}
	registry.notifyHintsLocked()
	return claim, nil
}

func (s *Server) restoreManagedCodex(ctx context.Context, claim plane.ManagedExecution, key string, assert func() error) (*codexManagedBinding, error) {
	profile, current, err := s.codexRuntimeProfile(claim.Owner)
	if err != nil || current != key || assert == nil || assert() != nil {
		return nil, errCodexUnavailable
	}
	worker, err := native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome, Supervisor: workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory}})
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*codexManagedBinding, error) { worker.Close(); return nil, err }
	sources := make([]native.ReservationSource, 0, len(profile.Reservations))
	for _, source := range profile.Reservations {
		sources = append(sources, native.ReservationSource{Path: source.Path, ApplicationID: source.ApplicationID, Contract: source.Contract})
	}
	guard := func() error {
		_, current, err := s.codexRuntimeProfile(claim.Owner)
		if err != nil || current != key || assert() != nil || worker.Check() != nil {
			return errCodexUnavailable
		}
		return nil
	}
	catalog, snapshot, err := worker.CatalogForThread(ctx, native.Enrollment{WebMuxOwner: claim.Owner, NativeUID: *profile.NativeUID, Reservations: sources}, native.Thread{ID: claim.Thread, Cwd: claim.Directory, CreatedAt: claim.ThreadCreated}, guard)
	if err != nil || snapshot.NativeInstance != claim.NativeInstance || guard() != nil {
		return fail(errCodexUnavailable)
	}
	// No RegisterManagedExecution call: this also works in terminal mode and
	// cannot change the retained claim. The reattached worker has no Domain stop
	// capability; its Observation must never substitute for the original witness.
	return &codexManagedBinding{claim: claim, catalog: &codexCatalogAdapter{worker.NativeClient(), catalog}, current: worker.Check, release: worker.Close, profile: key}, nil
}
