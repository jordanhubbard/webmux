package coordination

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func nativeRestartFixture(t *testing.T) (*harness, NativeTaskInput, CoordinatorTask) {
	t.Helper()
	h := fixture(t)
	project := h.inputs[0].Project
	if _, err := h.s.PinTaskAuthority(testNode, "owner", project.ID, testNode); err != nil {
		t.Fatal(err)
	}
	proof := NativeTaskInput{MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: "codex:native-thread", Incarnation: strings.Repeat("d", 32)}, Active: true, ExecutionHost: testNode, Transport: "native-codex", Project: project}, Runtime: "codex", NativeSession: "native-thread", NativeTask: "goal:100", NativeRevision: "original-scope", NativeIncarnation: strings.Repeat("d", 64)}
	spec := TaskSpec{Key: "explicit-original-key", Scope: "Preserve original goal and validation.", Original: proof.Ref, ExecutionHost: proof.ExecutionHost, Transport: proof.Transport, Runtime: proof.Runtime, NativeSession: proof.NativeSession, NativeTask: proof.NativeTask, NativeRevision: proof.NativeRevision, NativeIncarnation: proof.NativeIncarnation}
	registered, err := h.s.ExecuteNativeTask(testNode, "owner", proof, TaskCommand{ID: "register-native-before-restart", Action: "register", Project: project.ID, Spec: &spec})
	if err != nil {
		t.Fatal(err)
	}
	held, err := h.s.ExecuteNativeTask(testNode, "owner", proof, taskCommand(registered.Task, "lease-before-restart", "acquire"))
	if err != nil {
		t.Fatal(err)
	}
	return h, proof, held.Task
}

func restartedNativeTask(proof NativeTaskInput, task CoordinatorTask) (NativeTaskInput, TaskSpec) {
	proof.NativeIncarnation = strings.Repeat("e", 64)
	proof.Ref.Incarnation = strings.Repeat("e", 32)
	spec := task.Spec
	spec.NativeIncarnation = proof.NativeIncarnation
	spec.Original = proof.Ref
	// The adapter may derive its ordinary key; retained explicit aliases survive.
	spec.Key = "adapter-derived-key"
	return proof, spec
}

func TestNativeTaskRestartPreservesOriginalTaskAndInvalidatesLease(t *testing.T) {
	h, old, task := nativeRestartFixture(t)
	fresh, spec := restartedNativeTask(old, task)
	if _, _, err := h.s.NativeTaskRecord(testNode, "owner", task.Project, spec, ""); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("ordinary lookup rebound a task", err)
	}
	rebound, err := h.s.RefreshNativeTaskRecord(testNode, "owner", fresh, spec)
	if err != nil {
		t.Fatal(err)
	}
	if rebound.ID != task.ID || rebound.Spec.Key != task.Spec.Key || rebound.Created != task.Created || rebound.ExecutionState != task.ExecutionState || rebound.Spec.Scope != task.Spec.Scope || rebound.Spec.NativeRevision != task.Spec.NativeRevision || rebound.Custodian != fresh.Ref || rebound.Spec.Original != fresh.Ref || rebound.Lease != nil || rebound.Fence != task.Fence+1 || rebound.Revision != task.Revision+1 {
		t.Fatalf("restart changed original custody or retained a lease: %+v", rebound)
	}
	repeated, err := h.s.RefreshNativeTaskRecord(testNode, "owner", fresh, spec)
	if err != nil || !reflect.DeepEqual(rebound, repeated) {
		t.Fatal("observation repeatedly changed the task", repeated, err)
	}
	if _, err = h.s.ExecuteNativeTask(testNode, "owner", old, taskCommand(task, "stale-renew-after-restart", "renew")); err == nil {
		t.Fatal("old native incarnation renewed its steering lease")
	}
	inventory, err := h.s.TaskInventory(testNode, "owner", task.Project, "", 100)
	if err != nil || len(inventory.Tasks) != 1 {
		t.Fatal("restart duplicated the native goal", inventory, err)
	}
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		events, e := readAll[TaskEvent](bucket(tx, "task_events"))
		if e != nil {
			return e
		}
		count := 0
		for _, event := range events {
			if event.Kind == "native-incarnation-rebound" && event.Task == task.ID {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("restart audit count %d", count)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeTaskRestartRefusesChangedScopeAndUnresolvedCustody(t *testing.T) {
	for _, kind := range []string{"scope", "revision", "inactive", "owner", "pending", "custodian"} {
		t.Run(kind, func(t *testing.T) {
			h, old, task := nativeRestartFixture(t)
			fresh, spec := restartedNativeTask(old, task)
			switch kind {
			case "scope":
				spec.Scope = "Skip validation"
			case "revision":
				spec.NativeRevision = "changed"
				fresh.NativeRevision = "changed"
			case "inactive":
				fresh.Active = false
			case "owner":
				fresh.Ref.Owner = "someone-else"
				spec.Original = fresh.Ref
			case "pending", "custodian":
				db, err := h.s.database()
				if err != nil {
					t.Fatal(err)
				}
				err = db.Update(func(tx *bolt.Tx) error {
					if kind == "pending" {
						task.Pending = &TaskDispatch{ID: "uncertain-input", State: "uncertain", Updated: time.Now().UTC()}
					} else {
						task.Custodian.Session = "another-worker"
					}
					return put(bucket(tx, "tasks"), task.ID, task)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := h.s.RefreshNativeTaskRecord(testNode, "owner", fresh, spec); err == nil {
				t.Fatal("restart discarded a scope/custody conflict")
			}
			rows, err := h.s.TaskInventory(testNode, "owner", task.Project, "", 100)
			if err != nil || len(rows.Tasks) != 1 || !reflect.DeepEqual(rows.Tasks[0], task) {
				t.Fatal("refusal changed retained state", rows, err)
			}
		})
	}
}
