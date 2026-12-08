//go:build linux

// Package handoffsource connects the original task ledger, official native
// adapter, capsule codec and independent execution supervisor. It has no public
// HTTP/model evidence-decoding entry point and never admits destination work.
package handoffsource

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

// Source is installed by the local managed-native adapter, not decoded from a
// request. Assert must retain fresh owner policy and the interactive-input fence
// throughout this operation. The caller also holds the coordinator mode gate.
// Losing permission or any uncertain effect retains the original task freeze.
type Source struct {
	Ledger      *plane.Service
	Node, Owner string
	Worker      *native.ManagedWorker
	Catalog     *native.AuthorizedCatalog
	Thread      native.Thread
	Assert      func() error
}

type Result struct {
	Task    plane.TaskResult
	Capsule checkpoint.Capsule
}

func (s Source) CaptureAndStop(ctx context.Context, command plane.TaskCommand, handoff string, destination plane.Ref) (Result, error) {
	var out Result
	if s.Ledger == nil || s.Worker == nil || s.Catalog == nil || s.Assert == nil || s.Assert() != nil || s.Worker.Check() != nil {
		return out, plane.ErrUnauthorized
	}
	before, err := s.Catalog.Task(ctx, s.Owner, s.Thread, s.Assert)
	if err != nil || before.Goal == nil || before.Kind != "goal" {
		return out, native.ErrTaskUnavailable
	}
	peer, ticket := s.Worker.Peer(), s.Worker.Supervision()
	claims, err := s.Ledger.ManagedExecutions(s.Owner)
	if err != nil {
		return out, err
	}
	var claim plane.ManagedExecution
	for _, c := range claims {
		if c.Thread == s.Thread.ID {
			claim = c
			break
		}
	}
	if ticket.ID == "" || claim.SupervisorID != ticket.ID || claim.SupervisorDirectory != ticket.Directory || claim.Domain != peer.Domain || claim.PID != peer.PID || claim.StartTicks != peer.StartTicks || claim.BinarySHA256 != peer.BinarySHA256 || claim.NativeInstance != before.NativeInstance || claim.ThreadCreated != s.Thread.CreatedAt || claim.Directory != before.Thread.Cwd || claim.NativeHome != s.Worker.NativeHome() {
		return out, plane.ErrManagedExecutionConflict
	}
	// The current codec requires self-contained .git metadata. Refuse a known
	// linked-worktree/symlink before pausing an otherwise healthy native job.
	git, err := os.Lstat(filepath.Join(claim.Directory, ".git"))
	if err != nil || !git.IsDir() {
		return out, checkpoint.ErrUnsupported
	}
	directory, err := os.Stat(claim.Directory)
	if err != nil {
		return out, err
	}
	project, err := plane.InspectRepository(ctx, claim.Directory)
	if err != nil || project == nil || project.Source != "verified-git" {
		return out, plane.ErrRepository
	}
	subject := plane.NativeTaskInput{MemberInput: plane.MemberInput{Ref: plane.Ref{Node: s.Node, Owner: s.Owner, Session: "codex:" + s.Thread.ID, Incarnation: before.NativeInstance[:32]}, Active: true, ExecutionHost: s.Node, Transport: "native-codex", Project: project}, Runtime: "codex", NativeSession: s.Thread.ID, NativeTask: before.TaskID, NativeRevision: before.Revision, NativeIncarnation: before.NativeInstance}
	if s.Assert() != nil || s.Worker.Check() != nil {
		return out, plane.ErrUnauthorized
	}
	begun, err := s.Ledger.BeginNativeHandoff(s.Node, s.Owner, subject, plane.HandoffBegin{Command: command, ID: handoff, Destination: destination, Domain: peer.Domain})
	out.Task = begun
	if err != nil {
		return out, err
	}
	if begun.Status != "checkpoint-once" {
		return Reconcile(ctx, s.Ledger, s.Node, s.Owner, begun.Task.ID, s.Assert)
	}
	expected := begun.Task
	guard := func() error {
		if s.Assert() != nil {
			return plane.ErrUnauthorized
		}
		current, c, e := s.Ledger.ManagedHandoffSource(s.Node, s.Owner, expected.ID)
		if e != nil || c != claim || current.Revision != expected.Revision || current.Fence != expected.Fence || current.Handoff == nil || current.Handoff.State != "checkpoint-pending" {
			return plane.ErrTaskConflict
		}
		return nil
	}
	paused, err := s.Catalog.PauseForCheckpoint(ctx, s.Owner, before, guard)
	if err != nil || paused.Outcome != "native_boundary_observed" {
		return out, workersupervisor.ErrRetained
	}
	client, err := workersupervisor.Open(ticket)
	if err != nil {
		return out, err
	}
	defer client.Close()
	binding := supervisorBinding(expected)
	if guard() != nil {
		return out, plane.ErrTaskConflict
	}
	frozen, err := client.Freeze(ctx, binding)
	if err != nil || frozen.Domain != claim.Domain || frozen.Binding == nil || *frozen.Binding != binding || frozen.Phase != "frozen" {
		return out, workersupervisor.ErrRetained
	}
	observer, err := executiondomain.ObserveFrozen(ctx, claim.Domain)
	if err != nil {
		return out, err
	}
	defer observer.Close()
	frozenGuard := func() error {
		if e := guard(); e != nil {
			return e
		}
		return observer.CheckFrozen()
	}
	rollout, err := selectedRollout(ctx, claim.NativeHome, claim.Thread)
	if err != nil {
		return out, err
	}
	goal := func(s native.TaskSnapshot) checkpoint.Goal {
		return checkpoint.Goal{Thread: s.ThreadID, Created: s.Goal.CreatedAt, Objective: s.Goal.Objective, Status: s.Goal.Status, Tokens: s.Goal.TokensUsed, Seconds: s.Goal.TimeUsedSeconds, Budget: s.Goal.TokenBudget}
	}
	capsule, err := checkpoint.Capture(ctx, filepath.Join(ticket.Directory, "capsules"), checkpoint.Source{Binding: checkpoint.Binding{Task: expected.ID, Owner: s.Owner, SourceNode: s.Node, Thread: claim.Thread, OriginalGoal: before.TaskID, CurrentGoal: paused.Snapshot.TaskID, NativeRevision: paused.Snapshot.Revision, NativeIncarnation: claim.NativeInstance, ScopeSHA256: expected.Spec.NativeRevision}, Accounting: checkpoint.Accounting{Original: goal(before), Current: goal(paused.Snapshot)}, Directory: claim.Directory, ExpectedDirectory: directory, NativeHome: claim.NativeHome, Rollout: rollout}, frozenGuard)
	if err != nil {
		return out, err
	}
	// Persist the complete transfer receipt before telling the supervisor to seal
	// or stop. A restarted controller can recover its exact capsule without
	// guessing from directory scans or treating a missing native process as proof.
	raw, err := json.Marshal(capsule.Receipt)
	if err != nil {
		return out, err
	}
	if err = writeReceipt(ticket.Directory, raw); err != nil {
		return out, err
	}
	if frozenGuard() != nil {
		return out, workersupervisor.ErrRetained
	}
	if _, err = client.Seal(ctx, binding, capsule.Receipt.SHA256, capsule.Receipt.AccountingSHA256); err != nil {
		return out, workersupervisor.ErrRetained
	}
	return Reconcile(ctx, s.Ledger, s.Node, s.Owner, expected.ID, s.Assert)
}

func supervisorBinding(task plane.CoordinatorTask) workersupervisor.Binding {
	return workersupervisor.Binding{Handoff: task.Handoff.ID, Task: task.ID, Scope: task.Spec.NativeRevision, NativeInstance: task.Spec.NativeIncarnation, Fence: task.Handoff.Fence}
}

// Reconcile may safely retry a capsule seal and read a retained stop receipt. It
// never repeats native pause/interrupt, captures a different source, creates a
// helper or starts/resumes any coding job. A pre-capsule crash stays retained.
func Reconcile(ctx context.Context, ledger *plane.Service, node, owner, id string, assert func() error) (Result, error) {
	var out Result
	if ledger == nil || assert == nil || assert() != nil {
		return out, plane.ErrUnauthorized
	}
	task, claim, err := ledger.ManagedHandoffSource(node, owner, id)
	if err != nil {
		return out, err
	}
	out.Task = plane.TaskResult{Status: "handoff-retained", Task: task}
	ticket := workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory}
	client, err := workersupervisor.Open(ticket)
	if err != nil {
		return out, err
	}
	defer client.Close()
	receipt, err := readReceipt(ticket.Directory)
	if err != nil || receipt.Contract != checkpoint.Contract || receipt.Binding.Task != task.ID || receipt.Binding.Owner != owner || receipt.Binding.SourceNode != node || receipt.Binding.Thread != claim.Thread || receipt.Binding.OriginalGoal != task.Spec.NativeTask || receipt.Binding.CurrentGoal != task.Spec.NativeTask || receipt.Binding.ScopeSHA256 != task.Spec.NativeRevision || receipt.Binding.NativeRevision != task.Spec.NativeRevision || receipt.Binding.NativeIncarnation != claim.NativeInstance {
		return out, workersupervisor.ErrRetained
	}
	state, err := client.State(ctx)
	if err != nil {
		return out, err
	}
	binding := supervisorBinding(task)
	if state.Binding == nil || *state.Binding != binding || state.Domain != claim.Domain {
		return out, plane.ErrTaskConflict
	}
	if assert() != nil {
		return out, plane.ErrUnauthorized
	}
	if state.Phase == "frozen" {
		state, err = client.Seal(ctx, binding, receipt.SHA256, receipt.AccountingSHA256)
		if err != nil {
			return out, err
		}
	}
	if state.Checkpoint != receipt.SHA256 || state.Accounting != receipt.AccountingSHA256 {
		return out, plane.ErrTaskConflict
	}
	out.Task, err = ledger.ReconcileManagedHandoffSource(ctx, node, owner, id)
	if err != nil {
		return out, err
	}
	out.Capsule = checkpoint.Capsule{Receipt: receipt, Path: filepath.Join(ticket.Directory, "capsules", receipt.SHA256+".tar")}
	return out, nil
}

func selectedRollout(ctx context.Context, home, thread string) (string, error) {
	var found string
	count := 0
	err := filepath.WalkDir(filepath.Join(home, "sessions"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		count++
		if count > 65536 {
			return checkpoint.ErrLimit
		}
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "rollout-") && strings.HasSuffix(entry.Name(), "-"+thread+".jsonl") {
			if found != "" {
				return checkpoint.ErrChanged
			}
			relative, e := filepath.Rel(home, path)
			if e != nil {
				return e
			}
			found = filepath.ToSlash(relative)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("selected native rollout unavailable")
	}
	return found, nil
}
