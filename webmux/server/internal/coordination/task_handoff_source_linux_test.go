//go:build linux

package coordination

import (
	"context"
	"errors"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	bolt "go.etcd.io/bbolt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type sourceSupervisorFixture struct {
	state           workersupervisor.State
	stops           int
	lost, uncertain bool
}

func (f *sourceSupervisorFixture) State(context.Context) (workersupervisor.State, error) {
	return f.state, nil
}
func (f *sourceSupervisorFixture) Stop(_ context.Context, b workersupervisor.Binding, checkpoint, accounting string) (workersupervisor.State, error) {
	f.stops++
	if f.state.Binding == nil || *f.state.Binding != b || f.state.Checkpoint != checkpoint || f.state.Accounting != accounting {
		return workersupervisor.State{}, ErrTaskConflict
	}
	if f.uncertain {
		f.state.Phase = "stop-uncertain"
		f.state.Receipt = nil
		return workersupervisor.State{}, workersupervisor.ErrRetained
	}
	f.state.Phase = "stopped"
	if f.lost {
		return workersupervisor.State{}, workersupervisor.ErrRetained
	}
	return f.state, nil
}
func handoffSourceFixture(t *testing.T) (*harness, CoordinatorTask, ManagedExecution, *sourceSupervisorFixture) {
	t.Helper()
	h, proof, task := nativeRestartFixture(t)
	proof.NativeRevision = strings.Repeat("a", 64)
	task.Spec.NativeRevision = proof.NativeRevision
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Update(func(tx *bolt.Tx) error { return put(bucket(tx, "tasks"), task.ID, task) }); err != nil {
		t.Fatal(err)
	}
	in := handoffInput(task)
	m := managedFixture()
	m.Thread = proof.NativeSession
	m.NativeInstance = proof.NativeIncarnation
	m.Domain = in.Domain
	m.SupervisorID = strings.Repeat("e", 32)
	m.SupervisorDirectory = filepath.Join(h.home, "supervisor")
	if err = h.s.RegisterManagedExecution(m); err != nil {
		t.Fatal(err)
	}
	begun, err := h.s.BeginNativeHandoff(testNode, "owner", proof, in)
	if err != nil {
		t.Fatal(err)
	}
	task = begun.Task
	binding := workersupervisor.Binding{Handoff: task.Handoff.ID, Task: task.ID, Scope: task.Spec.NativeRevision, NativeInstance: task.Spec.NativeIncarnation, Fence: task.Fence}
	f := &sourceSupervisorFixture{state: workersupervisor.State{Contract: workersupervisor.Contract, ID: m.SupervisorID, Phase: "sealed", Domain: m.Domain, Binding: &binding, Checkpoint: strings.Repeat("1", 64), Accounting: strings.Repeat("2", 64), Receipt: &executiondomain.StopReceipt{Source: m.Domain, Frozen: true, VerifiedAt: h.now, Verification: "pinned-cgroup-empty-after-manager-stop"}}}
	return h, task, m, f
}
func TestManagedHandoffReconcilesSupervisorLostStopReplyAcrossLedgerRestart(t *testing.T) {
	h, original, m, f := handoffSourceFixture(t)
	f.lost = true
	result, err := h.s.reconcileManagedHandoffSource(context.Background(), testNode, "owner", original.ID, m, f)
	if err != nil || result.Status != "source-stopped" || result.Task.ID != original.ID || !reflect.DeepEqual(result.Task.Spec, original.Spec) || result.Task.Custodian != original.Custodian || f.stops != 1 {
		t.Fatal("lost reply did not reconcile original task", result, f.stops, err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	again, err := h.s.reconcileManagedHandoffSource(context.Background(), testNode, "owner", original.ID, m, f)
	if err != nil || !reflect.DeepEqual(again.Task, result.Task) || f.stops != 1 {
		t.Fatal("restart changed custody or replayed stop", again, f.stops, err)
	}
	if err = h.s.ManagedExecutionWritable(m); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("stop unfenced source", err)
	}
	rows, err := h.s.TaskInventory(testNode, "owner", original.Project, "", 100)
	if err != nil || len(rows.Tasks) != 1 {
		t.Fatal("handoff created new job", rows, err)
	}
}
func TestManagedHandoffSupervisorRejectsForeignOrUncertainEvidence(t *testing.T) {
	for _, kind := range []string{"owner", "supervisor", "task", "scope", "incarnation", "fence", "domain", "unsealed", "unknown-stop", "missing-receipt", "unfrozen-receipt", "changed-checkpoint"} {
		t.Run(kind, func(t *testing.T) {
			h, task, m, f := handoffSourceFixture(t)
			owner := "owner"
			switch kind {
			case "owner":
				owner = "other"
			case "supervisor":
				f.state.ID = strings.Repeat("f", 32)
			case "task":
				f.state.Binding.Task = strings.Repeat("f", 64)
			case "scope":
				f.state.Binding.Scope = strings.Repeat("f", 64)
			case "incarnation":
				f.state.Binding.NativeInstance = strings.Repeat("f", 64)
			case "fence":
				f.state.Binding.Fence++
			case "domain":
				f.state.Domain.Invocation = strings.Repeat("f", 32)
			case "unsealed":
				f.state.Phase = "frozen"
			case "unknown-stop":
				f.uncertain = true
			case "missing-receipt":
				f.state.Receipt = nil
			case "unfrozen-receipt":
				f.state.Receipt.Frozen = false
			case "changed-checkpoint":
				_, err := h.s.RecordHandoffCheckpoint(testNode, "owner", HandoffCheckpoint{Request: "different-retained-capsule", Task: task.ID, ID: task.Handoff.ID, Revision: task.Revision, Fence: task.Fence, Checkpoint: strings.Repeat("3", 64), GoalAccounting: f.state.Accounting})
				if err != nil {
					t.Fatal(err)
				}
			}
			_, err := h.s.reconcileManagedHandoffSource(context.Background(), testNode, owner, task.ID, m, f)
			if err == nil {
				t.Fatal("invalid evidence accepted", kind)
			}
			retained, _, err := h.s.ManagedHandoffSource(testNode, "owner", task.ID)
			if err != nil || retained.Handoff.Stop != nil || retained.Handoff.State == "source-stopped" || retained.Custodian != task.Custodian {
				t.Fatal("uncertainty lost custody", retained, err)
			}
			if kind == "unknown-stop" {
				_, _ = h.s.reconcileManagedHandoffSource(context.Background(), testNode, "owner", task.ID, m, f)
				if f.stops != 1 {
					t.Fatal("uncertain stop replayed", f.stops)
				}
			}
		})
	}
}
