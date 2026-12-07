package coordination

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func sourcePeerFixture(t *testing.T) (*harness, CoordinatorTask, NativeTaskInput, WorkerContext, WorkAssignment, RemoteRoute, PeerWorkOffer) {
	t.Helper()
	h, parent, native, proof := nativeWorkParentFixture(t)
	a, err := h.s.ProposeNativeWork(testNode, "owner", WorkSpec{Key: "independent-peer-unit", Parent: parent.ID, Scope: "Inspect this independent case; preserve original scope and required checks.", ContextDigest: proof.ContextDigest, Needs: workNeeds()}, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	route := RemoteRoute{Project: parent.Project, Peer: "selected-peer", Node: strings.Repeat("b", 32), Owner: "mapped-owner", TLSKey: strings.Repeat("c", 64), Epoch: strings.Repeat("d", 32)}
	offer := PeerWorkOffer{Worker: Ref{Node: route.Node, Owner: route.Owner, Session: "available-worker", Incarnation: strings.Repeat("a", 32)}, Project: route.Project, Context: proof.ContextDigest, Revision: 1, Expires: h.now.Add(120 * time.Second)}
	return h, parent, native, proof, a, route, offer
}

func sourcePeerReceipt(a WorkAssignment, state string) PeerWorkReceipt {
	e := a.PeerExecution.Envelope
	r := PeerWorkReceipt{Contract: PeerWorkContract, Assignment: a.ID, Destination: e.DestinationID(), Hash: e.Hash(), Epoch: e.DestinationEpoch, State: state}
	if state != "absent" && state != "history-changed" {
		r.Fence = 1
	}
	if state == "reported" || state == "completed" || state == "failed" {
		r.Result, r.Outcome = "Candidate result; independent source validation is still required.", "result"
		if state == "failed" {
			r.Outcome = "failure"
		}
	}
	if state == "completed" || state == "failed" {
		r.StopEvidence = strings.Repeat("e", 64)
	}
	if state == "history-changed" {
		r.Epoch = strings.Repeat("f", 32)
	}
	return r
}

func TestSourcePeerSelectionRetainsRouteAcrossLostReplyAndRestart(t *testing.T) {
	h, parent, native, proof, a, route, offer := sourcePeerFixture(t)
	selected, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil || selected.State != "peer-pending" || !outgoingWork(selected, testNode, "owner") || !holdsCapacity(selected) {
		t.Fatal(selected, err)
	}
	if _, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, selected.PeerExecution.Envelope.Hash(), native, proof); err == nil {
		t.Fatal("admission attempted without absent readback")
	}
	absent := sourcePeerReceipt(selected, "absent")
	if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, absent); err != nil {
		t.Fatal(err)
	}
	selected, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, selected.PeerExecution.Envelope.Hash(), native, proof)
	if err != nil || !selected.PeerExecution.Attempted || selected.PeerExecution.Receipt != nil {
		t.Fatal(selected, err)
	}
	if _, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, selected.PeerExecution.Envelope.Hash(), native, proof); err == nil {
		t.Fatal("pending attempt reused stale absent readback")
	}
	if _, err = h.s.MarkPeerWorkTransport(testNode, "owner", a.ID, route, selected.PeerExecution.Envelope.Hash(), "uncertain"); err != nil {
		t.Fatal(err)
	}
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	t.Cleanup(func() { _ = h.s.Close() })
	h.now = h.now.Add(time.Hour)
	proof.ObservedAt, proof.ExpiresAt = h.now, h.now.Add(10*time.Second)
	again, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil || again.PeerExecution.Envelope != selected.PeerExecution.Envelope || again.PeerExecution.Route != route || again.PeerExecution.Transport != "uncertain" {
		t.Fatal("restart/expiry changed the selected destination", again, err)
	}
	changed := route
	changed.Peer = "another-route"
	if _, err = h.s.PreparePeerWork(testNode, "owner", a.ID, changed, offer, native, proof); err == nil {
		t.Fatal("timeout permitted retargeting")
	}
	if _, err = h.s.AdmitWork(testNode, "owner", a.ID, h.inputs[1].Ref, 1, nil, WorkerContext{}, workHardware(h.now)); err == nil {
		t.Fatal("remote selection was admitted locally")
	}
	admitted := sourcePeerReceipt(again, "admitted")
	again, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, admitted)
	if err != nil || again.State != "admitted" || again.Native != nil || again.Worktree != "" {
		t.Fatal(again, err)
	}
	deliveries, err := h.s.PendingWorkDeliveries(testNode)
	if err != nil || len(deliveries) != 0 {
		t.Fatal("source tried local native delivery to remote worker", deliveries, err)
	}
	inv, err := h.s.TaskInventory(testNode, "owner", parent.Project, "", 100)
	if err != nil || len(inv.Tasks) != 1 || !reflect.DeepEqual(inv.Tasks[0], parent) {
		t.Fatal("remote delegation changed parent custody", inv, err)
	}
}

func TestSourcePeerSelectionAndAdmissionRepeatNativeParentChecks(t *testing.T) {
	for _, reason := range []string{"goal", "incarnation", "scope", "worktree", "stale", "inactive", "context", "remote", "authority", "offer-expired", "offer-too-far"} {
		t.Run(reason, func(t *testing.T) {
			h, _, native, proof, a, route, offer := sourcePeerFixture(t)
			selected, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(selected, "absent")); err != nil {
				t.Fatal(err)
			}
			switch reason {
			case "goal":
				native.NativeTask = "goal:999"
			case "incarnation":
				native.NativeIncarnation = strings.Repeat("f", 64)
			case "scope":
				native.NativeRevision = strings.Repeat("f", 64)
			case "worktree":
				proof.Worktree += "-changed"
			case "stale":
				proof.ObservedAt = h.now.Add(-time.Minute)
				proof.ExpiresAt = proof.ObservedAt.Add(10 * time.Second)
			case "inactive":
				native.Active = false
			case "context":
				proof.ContextDigest = strings.Repeat("f", 64)
			case "remote":
				proof.Local = false
			case "authority":
				if _, err = h.s.PinTaskAuthority(testNode, "owner", a.Project, route.Node); err != ErrTaskConflict {
					t.Fatal("outstanding task permitted authority retargeting", err)
				}
				return
			case "offer-expired", "offer-too-far":
				// A retained selection no longer depends on discovery expiry;
				// only a new proposal must reject these observations.
				if reason == "offer-expired" {
					offer.Expires = h.now
				} else {
					offer.Expires = h.now.Add(121 * time.Second)
				}
				newSpec := a.Spec
				newSpec.Key += "-new"
				other, e := h.s.ProposeNativeWork(testNode, "owner", newSpec, native, proof)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = h.s.PreparePeerWork(testNode, "owner", other.ID, route, offer, native, proof); e == nil {
					t.Fatal("invalid expiry created an outbox")
				}
				return
			}
			if _, err = h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof); err == nil {
				t.Fatal("retry accepted changed native parent", reason)
			}
			if _, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, selected.PeerExecution.Envelope.Hash(), native, proof); err == nil {
				t.Fatal("admission accepted changed native parent", reason)
			}
		})
	}
}

func TestSourcePeerReceiptProgressIsMonotonicAndBindsResult(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	a, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"admitted", "acknowledged", "start-claimed", "reported", "completed"} {
		a, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, state))
		if err != nil || a.State != state {
			t.Fatal(a, err)
		}
	}
	completed := a
	for _, state := range []string{"absent", "admitted", "acknowledged", "start-claimed", "reported"} {
		late, err := h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, state))
		if err != nil || !reflect.DeepEqual(late, completed) {
			t.Fatal("delayed response regressed state", state, late, err)
		}
	}
	for _, change := range []string{"result", "outcome", "stop", "epoch", "hash", "permit", "route"} {
		r, rt := sourcePeerReceipt(a, "completed"), route
		switch change {
		case "result":
			r.Result += " changed"
		case "outcome":
			r.State, r.Outcome = "failed", "failure"
		case "stop":
			r.StopEvidence = strings.Repeat("f", 64)
		case "epoch":
			r.Epoch = strings.Repeat("f", 32)
		case "hash":
			r.Hash = strings.Repeat("f", 64)
		case "permit":
			r.ExecutionAdmission = true
		case "route":
			rt.TLSKey = strings.Repeat("f", 64)
		}
		if _, err := h.s.RecordPeerWorkReply(testNode, "owner", a.ID, rt, r); err == nil {
			t.Fatal("changed receipt accepted", change)
		}
	}
	view := sourceResult(a)
	if !view.NativeStopped || view.Digest == "" || view.Acceptance != nil || view.ExecutionAdmission || holdsCapacity(a) {
		t.Fatal(view)
	}
	notices, err := h.s.PendingWorkResultNotices(testNode)
	if err != nil || len(notices) != 1 {
		t.Fatal("remote completion did not enter original-source notice queue", notices, err)
	}
	text, _, err := WorkResultNotification(a)
	if err != nil || strings.Contains(text, a.Result) {
		t.Fatal("remote worker text entered steering input", text, err)
	}
}

func TestSourcePeerHistoryResetFreezesSelection(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	a, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, "history-changed"))
	if err != nil || frozen.PeerExecution.Transport != "history-changed" || !holdsCapacity(frozen) {
		t.Fatal(frozen, err)
	}
	late, err := h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, sourcePeerReceipt(a, "admitted"))
	if err != nil || !reflect.DeepEqual(late, frozen) {
		t.Fatal(late, err)
	}
	if unavailable, err := h.s.MarkPeerWorkTransport(testNode, "owner", a.ID, route, a.PeerExecution.Envelope.Hash(), "uncertain"); err != nil || !reflect.DeepEqual(unavailable, frozen) {
		t.Fatal("transport failure erased history-reset evidence", unavailable, err)
	}
	if _, err = h.s.BeginPeerWorkAdmission(testNode, "owner", a.ID, route, a.PeerExecution.Envelope.Hash(), native, proof); err == nil {
		t.Fatal("history loss permitted another admission")
	}
	rows, err := h.s.PendingPeerWork(testNode)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
}

func TestSourcePeerDeliveryReceiptCannotRegressWithConcurrentStateReply(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	a, err := h.s.PreparePeerWork(testNode, "owner", a.ID, route, offer, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	reply := sourcePeerReceipt(a, "admitted")
	reply.Delivery = "acknowledged"
	if _, err = h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, reply); err != nil {
		t.Fatal(err)
	}
	reply = sourcePeerReceipt(a, "acknowledged")
	reply.Delivery = "uncertain"
	again, err := h.s.RecordPeerWorkReply(testNode, "owner", a.ID, route, reply)
	if err != nil || again.State != "acknowledged" || again.DeliveryState != "acknowledged" || again.PeerExecution.Receipt.Delivery != "acknowledged" {
		t.Fatal(again, err)
	}
}

func TestIncomingPeerAdmissionCannotDowngradeSourceOutboxSchema(t *testing.T) {
	h, e, scope, offer := peerAdmissionFixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Update(func(tx *bolt.Tx) error {
		return bucket(tx, "meta").Put([]byte("assignment_schema"), []byte("3"))
	}); err != nil {
		t.Fatal(err)
	}
	proof, hardware := fixtureWorkerProof(h, offer), workHardware(h.now)
	if _, err = h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware); err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		if string(bucket(tx, "meta").Get([]byte("assignment_schema"))) != "3" {
			t.Fatal("incoming work downgraded outbox schema")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentSourceSelectionCannotChooseTwoDestinations(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		r, o := route, offer
		if i == 1 {
			r.Node, o.Worker.Node = strings.Repeat("f", 32), strings.Repeat("f", 32)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := h.s.PreparePeerWork(testNode, "owner", a.ID, r, o, native, proof)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if err != ErrAssignmentConflict {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatal("selected multiple peers", success)
	}
	rows, err := h.s.PendingPeerWork(testNode)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err = assignmentCapacity(workNeeds(), workHardware(h.now), true, rows, h.now); err != nil {
		t.Fatal("remote resources were charged on source", err)
	}
	needs := workNeeds()
	needs.CPUMillis, needs.MemoryBytes = 4000, 8<<30
	if _, err = assignmentCapacity(needs, workHardware(h.now), true, rows, h.now); err != nil {
		t.Fatal("remote reservation reduced available local hardware", err)
	}
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		if string(bucket(tx, "meta").Get([]byte("assignment_schema"))) != "5" {
			t.Fatal("source outbox lacks downgrade protection")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
