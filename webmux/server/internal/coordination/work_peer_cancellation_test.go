package coordination

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func reopenPeerLedger(t *testing.T, h *harness) {
	t.Helper()
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	t.Cleanup(func() { _ = h.s.Close() })
}
func cancellationReceipt(a WorkAssignment) PeerWorkReceipt {
	r := sourcePeerReceipt(a, "absent")
	r.State = "cancelled"
	r.NoAdmissionEvidence = peerNoAdmissionEvidence(r.Hash, r.Epoch)
	return r
}

func TestPeerCancellationExcludesLateAdmissionAfterReopenAndNewOffer(t *testing.T) {
	h, e, scope, offer := peerAdmissionFixture(t)
	closed, err := h.s.ExchangePeerWork(testNode, scope, nil, "cancel", e, nil, nil)
	if err != nil || closed.State != "cancelled" || !closed.Valid(e) || closed.Fence != 0 || closed.StopEvidence != "" || closed.ExecutionAdmission {
		t.Fatal(closed, err)
	}
	reopenPeerLedger(t, h)
	for _, op := range []string{"status", "cancel", "admit"} {
		got, err := h.s.ExchangePeerWork(testNode, scope, nil, op, e, nil, nil)
		if err != nil || !reflect.DeepEqual(got, closed) {
			t.Fatal("old envelope revived", op, got, err)
		}
	}
	proof := fixtureWorkerProof(h, offer)
	renewed, err := h.s.OfferWork(testNode, h.tokens[1], h.inputs, proof, true, 120)
	if err != nil {
		t.Fatal(err)
	}
	next := e
	next.OfferRevision = renewed.Revision
	hw := workHardware(h.now)
	admitted, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", next, &proof, &hw)
	if err != nil || admitted.State != "admitted" || !admitted.Valid(next) {
		t.Fatal(admitted, err)
	}
	for _, op := range []string{"cancel", "admit", "status"} {
		old, err := h.s.ExchangePeerWork(testNode, scope, nil, op, e, nil, nil)
		if err != nil || old != closed {
			t.Fatal("old request reached newer assignment", op, old, err)
		}
	}
	got, err := h.s.ExchangePeerWork(testNode, scope, nil, "cancel", next, nil, nil)
	if err != nil || got != admitted {
		t.Fatal("cancellation stopped admitted work", got, err)
	}
	inv, err := h.s.WorkInventory(testNode, "owner", "", "", 100)
	if err != nil || len(inv.Assignments) != 1 || !holdsCapacity(inv.Assignments[0]) {
		t.Fatal(inv, err)
	}
}

func TestPeerCancellationAndAdmissionHaveOneSerializableWinner(t *testing.T) {
	for iteration := 0; iteration < 12; iteration++ {
		h, e, scope, offer := peerAdmissionFixture(t)
		proof, hw := fixtureWorkerProof(h, offer), workHardware(h.now)
		type result struct {
			receipt PeerWorkReceipt
			err     error
		}
		results := make(chan result, 2)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, op := range []string{"admit", "cancel"} {
			wg.Add(1)
			go func(op string) {
				defer wg.Done()
				<-start
				r, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, op, e, &proof, &hw)
				results <- result{r, err}
			}(op)
		}
		close(start)
		wg.Wait()
		close(results)
		state := ""
		for out := range results {
			if out.err != nil || !out.receipt.Valid(e) {
				t.Fatal(out)
			}
			if state != "" && state != out.receipt.State {
				t.Fatal("both transitions won", state, out)
			}
			state = out.receipt.State
		}
		inv, err := h.s.WorkInventory(testNode, "owner", "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		if state == "cancelled" && len(inv.Assignments) != 0 || state == "admitted" && len(inv.Assignments) != 1 {
			t.Fatal(state, inv)
		}
	}
}

func TestPeerCancellationRequiresCurrentSourceAndRetainedHistory(t *testing.T) {
	for _, reason := range []string{"source", "owner", "epoch", "authority", "missing-tombstone-namespace", "old-schema"} {
		t.Run(reason, func(t *testing.T) {
			pin := strings.Repeat("b", 32)
			if reason == "authority" {
				pin = ""
			}
			h, e, scope, _ := peerAdmissionFixture(t, pin)
			switch reason {
			case "source":
				scope.Node = strings.Repeat("f", 32)
			case "owner":
				scope.ReceiverOwner = "other"
			case "epoch":
				e.DestinationEpoch = strings.Repeat("f", 32)
			}
			r, err := h.s.ExchangePeerWork(testNode, scope, nil, "cancel", e, nil, nil)
			switch reason {
			case "authority":
				if err != nil || r.State != "cancelled" || !r.Valid(e) {
					t.Fatal("sender could not exclude its own never-admitted request without execution authority", r, err)
				}
			case "epoch":
				if err != nil || r.State != "history-changed" || !r.Valid(e) {
					t.Fatal(r, err)
				}
			case "missing-tombstone-namespace", "old-schema":
				if err != nil {
					t.Fatal(err)
				}
				db, err := h.s.database()
				if err != nil {
					t.Fatal(err)
				}
				err = db.Update(func(tx *bolt.Tx) error {
					if reason == "old-schema" {
						return bucket(tx, "meta").Put([]byte("assignment_schema"), []byte("4"))
					}
					return tx.DeleteBucket([]byte(peerWorkCancellationsBucket))
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = h.s.ExchangePeerWork(testNode, scope, nil, "admit", e, nil, nil); err == nil {
					t.Fatal("lost/old history accepted")
				}
			default:
				if err == nil {
					t.Fatal("unauthorized cancellation accepted", r)
				}
			}
		})
	}
}

func TestSourceCancellationRequiresExclusionBeforeReselectionAndFencesLateWriters(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	a, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	original := a
	hash := a.PeerExecution.Envelope.Hash()
	if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, "absent")); err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, hash, native, proof); err != nil {
		t.Fatal(err)
	}
	a, err = h.s.BeginPeerWorkCancellation(testNode, "owner", a.ID, route, hash, "admission-refused")
	if err != nil || !a.PeerExecution.CancelRequested || !holdsCapacity(a) {
		t.Fatal(a, err)
	}
	reopenPeerLedger(t, h)
	a, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, "absent"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, hash, native, proof); err == nil {
		t.Fatal("restart lost cancellation intent")
	}
	changed := offer
	changed.Revision++
	if _, err = h.s.PreparePeerWork(testNode, "owner", a.ID, route, changed, native, proof); err == nil {
		t.Fatal("absent released selection")
	}
	closed := cancellationReceipt(a)
	for _, mutate := range []string{"evidence", "epoch", "hash", "stop", "execution", "fence"} {
		bad := closed
		switch mutate {
		case "evidence":
			bad.NoAdmissionEvidence = strings.Repeat("f", 64)
		case "epoch":
			bad.Epoch = strings.Repeat("f", 32)
		case "hash":
			bad.Hash = strings.Repeat("f", 64)
		case "stop":
			bad.StopEvidence = strings.Repeat("f", 64)
		case "execution":
			bad.ExecutionAdmission = true
		case "fence":
			bad.Fence = 1
		}
		if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, bad); err == nil {
			t.Fatal("invalid exclusion released selection", mutate)
		}
	}
	a, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, closed)
	if err != nil || a.PeerExecution != nil || a.State != "proposed" || holdsCapacity(a) || len(a.ClosedPeerWork) != 1 || a.Spec != original.Spec || sourceResult(a).NativeStopped || a.StopEvidence != "" || a.Result != "" {
		t.Fatal(a, err)
	}
	reopenPeerLedger(t, h)
	if _, err = h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof); err == nil {
		t.Fatal("cancelled offer reselected")
	}
	a, err = h.s.PreparePeerWork(testNode, "owner", a.ID, route, changed, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	if a.PeerExecution.Envelope.Hash() == hash || len(a.ClosedPeerWork) != 1 {
		t.Fatal(a)
	}
	if _, err = h.s.MarkPeerWorkTransport(testNode, "owner", a.ID, route, hash, "uncertain"); err == nil {
		t.Fatal("late writer changed new same-peer outbox")
	}
	if _, err = h.s.BeginPeerWorkCancellation(testNode, "owner", a.ID, route, hash, "offer-expired"); err == nil {
		t.Fatal("late writer cancelled new envelope")
	}
	if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, closed); err == nil {
		t.Fatal("late exclusion changed new attempt")
	}
	if _, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, hash, native, proof); err == nil {
		t.Fatal("old attempt admitted replacement envelope")
	}
	pending, err := h.s.PendingPeerWork(testNode)
	if err != nil || len(pending) != 1 || pending[0].PeerExecution.Envelope != a.PeerExecution.Envelope {
		t.Fatal(pending, err)
	}
}

func TestHistoryChangedSourceCannotRequeueFromLateExclusion(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	a, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	closure := cancellationReceipt(a)
	frozen, err := h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, "history-changed"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, closure); err == nil {
		t.Fatal("late old exclusion bypassed history freeze")
	}
	current, err := h.s.WorkAssignment(testNode, "owner", a.ID)
	if err != nil || !reflect.DeepEqual(current, frozen) || !holdsCapacity(current) {
		t.Fatal(current, err)
	}
}

func TestPeerRecoverySchemaPreservesNativeSendClaimAndExclusionAcrossReopen(t *testing.T) {
	h, a, scope, proof, native := peerDeliveryFixture(t)
	excluded := *a.PeerOrigin
	excluded.Spec.Key += "-never-admitted"
	excluded.Assignment = workID(excluded.SourceOwner, excluded.Project, excluded.Spec.Parent, excluded.Spec.Key)
	closed, err := h.s.ExchangePeerWork(testNode, scope, nil, "cancel", excluded, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, "original-turn", "immutable peer input")
	if err != nil {
		t.Fatal(err)
	}
	once, err := h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, dispatch.Dispatch.ID, "original-turn")
	if err != nil || !once {
		t.Fatal(once, err)
	}
	reopenPeerLedger(t, h)
	current, retained, err := h.s.PeerWorkDelivery(testNode, a.Owner, a.ID, scope)
	if err != nil || retained == nil || retained.Dispatch.State != "uncertain" || current.DeliveryState != "uncertain" {
		t.Fatal(current, retained, err)
	}
	if again, err := h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, dispatch.Dispatch.ID, "original-turn"); err != nil || again {
		t.Fatal("schema upgrade replayed native input", again, err)
	}
	reply, err := h.s.ExchangePeerWork(testNode, scope, nil, "admit", excluded, nil, nil)
	if err != nil || reply != closed {
		t.Fatal("native preparation lost tombstone", reply, err)
	}
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		if string(bucket(tx, "meta").Get([]byte("assignment_schema"))) != "5" {
			t.Fatal("native delivery downgraded recovery schema")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPeerSourceClosureHistoryIsBoundedWithoutRevivingOldOffers(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	for i := 0; i < peerWorkClosureLimit; i++ {
		offer.Revision = uint64(i + 1)
		selected, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
		if err != nil {
			t.Fatal(i, err)
		}
		a, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, cancellationReceipt(selected))
		if err != nil {
			t.Fatal(i, err)
		}
	}
	if len(a.ClosedPeerWork) != peerWorkClosureLimit || a.PeerExecution != nil {
		t.Fatal(a)
	}
	offer.Revision++
	if _, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof); err != ErrTaskLimit {
		t.Fatal("unbounded history", err)
	}
	offer.Revision = 1
	if _, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof); err == nil {
		t.Fatal("history eviction revived old offer")
	}
	current, err := h.s.WorkAssignment(testNode, "owner", a.ID)
	if err != nil || len(current.ClosedPeerWork) != peerWorkClosureLimit || current.State != "proposed" {
		t.Fatal(current, err)
	}
}

func TestSourceCancellationLosingToAdmissionKeepsThatWorkerAndCapacity(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	a, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	a, err = h.s.BeginPeerWorkCancellation(testNode, "owner", a.ID, route, a.PeerExecution.Envelope.Hash(), "offer-expired")
	if err != nil {
		t.Fatal(err)
	}
	before := a.PeerExecution.Envelope
	a, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, "admitted"))
	if err != nil || a.State != "admitted" || !holdsCapacity(a) || a.PeerExecution == nil || a.PeerExecution.CancelRequested || a.PeerExecution.Envelope != before || len(a.ClosedPeerWork) != 0 {
		t.Fatal("cancellation changed admitted execution", a, err)
	}
	if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, cancellationReceipt(a)); err == nil {
		t.Fatal("exclusion released already-admitted work")
	}
}
