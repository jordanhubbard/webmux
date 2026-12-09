package coordination

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func peerDeliveryFixture(t *testing.T) (*harness, WorkAssignment, SenderScope, WorkerContext, NativeTaskInput) {
	t.Helper()
	h, e, scope, o := peerAdmissionFixture(t)
	proof, hardware := fixtureWorkerProof(h, o), workHardware(h.now)
	if _, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware); err != nil {
		t.Fatal(err)
	}
	a, err := h.s.WorkAssignment(testNode, "owner", e.DestinationID())
	if err != nil {
		t.Fatal(err)
	}
	project := *h.inputs[1].Project
	project.Worktree = a.Worktree
	native := NativeTaskInput{MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: "codex:" + a.Native.Session, Incarnation: a.Native.Instance[:32]}, Active: true, Transport: "native-codex", ExecutionHost: testNode, Project: &project}, Runtime: a.Native.Runtime, NativeSession: a.Native.Session, NativeTask: a.Native.Task, NativeRevision: a.Native.Revision, NativeIncarnation: a.Native.Instance}
	return h, a, scope, proof, native
}

func TestPeerNativeDeliveryClaimsOnceAndRecoversHistoricalReceiptAfterReopen(t *testing.T) {
	h, a, scope, proof, native := peerDeliveryFixture(t)
	text := "WebMux independent evaluator: immutable work scope and worker receipt instructions"
	d, err := h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "original-turn", text)
	if err != nil || d.Dispatch.State != "prepared" || d.Dispatch.Target != native.Ref {
		t.Fatal(d, err)
	}
	if err = h.s.RecordPeerWorkDeliveryReceipt(testNode, a.Owner, a.ID, scope, native, d.Dispatch.ID, "acknowledged", strings.Repeat("e", 64)); err == nil {
		t.Fatal("unattempted preparation accepted an acknowledgement")
	}
	// A later active turn can replace a preparation only before any attempt.
	d, err = h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "selected-turn", text)
	if err != nil || d.Dispatch.NativeTurn != "selected-turn" {
		t.Fatal(d, err)
	}
	var wg sync.WaitGroup
	claims := make(chan bool, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, e := h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, d.Dispatch.ID, "selected-turn")
			claims <- ok
			errs <- e
		}()
	}
	wg.Wait()
	close(claims)
	close(errs)
	count := 0
	for e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	for c := range claims {
		if c {
			count++
		}
	}
	if count != 1 {
		t.Fatal("multiple native send claims", count)
	}
	if err = h.s.CheckPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, d.Dispatch.ID, "selected-turn"); err != nil {
		t.Fatal(err)
	}
	if err = h.s.AdvancePeerWorkDeliveryReadback(testNode, a.Owner, a.ID, scope, d.Dispatch.ID, "", "page-two"); err != nil {
		t.Fatal(err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	t.Cleanup(func() { _ = h.s.Close() })
	current, retained, err := h.s.PeerWorkDelivery(testNode, a.Owner, a.ID, scope)
	if err != nil || retained == nil || retained.Cursor != "page-two" || retained.Dispatch.State != "uncertain" || current.DeliveryInput != text || current.State != "admitted" || current.DeliveryState != "uncertain" {
		t.Fatal(current, retained, err)
	}
	if ok, err := h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, d.Dispatch.ID, "selected-turn"); err != nil || ok {
		t.Fatal("restart replayed native input", ok, err)
	}
	if _, err = h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "another-turn", text+" changed"); err == nil {
		t.Fatal("retained input was rewritten")
	}
	if err = h.s.AdvancePeerWorkDeliveryReadback(testNode, a.Owner, a.ID, scope, d.Dispatch.ID, "wrong-page", ""); err == nil {
		t.Fatal("concurrent cursor regression accepted")
	}
	// Receipt history does not require a loaded goal or current CLI capability.
	native.NativeTask, native.NativeRevision, native.Active, native.Project = "", "", false, nil
	if err = h.s.RecordPeerWorkDeliveryReceipt(testNode, a.Owner, a.ID, scope, native, d.Dispatch.ID, "acknowledged", strings.Repeat("e", 64)); err != nil {
		t.Fatal(err)
	}
	current, retained, err = h.s.PeerWorkDelivery(testNode, a.Owner, a.ID, scope)
	if err != nil || current.State != "admitted" || current.DeliveryState != "acknowledged" || retained.Cursor != "" {
		t.Fatal(current, retained, err)
	}
	rows, err := h.s.PendingPeerWorkDeliveries(testNode)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	view, err := h.s.TaskInventory(testNode, a.Owner, a.Project, "", 100)
	if err != nil || len(view.Tasks) != 0 || len(view.Authorities) != 1 || view.Authorities[0].Node != a.PeerOrigin.SourceNode {
		t.Fatal("delivery created local parent or elected project authority", view, err)
	}
	if err = h.s.RecordPeerWorkDeliveryReceipt(testNode, a.Owner, a.ID, scope, native, d.Dispatch.ID, "refused", strings.Repeat("f", 64)); err != nil {
		t.Fatal(err)
	}
	after, _, _ := h.s.PeerWorkDelivery(testNode, a.Owner, a.ID, scope)
	if !reflect.DeepEqual(current, after) {
		t.Fatal("late refusal erased acknowledgement")
	}
	_, err = h.s.ExchangePeerWork(testNode, scope, nil, "status", *a.PeerOrigin, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPeerNativeDeliveryRefusesChangedWorkerGoalContextAndScope(t *testing.T) {
	for _, reason := range []string{"source-node", "source-owner", "receiver-owner", "worker", "invocation", "broker", "context", "worktree", "goal", "revision", "daemon", "inactive", "stale", "turn", "no-preparation"} {
		t.Run(reason, func(t *testing.T) {
			h, a, scope, proof, native := peerDeliveryFixture(t)
			d, err := h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "turn-one", "immutable input")
			if err != nil {
				t.Fatal(err)
			}
			turn := "turn-one"
			switch reason {
			case "source-node":
				scope.Node = strings.Repeat("f", 32)
			case "source-owner":
				scope.Owner = "foreign"
			case "receiver-owner":
				scope.ReceiverOwner = "foreign"
			case "worker":
				proof.Ref.Incarnation = strings.Repeat("f", 32)
			case "invocation":
				proof.Invocation = strings.Repeat("f", 32)
			case "broker":
				proof.BrokerRun++
			case "context":
				proof.ContextDigest = strings.Repeat("f", 64)
			case "worktree":
				proof.Worktree += "-changed"
			case "goal":
				native.NativeTask = "goal:999"
			case "revision":
				native.NativeRevision = strings.Repeat("f", 64)
			case "daemon":
				native.NativeIncarnation = strings.Repeat("a", 64)
			case "inactive":
				native.Active = false
			case "stale":
				proof.ObservedAt = h.now.Add(-time.Minute)
				proof.ExpiresAt = proof.ObservedAt.Add(10 * time.Second)
			case "turn":
				turn = "another-turn"
			case "no-preparation":
				d.Dispatch.ID = "other-dispatch"
			}
			if ok, err := h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, d.Dispatch.ID, turn); err == nil || ok {
				t.Fatal("changed binding admitted native input", reason, ok, err)
			}
		})
	}
}

func TestPeerNativeDeliverySchemaSurvivesLaterIncomingAdmission(t *testing.T) {
	h, a, scope, proof, native := peerDeliveryFixture(t)
	if _, err := h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "turn-one", "immutable input"); err != nil {
		t.Fatal(err)
	}
	other := offerFixture(t, h, 0)
	e := *a.PeerOrigin
	e.Worker = other.Worker
	e.OfferRevision = other.Revision
	e.Spec.Key += "-other"
	e.Assignment = workID(e.SourceOwner, e.Project, e.Spec.Parent, e.Spec.Key)
	op, hw := fixtureWorkerProof(h, other), workHardware(h.now)
	if _, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &op, &hw); err != nil {
		t.Fatal(err)
	}
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		if string(bucket(tx, "meta").Get([]byte("assignment_schema"))) != "4" || bucket(tx, peerWorkDeliveriesBucket) == nil {
			t.Fatal("private native dispatch history lost downgrade protection")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPeerNativeDeliveryCannotSendAcrossDestinationHistoryChange(t *testing.T) {
	for _, phase := range []string{"prepare", "begin", "effect-guard"} {
		t.Run(phase, func(t *testing.T) {
			h, a, scope, proof, native := peerDeliveryFixture(t)
			var d PeerWorkDelivery
			var err error
			if phase != "prepare" {
				d, err = h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "turn", "exact input")
				if err != nil {
					t.Fatal(err)
				}
			}
			if phase == "effect-guard" {
				ok, err := h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, d.Dispatch.ID, "turn")
				if err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			db, err := h.s.database()
			if err != nil {
				t.Fatal(err)
			}
			if err = db.Update(func(tx *bolt.Tx) error {
				return bucket(tx, "meta").Put([]byte("history_epoch"), []byte(strings.Repeat("f", 32)))
			}); err != nil {
				t.Fatal(err)
			}
			switch phase {
			case "prepare":
				_, err = h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "turn", "exact input")
			case "begin":
				_, err = h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, d.Dispatch.ID, "turn")
			case "effect-guard":
				err = h.s.CheckPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, d.Dispatch.ID, "turn")
			}
			if err == nil {
				t.Fatal("changed destination history permitted native send", phase)
			}
		})
	}
}
