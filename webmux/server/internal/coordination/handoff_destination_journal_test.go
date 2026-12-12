package coordination

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	bolt "go.etcd.io/bbolt"
)

func destinationJournalFixture(t *testing.T) (*harness, *Service, CoordinatorTask, HandoffDestinationReady, DestinationHandoff, ManagedExecution) {
	t.Helper()
	h, source, ready := handoffDestinationFixture(t, true)
	d := New(t.TempDir())
	t.Cleanup(func() { _ = d.Close() })
	node := source.Handoff.Destination.Node
	if _, err := d.PinTaskAuthority(node, "owner", source.Project, source.Authority); err != nil {
		t.Fatal(err)
	}
	cp := checkpoint.Receipt{Contract: checkpoint.Contract, SHA256: source.Handoff.Checkpoint, ManifestSHA256: strings.Repeat("4", 64), AccountingSHA256: source.Handoff.GoalAccounting, Bytes: 1024, Entries: 3, Binding: checkpoint.Binding{Task: source.ID, Owner: "owner", SourceNode: source.Authority, Thread: source.Spec.NativeSession, OriginalGoal: source.Spec.NativeTask, CurrentGoal: source.Spec.NativeTask, NativeRevision: source.Spec.NativeRevision, NativeIncarnation: source.Spec.NativeIncarnation, ScopeSHA256: source.Spec.NativeRevision}}
	launch := DestinationLaunch{Binary: "/private/codex", BinarySHA256: strings.Repeat("b", 64), AccountHome: "/private/account", NativeHome: "/private/destination/native", RuntimeBase: "/private/runtime", SupervisorDirectory: "/private/supervisor", ImportStore: "/private/capsules"}
	r, err := d.ReserveHandoffDestination(node, "owner", source, cp, launch)
	if err != nil {
		t.Fatal("reserve", err)
	}
	m := managedFixture()
	m.Thread = r.Thread
	m.NativeInstance = ready.Continuation.Goal.NativeInstance
	m.Domain = ready.Continuation.Domain
	m.NativeHome = launch.NativeHome
	m.SupervisorID = strings.Repeat("c", 32)
	m.SupervisorDirectory = launch.SupervisorDirectory
	return h, d, source, ready, r, m
}

func TestDestinationPolicyRefusesNewReservationPreparationAndStart(t *testing.T) {
	h, d, source, ready, r, m := destinationJournalFixture(t)
	node, owner := r.Node, r.Owner
	fresh := New(t.TempDir())
	t.Cleanup(func() { _ = fresh.Close() })
	if _, err := fresh.PinTaskAuthority(node, owner, source.Project, source.Authority); err != nil {
		t.Fatal(err)
	}
	fresh.AdmissionGate = externalGate
	if _, err := fresh.ReserveHandoffDestination(node, owner, source, r.Checkpoint, r.Launch); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("peer pin alone granted a destination reservation", err)
	}
	d.AdmissionGate = externalGate
	if _, once, err := d.BeginDestinationPreparation(node, owner, r.ID, r.Revision); !errors.Is(err, ErrExternalAuthority) || once {
		t.Fatal("retained reservation granted new native preparation", once, err)
	}
	d.AdmissionGate = nil
	r, once, err := d.BeginDestinationPreparation(node, owner, r.ID, r.Revision)
	if err != nil || !once {
		t.Fatal("earlier preparation grant missing", once, err)
	}
	d.AdmissionGate = externalGate
	r, err = d.RecordDestinationPrepared(node, owner, r.ID, r.Revision, m, ready.Continuation)
	if err != nil {
		t.Fatal("could not reconcile preparation already performed", err)
	}
	sourceReady, err := h.s.RecordHandoffDestinationReady(testNode, owner, ready)
	if err != nil {
		t.Fatal(err)
	}
	command := HandoffDestinationCommand{
		Request: "backend-gate-source-start", Task: source.ID, ID: source.Handoff.ID, Revision: sourceReady.Task.Revision,
		Fence: source.Fence, Continuation: ready.Continuation.Digest(),
	}
	h.s.AdmissionGate = externalGate
	if _, err = h.s.AuthorizeHandoffDestinationStart(testNode, owner, command); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("source issued new custody under external authority", err)
	}
	h.s.AdmissionGate = nil
	start, err := h.s.AuthorizeHandoffDestinationStart(testNode, owner, command)
	if err != nil {
		t.Fatal(err)
	}
	if _, once, err = d.RetainDestinationStart(node, owner, r.ID, r.Revision, start.Task); !errors.Is(err, ErrExternalAuthority) || once {
		t.Fatal("old source authorization granted a new native start", once, err)
	}
	if readback, err := d.DestinationHandoff(owner, r.ID); err != nil || !reflect.DeepEqual(readback, r) || readback.Published() {
		t.Fatal("refusal altered prepared custody or made it writable", readback, err)
	}
}
func TestDestinationJournalQuarantineAndRestartedOncePermits(t *testing.T) {
	h, d, source, ready, r, m := destinationJournalFixture(t)
	node := r.Node
	again, err := d.ReserveHandoffDestination(node, "owner", source, r.Checkpoint, r.Launch)
	if err != nil || !reflect.DeepEqual(again, r) {
		t.Fatal("reservation replay changed", err)
	}
	if err = d.RegisterManagedExecution(m); err == nil {
		t.Fatal("ordinary registration bypassed reservation")
	}
	r, once, err := d.BeginDestinationPreparation(node, "owner", r.ID, r.Revision)
	if err != nil || !once {
		t.Fatal("prepare permit", err)
	}
	if _, once, err = d.BeginDestinationPreparation(node, "owner", r.ID, r.Revision); err != nil || once {
		t.Fatal("duplicate prepare", err)
	}
	r, err = d.RecordDestinationPrepared(node, "owner", r.ID, r.Revision, m, ready.Continuation)
	if err != nil {
		t.Fatal("prepared", err)
	}
	if r.Published() || d.ManagedExecutionWritable(m) == nil {
		t.Fatal("prepared history writable")
	}
	srcReady, err := h.s.RecordHandoffDestinationReady(testNode, "owner", ready)
	if err != nil {
		t.Fatal(err)
	}
	start, err := h.s.AuthorizeHandoffDestinationStart(testNode, "owner", HandoffDestinationCommand{Request: "journal-start", Task: source.ID, ID: source.Handoff.ID, Revision: srcReady.Task.Revision, Fence: source.Fence, Continuation: ready.Continuation.Digest()})
	if err != nil {
		t.Fatal(err)
	}
	r, once, err = d.RetainDestinationStart(node, "owner", r.ID, r.Revision, start.Task)
	if err != nil || !once {
		t.Fatal("retain start", err)
	}
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d = New(d.home)
	t.Cleanup(func() { _ = d.Close() })
	// A service restart loses the in-memory attempt, never the durable once permit.
	if _, once, err = d.RetainDestinationStart(node, "owner", r.ID, r.Revision, start.Task); err != nil || once {
		t.Fatal("restarted start replay", err)
	}
	if d.ManagedExecutionWritable(m) == nil {
		t.Fatal("start pending writable")
	}
	running, err := h.s.RecordHandoffDestinationStarted(testNode, "owner", HandoffDestinationStarted{HandoffDestinationCommand: HandoffDestinationCommand{Request: "journal-observe", Task: source.ID, ID: source.Handoff.ID, Revision: start.Task.Revision, Fence: source.Fence, Continuation: ready.Continuation.Digest()}, Outcome: "postcondition_observed", Intent: ready.Continuation.Goal})
	if err != nil {
		t.Fatal(err)
	}
	r, err = d.ObserveDestinationAuthority(node, "owner", r.ID, r.Revision, running.Task)
	if err != nil || !r.Published() {
		t.Fatal("publish", err)
	}
	// Retain a newer reviewer generation without rebinding execution receipts.
	priorControl := running.Task
	running.Task.Fence++
	running.Task.Revision++
	r, err = d.ObserveDestinationAuthority(node, "owner", r.ID, r.Revision, running.Task)
	if err != nil || !r.Published() || r.Source.Handoff.Fence != source.Handoff.Fence {
		t.Fatal("reviewer update changed execution generation", err)
	}
	rollback := priorControl
	rollback.Revision = running.Task.Revision + 1
	if _, err = d.ObserveDestinationAuthority(node, "owner", r.ID, r.Revision, rollback); err == nil {
		t.Fatal("higher revision rolled back control fence")
	}
	aliasSpec := source.Spec
	aliasSpec.Original = ready.Continuation.Ref
	aliasSpec.NativeIncarnation = ready.Continuation.Goal.NativeInstance
	aliasSpec.NativeTask = ready.Continuation.Goal.GoalID
	aliasSpec.NativeRevision = ready.Continuation.Goal.Revision
	alias, dispatch, err := d.NativeTaskRecord(node, "owner", source.Project, aliasSpec, "")
	if err != nil || dispatch != nil || alias.ID != source.ID || alias.Authority != source.Authority || !reflect.DeepEqual(alias.Spec, source.Spec) {
		t.Fatal("native continuation lost original task", alias, err)
	}
	altered := aliasSpec
	altered.NativeTask = "goal:unrelated"
	if _, _, err = d.NativeTaskRecord(node, "owner", source.Project, altered, ""); err == nil {
		t.Fatal("different native goal inherited original task")
	}
	if err = d.ManagedExecutionWritable(m); err != nil {
		t.Fatal("active owned route unavailable", err)
	}
	db, err := d.openDatabase()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		saved, ok, e := get[CoordinatorTask](bucket(tx, "tasks"), source.ID)
		if e != nil || !ok || !reflect.DeepEqual(saved.Spec, source.Spec) || saved.Authority != source.Authority {
			t.Fatal("original task replaced", saved, e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Neither stale authority snapshots nor a closed reservation can reopen input.
	if _, err = d.ObserveDestinationAuthority(node, "owner", r.ID, r.Revision, start.Task); err == nil {
		t.Fatal("stale source reply reopened state")
	}
	closed := running.Task
	hc := *closed.Handoff
	closed.Handoff = &hc
	hc.State = "result-ready"
	closed.Revision++
	r, err = d.ObserveDestinationAuthority(node, "owner", r.ID, r.Revision, closed)
	if err != nil || r.Published() || d.ManagedExecutionWritable(m) == nil {
		t.Fatal("final result did not close input", err)
	}
	reopened := running.Task
	reopened.Revision = closed.Revision + 1
	if _, err = d.ObserveDestinationAuthority(node, "owner", r.ID, r.Revision, reopened); err == nil {
		t.Fatal("closed destination reopened")
	}

	// Terminal mode and a restart still read the reservation; neither clears custody.
	if err = d.Close(); err != nil {
		t.Fatal(err)
	}
	d = New(d.home)
	t.Cleanup(func() { _ = d.Close() })
	d.Policy = func() bool { return false }
	rows, err := d.DestinationHandoffs("owner")
	if err != nil || len(rows) != 1 || rows[0].State != "closed" || rows[0].Published() {
		t.Fatal("reservation lost in terminal mode", rows, err)
	}
}
func TestDestinationJournalRejectsAlteredEvidenceAndCorruption(t *testing.T) {
	for _, kind := range []string{"goal-thread", "source-instance", "domain", "budget", "generation"} {
		t.Run(kind, func(t *testing.T) {
			_, d, _, ready, r, m := destinationJournalFixture(t)
			r, _, err := d.BeginDestinationPreparation(r.Node, r.Owner, r.ID, r.Revision)
			if err != nil {
				t.Fatal(err)
			}
			c := ready.Continuation
			switch kind {
			case "goal-thread":
				c.Goal.ThreadID = "different"
			case "source-instance":
				c.Goal.NativeInstance = r.Source.Spec.NativeIncarnation
				m.NativeInstance = c.Goal.NativeInstance
				c.Ref.Incarnation = m.NativeInstance[:32]
			case "domain":
				c.Domain = r.Source.Handoff.Domain
				m.Domain = c.Domain
			case "budget":
				n := int64(1000)
				c.Goal.TokenBudget = &n
			case "generation":
				c.Generation++
			}
			if _, err = d.RecordDestinationPrepared(r.Node, r.Owner, r.ID, r.Revision, m, c); err == nil {
				t.Fatal("altered destination accepted")
			}
			rows, err := d.ManagedExecutions(r.Owner)
			if err != nil || len(rows) != 0 {
				t.Fatal("failed transaction leaked claim", rows, err)
			}
		})
	}
	_, d, source, _, r, _ := destinationJournalFixture(t)
	for _, kind := range []string{"stop-time", "manifest", "source-node", "receipt-size", "scope", "policy", "source-owner", "source-ref"} {
		cp := r.Checkpoint
		changed := source
		handoff := *source.Handoff
		changed.Handoff = &handoff
		switch kind {
		case "stop-time":
			stop := *handoff.Stop
			stop.VerifiedAt = time.Time{}
			handoff.Stop = &stop
		case "manifest":
			cp.ManifestSHA256 = "bad"
		case "source-node":
			cp.Binding.SourceNode = r.Node
		case "receipt-size":
			cp.Bytes = 0
		case "scope":
			cp.Binding.ScopeSHA256 = strings.Repeat("e", 64)
		case "policy":
			handoff.AcceptancePolicy = ""
		case "source-owner":
			handoff.Source.Owner = "other"
			changed.Spec.Original = handoff.Source
		case "source-ref":
			handoff.Source.Session = "codex:other"
			changed.Spec.Original = handoff.Source
		}
		fresh := New(t.TempDir())
		t.Cleanup(func() { _ = fresh.Close() })
		if _, err := fresh.PinTaskAuthority(r.Node, r.Owner, source.Project, source.Authority); err != nil {
			t.Fatal(err)
		}
		if _, err := fresh.ReserveHandoffDestination(r.Node, r.Owner, changed, cp, r.Launch); err == nil {
			t.Fatal("invalid reservation accepted", kind)
		}
	}
	db, err := d.openDatabase()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte(destinationBucket)).Put([]byte("corrupt"), []byte(`{}`))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = d.DestinationHandoffs("unrelated-owner"); err == nil {
		t.Fatal("corruption treated as no reservation")
	}
}
