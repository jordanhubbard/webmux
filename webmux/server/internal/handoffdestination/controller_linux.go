//go:build linux

// Package handoffdestination connects receiver reservation, verified import,
// official-native continuation and original source-authority custody. No public
// HTTP/model request can supply a native ownership or source-stop assertion.
package handoffdestination

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

// Authority implementations authenticate the retained source route and obtain
// receiver evidence independently. These are internal calls, not proof bodies
// which may be decoded from an owner's or model's HTTP request.
type Authority interface {
	Ready(context.Context, plane.DestinationHandoff) (plane.CoordinatorTask, error)
	Authorize(context.Context, plane.DestinationHandoff) (plane.CoordinatorTask, error)
	Running(context.Context, plane.DestinationHandoff) (plane.CoordinatorTask, error)
}
type Controller struct {
	Ledger      *plane.Service
	Node, Owner string
	Enrollment  native.Enrollment
	Import      func(context.Context, plane.DestinationHandoff) (checkpoint.Imported, error)
	Source      Authority
	// Assert retains owner policy, native profile/privacy and coordinator epoch.
	Assert func() error
	// Authorize restricts an admitted record to the current owner peer policy.
	Authorize func(plane.DestinationHandoff) error
}
type Handle struct {
	Record     plane.DestinationHandoff
	Worker     *native.ManagedWorker
	Catalog    *native.AuthorizedCatalog
	Snapshot   native.TaskSnapshot
	Accounting checkpoint.Accounting
}

func (h *Handle) Close() error {
	if h != nil && h.Worker != nil {
		return h.Worker.Close()
	}
	return nil
}
func (c Controller) record(ctx context.Context, id string) (plane.DestinationHandoff, error) {
	if c.Ledger == nil || c.Assert == nil || c.Assert() != nil || ctx.Err() != nil || c.Enrollment.WebMuxOwner != c.Owner {
		return plane.DestinationHandoff{}, plane.ErrUnauthorized
	}
	r, err := c.Ledger.DestinationHandoff(c.Owner, id)
	if err != nil {
		return r, err
	}
	if c.Authorize != nil {
		if err := c.Authorize(r); err != nil {
			return plane.DestinationHandoff{}, err
		}
	}
	if r.Node != c.Node {
		return plane.DestinationHandoff{}, plane.ErrUnauthorized
	}
	return r, nil
}
func (c Controller) guard(ctx context.Context, r plane.DestinationHandoff) func() error {
	return func() error {
		fresh, err := c.record(ctx, r.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(fresh, r) {
			return plane.ErrTaskConflict
		}
		return nil
	}
}
func launch(r plane.DestinationHandoff, work string) native.ManagedLaunch {
	return native.ManagedLaunch{Binary: r.Launch.Binary, BinarySHA256: r.Launch.BinarySHA256, AccountHome: r.Launch.AccountHome, NativeHome: r.Launch.NativeHome, Directory: work, RuntimeBase: r.Launch.RuntimeBase}
}

// Prepare grants a single fresh attempt, importing before launch. Recovery uses
// only the exact retained supervisor and readback; missing/partial native state
// cannot authorize another launch, history installation or goal creation.
func (c Controller) Prepare(ctx context.Context, id string) (*Handle, error) {
	r, err := c.record(ctx, id)
	if err != nil {
		return nil, err
	}
	fresh := false
	if r.State == "reserved" {
		var once bool
		r, once, err = c.Ledger.BeginDestinationPreparation(c.Node, c.Owner, r.ID, r.Revision)
		if err != nil {
			return nil, err
		}
		fresh = once
	}
	if r.State != "prepare-pending" && r.State != "prepared" {
		return nil, workersupervisor.ErrRetained
	}
	guard := c.guard(ctx, r)
	if r.State == "prepare-pending" {
		if err := c.Ledger.CheckDestinationAdmission(c.Node, c.Owner, r.ID, r.Revision); err != nil {
			return nil, err
		}
		if c.Import == nil {
			return nil, plane.ErrUnauthorized
		}
		if _, err = c.Import(ctx, r); err != nil {
			return nil, err
		}
	}
	continuation, err := checkpoint.ReadContinuation(ctx, r.Launch.ImportStore, r.Checkpoint, checkpoint.Limits{}, guard)
	if err != nil {
		return nil, err
	}
	if remaining := continuation.Accounting.RemainingBudget(); remaining != nil && *remaining == 0 {
		return nil, native.ErrContinuationBudget
	}
	in := launch(r, continuation.Imported.Workspace)
	var worker *native.ManagedWorker
	if fresh {
		if err := c.Ledger.CheckDestinationAdmission(c.Node, c.Owner, r.ID, r.Revision); err != nil {
			return nil, err
		}
		worker, _, err = native.StartSupervisedManagedWorker(ctx, in, r.Launch.SupervisorDirectory)
	} else {
		worker, err = native.ReconnectSupervisedManagedWorker(ctx, in, r.Launch.SupervisorDirectory)
	}
	if err != nil {
		if worker != nil {
			worker.Close()
		}
		return nil, err
	}
	fail := func(e error) (*Handle, error) { worker.Close(); return nil, e }
	current := func() error {
		if guard() != nil {
			return plane.ErrUnauthorized
		}
		if fresh {
			if err := c.Ledger.CheckDestinationAdmission(c.Node, c.Owner, r.ID, r.Revision); err != nil {
				return err
			}
		}
		return worker.Check()
	}
	catalog, err := native.NewAuthorizedCatalog(worker.NativeClient(), c.Enrollment)
	if err != nil {
		return fail(err)
	}
	var observed native.CheckpointContinuationReceipt
	if fresh {
		observed, err = catalog.PrepareCheckpointContinuation(ctx, c.Owner, r.Launch.ImportStore, r.Checkpoint, current)
	} else {
		observed, err = catalog.CheckpointContinuationReadback(ctx, c.Owner, r.Launch.ImportStore, r.Checkpoint, current)
	}
	if err != nil || (observed.Outcome != "postcondition_observed" && observed.Outcome != "prepared") {
		if err == nil {
			err = workersupervisor.ErrRetained
		}
		return fail(err)
	}
	intent := plane.GoalResumeIntent(observed.Snapshot.GoalResumeIntent())
	raw, err := json.Marshal(observed.Accounting)
	if err != nil {
		return fail(err)
	}
	if err = retainAccounting(r.Launch.SupervisorDirectory, raw); err != nil {
		return fail(err)
	}
	sum := sha256.Sum256(raw)
	evidence := plane.HandoffContinuation{PriorTokens: observed.Accounting.PriorTokens, PriorSeconds: observed.Accounting.PriorSeconds, OriginalBudget: observed.Accounting.Original.Budget, Ref: plane.Ref{Node: c.Node, Owner: c.Owner, Session: "codex:" + r.Thread, Incarnation: observed.Snapshot.NativeInstance[:32]}, Domain: worker.Peer().Domain, Goal: intent, Generation: observed.Accounting.Generation, Accounting: hex.EncodeToString(sum[:])}
	args := worker.RemoteArguments()
	if len(args) != 2 || !strings.HasPrefix(args[1], "unix://") || current() != nil {
		return fail(plane.ErrUnauthorized)
	}
	peer, ticket := worker.Peer(), worker.Supervision()
	claim := plane.ManagedExecution{Owner: c.Owner, Thread: r.Thread, ThreadCreated: observed.Snapshot.Thread.CreatedAt, NativeInstance: observed.Snapshot.NativeInstance, Socket: strings.TrimPrefix(args[1], "unix://"), Directory: observed.Snapshot.Thread.Cwd, NativeHome: worker.NativeHome(), SupervisorID: ticket.ID, SupervisorDirectory: ticket.Directory, PID: peer.PID, StartTicks: peer.StartTicks, BinarySHA256: peer.BinarySHA256, Domain: peer.Domain}
	r, err = c.Ledger.RecordDestinationPrepared(c.Node, c.Owner, r.ID, r.Revision, claim, evidence)
	if err != nil {
		return fail(err)
	}
	return &Handle{Record: r, Worker: worker, Catalog: catalog, Snapshot: observed.Snapshot, Accounting: observed.Accounting}, nil
}

func (c Controller) attach(ctx context.Context, r plane.DestinationHandoff) (*Handle, error) {
	if r.Claim == nil || r.Continuation == nil {
		return nil, workersupervisor.ErrRetained
	}
	claim := r.Claim
	worker, err := native.ReattachManagedWorker(ctx, native.ManagedAttachment{Peer: native.ManagedPeer{PID: claim.PID, StartTicks: claim.StartTicks, BinarySHA256: claim.BinarySHA256, Domain: claim.Domain}, Socket: claim.Socket, NativeHome: claim.NativeHome, Supervisor: workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory}})
	if err != nil {
		if worker != nil {
			worker.Close()
		}
		return nil, err
	}
	guard := c.guard(ctx, r)
	current := func() error {
		if guard() != nil {
			return plane.ErrUnauthorized
		}
		return worker.Check()
	}
	catalog, snapshot, err := worker.CatalogForThread(ctx, c.Enrollment, native.Thread{ID: claim.Thread, CreatedAt: claim.ThreadCreated, Cwd: claim.Directory}, current)
	if err != nil || snapshot.NativeInstance != claim.NativeInstance {
		worker.Close()
		if err == nil {
			err = plane.ErrTaskConflict
		}
		return nil, err
	}
	accounting, err := readAccounting(r.Launch.SupervisorDirectory, r.Continuation.Accounting)
	if err != nil {
		worker.Close()
		return nil, err
	}
	return &Handle{Record: r, Worker: worker, Catalog: catalog, Snapshot: snapshot, Accounting: accounting}, nil
}

// Start writes the source custody permission to the receiver ledger BEFORE
// native activation. An existing pending start is read back, never sent again.
// A paused/missing/changed goal after an uncertain send remains retained.
func (c Controller) Start(ctx context.Context, id string) (*Handle, error) {
	r, err := c.record(ctx, id)
	if err != nil {
		return nil, err
	}
	if c.Source == nil || (r.State != "prepared" && r.State != "start-pending" && r.State != "active") {
		return nil, workersupervisor.ErrRetained
	}
	if r.State == "prepared" {
		if err := c.Ledger.CheckDestinationAdmission(c.Node, c.Owner, r.ID, r.Revision); err != nil {
			return nil, err
		}
	}
	handle, err := c.attach(ctx, r)
	if err != nil {
		return nil, err
	}
	fail := func(e error) (*Handle, error) { handle.Close(); return nil, e }
	if r.State == "prepared" {
		if !handle.Snapshot.CanResumeGoal() || plane.GoalResumeIntent(handle.Snapshot.GoalResumeIntent()).Digest() != r.Continuation.Goal.Digest() {
			return fail(plane.ErrTaskConflict)
		}
		if _, err = c.Source.Ready(ctx, r); err != nil {
			return fail(err)
		}
		if c.guard(ctx, r)() != nil {
			return fail(plane.ErrUnauthorized)
		}
		source, err := c.Source.Authorize(ctx, r)
		if err != nil {
			return fail(err)
		}
		if c.guard(ctx, r)() != nil {
			return fail(plane.ErrUnauthorized)
		}
		var once bool
		r, once, err = c.Ledger.RetainDestinationStart(c.Node, c.Owner, r.ID, r.Revision, source)
		if err != nil {
			return fail(err)
		}
		handle.Record = r
		if once {
			guard := c.guard(ctx, r)
			activated, e := handle.Catalog.ResumeGoal(ctx, c.Owner, handle.Snapshot, func() error {
				if guard() != nil {
					return plane.ErrUnauthorized
				}
				if err := c.Ledger.CheckDestinationAdmission(c.Node, c.Owner, r.ID, r.Revision); err != nil {
					return err
				}
				return handle.Worker.Check()
			})
			if e != nil {
				return fail(e)
			}
			if activated.Outcome != "acknowledged" && activated.Outcome != "postcondition_observed" {
				return fail(workersupervisor.ErrRetained)
			}
		}
	}
	guard := c.guard(ctx, r)
	confirmed, err := handle.Catalog.GoalResumeReadback(ctx, c.Owner, handle.Snapshot.Thread, native.GoalResumeIntent(r.Continuation.Goal), func() error {
		if guard() != nil {
			return plane.ErrUnauthorized
		}
		return handle.Worker.Check()
	})
	if err != nil || confirmed.Outcome != "postcondition_observed" {
		if err == nil {
			err = workersupervisor.ErrRetained
		}
		return fail(err)
	}
	source, err := c.Source.Running(ctx, r)
	if err != nil {
		return fail(err)
	}
	if guard() != nil {
		return fail(plane.ErrUnauthorized)
	}
	r, err = c.Ledger.ObserveDestinationAuthority(c.Node, c.Owner, r.ID, r.Revision, source)
	if err != nil {
		return fail(err)
	}
	handle.Record = r
	return handle, nil
}

// Observe obtains fresh private-peer evidence without importing, launching,
// preparing history, activating a goal or changing the receiver journal.
func (c Controller) Observe(ctx context.Context, id string) (*Handle, error) {
	r, err := c.record(ctx, id)
	if err != nil {
		return nil, err
	}
	if r.State != "prepared" && r.State != "start-pending" && r.State != "active" {
		return nil, workersupervisor.ErrRetained
	}
	return c.attach(ctx, r)
}
