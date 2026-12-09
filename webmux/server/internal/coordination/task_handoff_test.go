package coordination

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	bolt "go.etcd.io/bbolt"
)

func handoffInput(task CoordinatorTask) HandoffBegin {
	unit := "webmux-work-" + strings.Repeat("c", 32) + ".service"
	return HandoffBegin{Command: taskCommand(task, "begin-running-job-handoff", "handoff"), ID: "running-job-handoff", Destination: Ref{Node: strings.Repeat("b", 32), Owner: task.Owner, Session: "codex:destination-thread", Incarnation: strings.Repeat("f", 32)}, Domain: executiondomain.Identity{Unit: unit, Invocation: strings.Repeat("c", 32), Boot: "source-boot", Group: "/user.slice/private/" + unit, Device: 34, Inode: 42}}
}

func TestHandoffFreezeSurvivesRestartLeaseExpiryAndNativeRebind(t *testing.T) {
	h, proof, original := nativeRestartFixture(t)
	in := handoffInput(original)
	begin, err := h.s.BeginNativeHandoff(testNode, "owner", proof, in)
	if err != nil || begin.Status != "checkpoint-once" {
		t.Fatal(begin, err)
	}
	frozen := begin.Task
	if frozen.ID != original.ID || !reflect.DeepEqual(frozen.Spec, original.Spec) || frozen.Custodian != original.Custodian || frozen.Lease != nil || frozen.Fence != original.Fence+1 {
		t.Fatal("handoff rewrote the original task", frozen)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.now = h.now.Add(24 * time.Hour)
	h.s.Now = func() time.Time { return h.now }
	again, err := h.s.BeginNativeHandoff(testNode, "owner", proof, in)
	if err != nil || again.Status != "handoff-retained" || !reflect.DeepEqual(again.Task, frozen) {
		t.Fatal("restart replayed checkpoint authority", again, err)
	}
	for _, action := range []string{"acquire", "renew"} {
		c := taskCommand(frozen, "reviewer-must-not-"+action, action)
		if action == "renew" {
			c = taskCommand(original, "reviewer-must-not-renew", action)
			c.Revision = frozen.Revision
		}
		if _, err := h.s.ExecuteNativeTask(testNode, "owner", proof, c); !errors.Is(err, ErrTaskBusy) {
			t.Fatal("handoff allowed ordinary native action", action, err)
		}
	}
	fresh, spec := restartedNativeTask(proof, frozen)
	if _, err := h.s.RefreshNativeTaskRecord(testNode, "owner", fresh, spec); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("native restart removed handoff freeze", err)
	}
	rows, err := h.s.TaskInventory(testNode, "owner", frozen.Project, "", 100)
	if err != nil || len(rows.Tasks) != 1 || !reflect.DeepEqual(rows.Tasks[0], frozen) {
		t.Fatal("observation changed frozen custody", rows, err)
	}
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		if string(bucket(tx, "meta").Get([]byte("task_schema"))) != "2" {
			t.Fatal("rollback could discard handoff freeze")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentHandoffsHaveOneCheckpointPermit(t *testing.T) {
	h, proof, original := nativeRestartFixture(t)
	var wg sync.WaitGroup
	results := make(chan TaskResult, 12)
	errorsCh := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			in := handoffInput(original)
			in.Command.ID = fmt.Sprintf("concurrent-handoff-%02d", i)
			in.ID = in.Command.ID
			result, err := h.s.BeginNativeHandoff(testNode, "owner", proof, in)
			if err != nil {
				errorsCh <- err
			} else {
				results <- result
			}
		}(i)
	}
	wg.Wait()
	close(results)
	close(errorsCh)
	if len(results) != 1 || len(errorsCh) != 11 {
		t.Fatal("multiple checkpoint permits", len(results), len(errorsCh))
	}
	for err := range errorsCh {
		if !errors.Is(err, ErrTaskConflict) {
			t.Fatal(err)
		}
	}
}

func TestHandoffCheckpointStopOrderingAndLostResponses(t *testing.T) {
	h, proof, original := nativeRestartFixture(t)
	begin, err := h.s.BeginNativeHandoff(testNode, "owner", proof, handoffInput(original))
	if err != nil {
		t.Fatal(err)
	}
	frozen := begin.Task
	cp := HandoffCheckpoint{Request: "seal-running-job-checkpoint", Task: frozen.ID, ID: frozen.Handoff.ID, Revision: frozen.Revision, Fence: frozen.Fence, Checkpoint: strings.Repeat("1", 64), GoalAccounting: strings.Repeat("2", 64)}
	stop := HandoffStop{Request: "verify-source-domain-stop", Task: frozen.ID, ID: frozen.Handoff.ID, Revision: frozen.Revision, Fence: frozen.Fence, Checkpoint: cp.Checkpoint, Receipt: executiondomain.StopReceipt{Source: frozen.Handoff.Domain, VerifiedAt: h.now, Verification: "pinned-cgroup-removed-after-manager-stop", Frozen: true}}
	if _, err = h.s.RecordHandoffStop(testNode, "owner", stop); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("source stop admitted before checkpoint", err)
	}
	checkpointed, err := h.s.RecordHandoffCheckpoint(testNode, "owner", cp)
	if err != nil || checkpointed.Status != "stop-once" {
		t.Fatal(checkpointed, err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	again, err := h.s.RecordHandoffCheckpoint(testNode, "owner", cp)
	if err != nil || again.Status != "handoff-retained" {
		t.Fatal("lost checkpoint response replayed stop permit", again, err)
	}
	changed := cp
	changed.Checkpoint = strings.Repeat("3", 64)
	if _, err = h.s.RecordHandoffCheckpoint(testNode, "owner", changed); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("request identity reused for another checkpoint", err)
	}
	stop.Revision = checkpointed.Task.Revision
	for _, kind := range []string{"domain", "checkpoint", "missing-proof", "future-proof", "foreign-owner", "wrong-fence", "unfrozen"} {
		bad := stop
		switch kind {
		case "unfrozen":
			bad.Receipt.Frozen = false
		case "domain":
			bad.Receipt.Source.Invocation = strings.Repeat("d", 32)
		case "checkpoint":
			bad.Checkpoint = strings.Repeat("3", 64)
		case "missing-proof":
			bad.Receipt.Verification = "native-terminal-list-empty"
		case "future-proof":
			bad.Receipt.VerifiedAt = h.now.Add(2 * time.Minute)
		case "wrong-fence":
			bad.Fence++
		}
		owner := "owner"
		if kind == "foreign-owner" {
			owner = "other"
		}
		if _, err = h.s.RecordHandoffStop(testNode, owner, bad); err == nil {
			t.Fatal("invalid stop proof admitted", kind)
		}
	}
	stopped, err := h.s.RecordHandoffStop(testNode, "owner", stop)
	if err != nil || stopped.Status != "source-stopped" || stopped.Task.Custodian != original.Custodian || !reflect.DeepEqual(stopped.Task.Spec, original.Spec) {
		t.Fatal("verified stop changed original custody/scope", stopped, err)
	}
	again, err = h.s.RecordHandoffStop(testNode, "owner", stop)
	if err != nil || again.Status != "handoff-retained" || !reflect.DeepEqual(again.Task, stopped.Task) {
		t.Fatal("stop response loss changed custody", again, err)
	}
}

func TestHandoffRefusesOutstandingNativeDispatch(t *testing.T) {
	h, proof, task := nativeRestartFixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		task.Pending = &TaskDispatch{ID: "unresolved-native-effect", State: "uncertain"}
		return put(bucket(tx, "tasks"), task.ID, task)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.BeginNativeHandoff(testNode, "owner", proof, handoffInput(task)); !errors.Is(err, ErrTaskBusy) {
		t.Fatal("handoff raced an unresolved native send", err)
	}
}

func TestHandoffRefusesActiveDelegatedWorkAndBlocksNewProposals(t *testing.T) {
	h, proof, task := nativeRestartFixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	child := WorkAssignment{ID: strings.Repeat("5", 64), Owner: task.Owner, Project: task.Project, Spec: WorkSpec{Parent: task.ID}, State: "peer-pending"}
	if err = db.Update(func(tx *bolt.Tx) error {
		if err := assignmentTables(tx); err != nil {
			return err
		}
		return put(bucket(tx, "work_assignments"), child.ID, child)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.BeginNativeHandoff(testNode, "owner", proof, handoffInput(task)); !errors.Is(err, ErrTaskBusy) {
		t.Fatal("source-local proof ignored delegated work", err)
	}
	// A retained, unsent proposal is safe to keep, but cannot later be admitted
	// or replaced by another proposal once the original task freezes.
	if err = db.Update(func(tx *bolt.Tx) error {
		child.State = "proposed"
		return put(bucket(tx, "work_assignments"), child.ID, child)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.BeginNativeHandoff(testNode, "owner", proof, handoffInput(task)); err != nil {
		t.Fatal(err)
	}
	newWork := WorkSpec{Key: "new-child-during-handoff", Parent: task.ID, Scope: "Do some independent work", ContextDigest: strings.Repeat("4", 64), Needs: WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 100, MemoryBytes: 1024}}
	if _, err = h.s.ProposeWork(testNode, "owner", newWork); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("frozen source proposed new delegated work", err)
	}
}
