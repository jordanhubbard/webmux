//go:build linux

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
	"github.com/jordanhubbard/webmux/server/internal/handoffsource"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

func (s *Server) proposeManagedMigration(ctx context.Context, owner, session, peerID, request string, automatic bool, checks ...migrationProposalGuard) (plane.MigrationPlan, error) {
	var empty plane.MigrationPlan
	if !s.migrationOwnerAuthorized(owner) || !s.coordinatorEnabled() {
		return empty, plane.ErrUnauthorized
	}
	settings, err := handoffpolicy.Load(s.store, owner)
	if err != nil || !settings.Allows(peerID, false) || automatic && !settings.Automatic {
		return empty, handoffpolicy.ErrDenied
	}
	source, ok, err := s.coordinatorNativeReference(ctx, owner, session)
	if err != nil || !ok || source.spec.Runtime != "codex" || source.spec.ScopeKind != "" || !source.task.Goal || source.task.CompletedGoal {
		return empty, errCodexUnavailable
	}
	if err = s.preflightMigrationWorkspace(ctx, owner, source); err != nil {
		return empty, err
	}
	validation, err := settings.ForScope(source.spec.NativeRevision)
	if err != nil {
		return empty, err
	}
	directory, err := s.serverDirectory()
	if err != nil {
		return empty, err
	}
	var route plane.HandoffSourceRoute
	for _, peer := range directory.Servers {
		if peer.ID == peerID && validNodePin(peer.Identity) {
			route = plane.HandoffSourceRoute{Peer: peer.ID, Node: peer.Identity.NodeID, Owner: peer.Identity.Owner, TLSKey: peer.Identity.TLSKey}
		}
	}
	if _, _, ok := s.handoffSourceConnection(owner, route); !ok {
		return empty, errPeerHandoffScope
	}
	for _, check := range checks {
		if check == nil || check(source, settings) != nil {
			return empty, plane.ErrUnauthorized
		}
	}
	original := source.assert
	source.assert = func() error {
		if original() != nil || ctx.Err() != nil {
			return plane.ErrUnauthorized
		}
		fresh, err := handoffpolicy.Load(s.store, owner)
		if err != nil || fresh.Revision != settings.Revision {
			return handoffpolicy.ErrDenied
		}
		for _, check := range checks {
			if check(source, settings) != nil {
				return plane.ErrUnauthorized
			}
		}
		return s.eligibleMigrationSource(owner, source)
	}
	registered, err := s.registerNativeCoordinatorTask(owner, "migration-register-"+evaluatorDigest(request), "", source)
	if err != nil {
		return empty, err
	}
	if source.assert() != nil {
		return empty, plane.ErrUnauthorized
	}
	return s.sessionCoord.service.ProposeNativeMigration(source.node, owner, registered.Task.ID, source.input, route, validation.Digest(), automatic, request)
}

// ownedMigrationSource reattaches only an original retained private native peer.
// A shared daemon, arbitrary PID, SSH terminal or missing supervisor is refused.
func (s *Server) ownedMigrationSource(ctx context.Context, owner string, p plane.MigrationProposal, assert func() error) (*native.ManagedWorker, *native.AuthorizedCatalog, native.TaskSnapshot, error) {
	var empty native.TaskSnapshot
	profile, key, err := s.codexRuntimeProfile(owner)
	if err != nil || profile.Version < 2 || !profile.ManagedExecutions || profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) || assert == nil {
		return nil, nil, empty, errCodexUnavailable
	}
	claims, err := s.sessionCoord.service.ManagedExecutions(owner)
	if err != nil {
		return nil, nil, empty, err
	}
	var claim plane.ManagedExecution
	for _, c := range claims {
		if c.Thread == p.Spec.NativeSession && c.NativeInstance == p.Spec.NativeIncarnation {
			claim = c
			break
		}
	}
	if claim.SupervisorID == "" {
		return nil, nil, empty, plane.ErrManagedExecutionConflict
	}
	worker, err := native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome, Supervisor: workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory}})
	if err != nil {
		if worker != nil {
			worker.Close()
		}
		return nil, nil, empty, err
	}
	fail := func(err error) (*native.ManagedWorker, *native.AuthorizedCatalog, native.TaskSnapshot, error) {
		worker.Close()
		return nil, nil, empty, err
	}
	current := func() error {
		_, fresh, err := s.codexRuntimeProfile(owner)
		if err != nil || fresh != key || assert() != nil {
			return plane.ErrUnauthorized
		}
		return worker.Check()
	}
	reservations := []native.ReservationSource{}
	for _, r := range profile.Reservations {
		reservations = append(reservations, native.ReservationSource{Path: r.Path, ApplicationID: r.ApplicationID, Contract: r.Contract})
	}
	catalog, snapshot, err := worker.CatalogForThread(ctx, native.Enrollment{WebMuxOwner: owner, NativeUID: *profile.NativeUID, Reservations: reservations}, native.Thread{ID: claim.Thread, CreatedAt: claim.ThreadCreated, Cwd: claim.Directory}, current)
	if err != nil {
		return fail(err)
	}
	if snapshot.NativeInstance != p.Spec.NativeIncarnation || snapshot.TaskID != p.Spec.NativeTask || snapshot.Revision != p.Spec.NativeRevision || snapshot.Goal == nil || snapshot.Goal.Status == "complete" {
		return fail(plane.ErrTaskConflict)
	}
	if _, err := worker.InteractiveArguments(ctx); err != nil {
		return fail(err)
	} // Unfenced supervisor input control is required before a new handoff.
	return worker, catalog, snapshot, nil
}
func (s *Server) advanceSourceMigration(ctx context.Context, owner, id string) (result plane.CoordinatorTask, resultErr error) {
	var empty plane.CoordinatorTask
	plan, err := s.sessionCoord.service.MigrationPlan(owner, id)
	if err != nil {
		return empty, err
	}
	defer func() { s.rememberMigrationDiagnostic(owner, id, resultErr) }()
	gate := s.migrationPlanGate(owner, id)
	if !gate.TryLock() {
		return empty, plane.ErrTaskBusy
	}
	defer gate.Unlock()
	p := plan.Proposal
	current, err := s.migrationGuard(ctx, owner, plan)
	if err != nil {
		return empty, err
	}
	task, err := s.sessionCoord.service.MigrationTask(p.Source.Node, owner, p.ID)
	if err != nil {
		return task, err
	}
	if task.Handoff == nil {
		// Known receiver configuration and original task authority are checked
		// before a native pause or source capture can occur.
		ready, err := s.requestMigrationIntake(ctx, owner, p, "preflight", current)
		if err != nil || ready.State != "receiver-configured" {
			if err == nil {
				err = plane.ErrTaskConflict
			}
			return task, err
		}
		worker, catalog, snapshot, err := s.ownedMigrationSource(ctx, owner, p, current)
		if err != nil {
			return task, err
		}
		defer worker.Close()
		if err := checkpoint.PreflightWorkspace(ctx, snapshot.Thread.Cwd, checkpoint.Limits{}); err != nil {
			return task, err
		}
		project, err := plane.InspectRepository(ctx, snapshot.Thread.Cwd)
		if err != nil || project == nil || project.ID != p.Project {
			return task, plane.ErrRepository
		}
		subject := plane.NativeTaskInput{MemberInput: plane.MemberInput{Ref: p.Source, Active: true, ExecutionHost: p.Source.Node, Transport: "native-codex", Project: project}, Runtime: "codex", NativeSession: p.Spec.NativeSession, NativeTask: p.Spec.NativeTask, NativeRevision: p.Spec.NativeRevision, NativeIncarnation: p.Spec.NativeIncarnation}
		task, err = s.sessionCoord.service.MigrationTask(p.Source.Node, owner, p.ID)
		if err != nil || task.Handoff != nil {
			return task, plane.ErrTaskConflict
		}
		holder := plane.SteeringHolder{Node: p.Source.Node, Instance: "migration:" + p.ID}
		lease := plane.TaskCommand{ID: fmt.Sprintf("migration-lease-%s-%d", p.ID, task.Revision), Action: "acquire", Project: p.Project, Task: p.Task, Revision: task.Revision, Holder: holder, Seconds: 120}
		if task.Lease != nil && task.Lease.Holder == holder && time.Now().Before(task.Lease.Expires) {
			lease.Action = "renew"
			lease.Lease = task.Lease.ID
			lease.Fence = task.Lease.Fence
		}
		if current() != nil {
			return task, plane.ErrUnauthorized
		}
		acquired, err := s.sessionCoord.service.ExecuteNativeTask(p.Source.Node, owner, subject, lease)
		if err != nil {
			return task, err
		}
		command := plane.TaskCommand{ID: "migration-begin-" + p.ID, Action: "handoff", Project: p.Project, Task: p.Task, Revision: acquired.Task.Revision, Holder: holder, Lease: acquired.Task.Lease.ID, Fence: acquired.Task.Fence}
		result, err := (handoffsource.Source{DestinationRoute: p.Route, AcceptancePolicy: p.Policy, Ledger: s.sessionCoord.service, Node: p.Source.Node, Owner: owner, Worker: worker, Catalog: catalog, Thread: snapshot.Thread, Assert: current}).CaptureAndStop(ctx, command, p.ID, p.Destination)
		if result.Task.Task.Handoff != nil {
			_ = s.sessions.RetireManagedAttachments(owner, p.Spec.NativeSession)
		}
		return result.Task.Task, err
	}
	if err := s.sessions.RetireManagedAttachments(owner, p.Spec.NativeSession); err != nil {
		return task, err
	}
	switch task.Handoff.State {
	case "checkpoint-pending", "stop-pending":
		result, err := handoffsource.Reconcile(ctx, s.sessionCoord.service, p.Source.Node, owner, p.Task, current)
		return result.Task.Task, err
	case "complete":
		if !plan.ReceiverClosed {
			reply, err := s.requestMigrationIntake(ctx, owner, p, "advance", current)
			if err != nil {
				return task, err
			}
			if reply.State == "closed" {
				err = s.sessionCoord.service.RecordMigrationReceiverClosed(p.Source.Node, owner, p.ID)
				return task, err
			}
		}
		return task, nil
	}
	if task.Handoff.State == "result-ready" {
		store, run, err := s.migrationResultPaths(owner, p.ID)
		if err != nil {
			return task, err
		}
		accepted, err := s.acceptManagedHandoffResult(ctx, owner, p.Task, store, run, current)
		if err == nil {
			if reply, e := s.requestMigrationIntake(ctx, owner, p, "advance", current); e == nil && reply.State == "closed" {
				_ = s.sessionCoord.service.RecordMigrationReceiverClosed(p.Source.Node, owner, p.ID)
			}
		}
		return accepted, err
	}
	remote, err := s.requestMigrationIntake(ctx, owner, p, "advance", current)
	if err != nil {
		var status migrationPeerStatusError
		if errors.As(err, &status) && status.status == 403 && (task.Handoff.State == "destination-running" || task.Handoff.State == "destination-start-pending") {
			store, run, pathErr := s.migrationResultPaths(owner, p.ID)
			if pathErr != nil {
				return task, pathErr
			}
			accepted, acceptErr := s.acceptManagedHandoffResult(ctx, owner, p.Task, store, run, current)
			if acceptErr == nil {
				return accepted, nil
			}
		}
		return task, err
	}
	if current() != nil {
		return task, plane.ErrUnauthorized
	}
	task, err = s.sessionCoord.service.MigrationTask(p.Source.Node, owner, p.ID)
	if err != nil {
		return task, err
	}
	if remote.State == "result-sealed" || remote.State == "closed" || task.Handoff.State == "result-ready" {
		store, run, err := s.migrationResultPaths(owner, p.ID)
		if err != nil {
			return task, err
		}
		task, err = s.acceptManagedHandoffResult(ctx, owner, p.Task, store, run, current)
		if err != nil {
			return task, err
		}
		// Best-effort acknowledgement is read-only with respect to native work.
		// Its loss cannot reopen this already accepted original task.
		if reply, e := s.requestMigrationIntake(ctx, owner, p, "advance", current); e == nil && reply.State == "closed" {
			_ = s.sessionCoord.service.RecordMigrationReceiverClosed(p.Source.Node, owner, p.ID)
		}
	}
	return task, nil
}

func (s *Server) migrationProfileGuard(owner string) (func() error, error) {
	profile, key, err := s.codexRuntimeProfile(owner)
	if err != nil || profile.Version < 2 || !profile.ManagedExecutions || profile.NativeUID == nil || *profile.NativeUID != uint32(os.Geteuid()) {
		return nil, errCodexUnavailable
	}
	return func() error {
		_, fresh, err := s.codexRuntimeProfile(owner)
		if err != nil || fresh != key {
			return errCodexUnavailable
		}
		return nil
	}, nil
}
