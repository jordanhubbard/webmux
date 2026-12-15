package coordination

import (
	"errors"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	bolt "go.etcd.io/bbolt"
)

func TestManagedIdleReplacementKeepsExactPredecessorAcrossRestart(t *testing.T) {
	home := t.TempDir()
	s := New(home)
	old := managedFixture()
	old.SupervisorID, old.SupervisorDirectory = strings.Repeat("1", 32), "/private/original"
	if err := s.RegisterManagedExecution(old); err != nil {
		t.Fatal(err)
	}
	verifiedProject := strings.Repeat("e", 64)
	taskID, taskRevision := "goal:123", strings.Repeat("7", 64)
	db, err := s.openDatabase()
	if err != nil {
		t.Fatal(err)
	}
	node := strings.Repeat("f", 32)
	original := Ref{Node: node, Owner: old.Owner, Session: "codex:" + old.Thread, Incarnation: old.NativeInstance[:32]}
	task := CoordinatorTask{Owner: old.Owner, Project: verifiedProject, Authority: node, Custodian: original, Spec: TaskSpec{
		Original: original, ExecutionHost: node, Runtime: "codex", Transport: "native-codex", NativeSession: old.Thread,
		NativeIncarnation: old.NativeInstance, NativeTask: taskID, NativeRevision: taskRevision,
	}}
	save := func() {
		t.Helper()
		if err := db.Update(func(tx *bolt.Tx) error {
			meta, err := tx.CreateBucketIfNotExists([]byte("meta"))
			if err != nil {
				return err
			}
			if err := meta.Put([]byte("node"), []byte(node)); err != nil {
				return err
			}
			tasks, err := tx.CreateBucketIfNotExists([]byte("tasks"))
			if err != nil {
				return err
			}
			return put(tasks, "task", task)
		}); err != nil {
			t.Fatal(err)
		}
	}
	task.Lease = &SteeringLease{ID: "retained"}
	save()
	if err := s.IdleManagedReplacementAllowed(old, verifiedProject); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("replacement admitted a task with retained input authority", err)
	}
	task.Lease = nil
	save()
	if err := s.IdleManagedReplacementAllowed(old, ""); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("unscoped replacement accepted an observational task without repository proof", err)
	}
	if err := s.IdleManagedReplacementAllowed(old, strings.Repeat("f", 64)); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("unscoped replacement accepted a different repository", err)
	}
	task.Authority = strings.Repeat("a", 32)
	save()
	if err := s.IdleManagedReplacementAllowed(old, verifiedProject); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("matching repository proof admitted a different execution authority", err)
	}
	task.Authority = node
	save()
	if err := s.IdleManagedReplacementAllowed(old, verifiedProject); err != nil {
		t.Fatal("matching repository proof did not admit the unscoped replacement", err)
	}
	next := old
	next.Domain.Boot = "new-boot"
	next.Socket = "/private/replacement/native.sock"
	next.SupervisorID, next.SupervisorDirectory = strings.Repeat("2", 32), "/private/replacement"
	next.NativeInstance = strings.Repeat("9", 64)
	foreign := next
	foreign.Owner = "foreign"
	if err := s.ReplaceIdleManagedExecution(old, foreign, verifiedProject, taskID, taskRevision, workersupervisor.WorkerExit{}); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("replacement accepted a foreign owner")
	}
	sameBoot := next
	sameBoot.Domain.Boot = old.Domain.Boot
	if err := s.ReplaceIdleManagedExecution(old, sameBoot, verifiedProject, taskID, taskRevision, workersupervisor.WorkerExit{}); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("replacement accepted the old worker's boot")
	}
	if err := s.ReplaceIdleManagedExecution(old, next, verifiedProject, "different-goal", taskRevision, workersupervisor.WorkerExit{}); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("replacement authorized a different goal", err)
	}
	if err := s.ReplaceIdleManagedExecution(old, next, verifiedProject, taskID, taskRevision, workersupervisor.WorkerExit{}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceIdleManagedExecution(old, next, verifiedProject, taskID, taskRevision, workersupervisor.WorkerExit{}); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("replacement accepted a stale original")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = New(home)
	defer s.Close()
	rows, err := s.ManagedExecutions(old.Owner)
	if err != nil || len(rows) != 1 || rows[0] != next {
		t.Fatal("replacement ownership was not retained", rows, err)
	}
	before, err := s.ManagedReviewPredecessors(next)
	if err != nil || len(before) != 1 || before[0] != old {
		t.Fatal("exact predecessor was not retained", err)
	}
	third := next
	third.Domain.Boot = "third-boot"
	third.Socket = "/private/third/native.sock"
	third.SupervisorID, third.SupervisorDirectory = strings.Repeat("3", 32), "/private/third"
	third.NativeInstance = strings.Repeat("8", 64)
	if err := s.ReplaceIdleManagedExecution(next, third, verifiedProject, taskID, taskRevision, workersupervisor.WorkerExit{}); err != nil {
		t.Fatal(err)
	}
	history, err := s.ManagedReviewPredecessors(third)
	if err != nil || len(history) != 2 || history[0] != next || history[1] != old {
		t.Fatal("repeated recovery lost the original viewer's binding", history, err)
	}
	if err := s.ManagedExecutionWritable(old); !errors.Is(err, ErrManagedExecutionConflict) {
		t.Fatal("replaced worker retained execution authority")
	}
}
