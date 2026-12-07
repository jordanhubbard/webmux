package coordination

import (
	"encoding/json"
	bolt "go.etcd.io/bbolt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func peerAdmissionFixture(t *testing.T, pinned ...string) (*harness, PeerWorkEnvelope, SenderScope, WorkOffer) {
	t.Helper()
	h := fixture(t)
	for i := range h.inputs {
		h.inputs[i].ExecutionHost = testNode
		h.inputs[i].BrokerRun = 1
	}
	o := offerFixture(t, h, 1)
	source := strings.Repeat("b", 32)
	authority := source
	if len(pinned) > 0 {
		authority = pinned[0]
	}
	if authority != "" {
		if _, err := h.s.PinTaskAuthority(testNode, "owner", o.Project, authority); err != nil {
			t.Fatal(err)
		}
	}
	view, err := h.s.WorkInventory(testNode, "owner", "", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	spec := WorkSpec{Key: "remote-independent-unit", Parent: strings.Repeat("c", 64), Scope: "Independently inspect the committed input; preserve required checks and original goals.", ContextDigest: o.ContextDigest, Needs: workNeeds()}
	e := PeerWorkEnvelope{Contract: PeerWorkContract, SourceNode: source, SourceOwner: "source-owner", SourceEpoch: strings.Repeat("d", 32), Assignment: workID("source-owner", o.Project, spec.Parent, spec.Key), DestinationEpoch: view.HistoryEpoch, Worker: o.Worker, OfferRevision: o.Revision, Project: o.Project, Spec: spec}
	return h, e, SenderScope{Node: source, Owner: "source-owner", ReceiverOwner: "owner"}, o
}

func TestPeerWorkAdmissionIsDurableAndKeepsProjectAuthorityRemote(t *testing.T) {
	h, e, scope, o := peerAdmissionFixture(t)
	status, err := h.s.ExchangePeerWork(testNode, scope, nil, "status", e, nil, nil)
	if err != nil || status.State != "absent" || !status.Valid(e) {
		t.Fatal(status, err)
	}
	proof, hardware := fixtureWorkerProof(h, o), workHardware(h.now)
	admitted, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware)
	if err != nil || admitted.State != "admitted" || !admitted.Valid(e) || admitted.ExecutionAdmission {
		t.Fatal(admitted, err)
	}
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err = db.View(func(tx *bolt.Tx) error {
		if string(bucket(tx, "meta").Get([]byte("assignment_schema"))) != "2" {
			t.Fatal("peer origin lacks downgrade protection")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A lost reply is recovered after real ledger reopen, without worker/Git or
	// hardware proof and without producing a second reservation or start claim.
	if err = h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	repeated, err := h.s.ExchangePeerWork(testNode, scope, nil, "admit", e, nil, nil)
	if err != nil || !reflect.DeepEqual(admitted, repeated) {
		t.Fatal(repeated, err)
	}
	inv, err := h.s.WorkInventory(testNode, "owner", "", "", 100)
	if err != nil || len(inv.Assignments) != 1 {
		t.Fatal(inv, err)
	}
	a := inv.Assignments[0]
	if a.ID != e.DestinationID() || a.Authority != testNode || a.Spec != e.Spec || a.SourceWorktree != "" || !holdsCapacity(a) {
		t.Fatal(a)
	}
	tasks, err := h.s.TaskInventory(testNode, "owner", e.Project, "", 100)
	if err != nil || len(tasks.Tasks) != 0 || len(tasks.Authorities) != 1 || tasks.Authorities[0].Node != e.SourceNode {
		t.Fatal("destination elected itself or copied parent", tasks, err)
	}
	for _, action := range []string{"acknowledge", "running", "result"} {
		r := WorkReport{Request: "remote-worker-" + action, Assignment: a.ID, Fence: a.Fence, Action: action}
		if action == "result" {
			r.Text = "Untrusted worker result, subject to source validation."
		}
		out, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, r)
		if err != nil {
			t.Fatal(err)
		}
		if action == "running" && out.Disposition != "start-once" {
			t.Fatal(out)
		}
		if action == "running" {
			old, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, r)
			if err != nil || !old.Replayed || old.Disposition != "historical" {
				t.Fatal(old, err)
			}
		}
		a = out.Assignment
	}
	report, err := h.s.ExchangePeerWork(testNode, scope, nil, "status", e, nil, nil)
	if err != nil || !report.Valid(e) || report.State != "reported" || report.StopEvidence != "" || !holdsCapacity(a) {
		t.Fatal(report, err)
	}
	if _, err = h.s.ConfirmWorkStopped(testNode, "owner", a.ID, *a.Worker, a.WorkerInstance, a.Fence, fixtureWorkCompletion(h, a)); err != nil {
		t.Fatal(err)
	}
	completed, err := h.s.ExchangePeerWork(testNode, scope, nil, "status", e, nil, nil)
	if err != nil || completed.State != "completed" || !completed.Valid(e) || completed.ExecutionAdmission {
		t.Fatal(completed, err)
	}
	// Incoming work has no destination-local original parent to notify or adopt.
	notices, err := h.s.PendingWorkResultNotices(testNode)
	if err != nil || len(notices) != 0 {
		t.Fatal(notices, err)
	}
	raw, _ := json.Marshal(completed)
	for _, private := range []string{"native_execution", "worktree", "invocation", "source-owner", "worker-two"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("receipt leaked private identity", private)
		}
	}
}

func TestPeerWorkAdmissionRejectsChangedOrUnqualifiedInputs(t *testing.T) {
	for _, reason := range []string{"scope-source", "destination-owner", "epoch", "worker", "offer", "context", "goal", "invocation", "broker", "remote", "capacity", "unknown-metric"} {
		t.Run(reason, func(t *testing.T) {
			h, e, scope, o := peerAdmissionFixture(t)
			proof, hardware := fixtureWorkerProof(h, o), workHardware(h.now)
			switch reason {
			case "scope-source":
				scope.Node = strings.Repeat("f", 32)
			case "destination-owner":
				scope.ReceiverOwner = "foreign"
			case "epoch":
				e.DestinationEpoch = strings.Repeat("f", 32)
			case "worker":
				e.Worker.Incarnation = strings.Repeat("f", 32)
			case "offer":
				e.OfferRevision++
			case "context":
				e.Spec.ContextDigest = strings.Repeat("f", 64)
			case "goal":
				n := *proof.Native
				n.Task = "goal:999"
				proof.Native = &n
			case "invocation":
				proof.Invocation = strings.Repeat("f", 32)
			case "broker":
				proof.BrokerRun++
			case "remote":
				proof.Local = false
			case "capacity":
				e.Spec.Needs.CPUMillis = 5000
			case "unknown-metric":
				hardware.Memory.Available.Value = nil
			}
			out, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware)
			if reason == "epoch" {
				if err != nil || out.State != "history-changed" || !out.Valid(e) {
					t.Fatal(out, err)
				}
			} else if err == nil {
				t.Fatal("invalid admission accepted", reason, out)
			}
			view, err := h.s.WorkInventory(testNode, "owner", "", "", 100)
			if err != nil || len(view.Assignments) != 0 {
				t.Fatal("failed admission retained capacity", view, err)
			}
		})
	}
}

func TestPeerWorkRetransmissionCannotChangeScopeOrSourceHistory(t *testing.T) {
	h, e, scope, o := peerAdmissionFixture(t)
	proof, hardware := fixtureWorkerProof(h, o), workHardware(h.now)
	if _, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"scope", "history", "worker", "offer"} {
		changed := e
		switch kind {
		case "scope":
			changed.Spec.Scope = "Different scope"
		case "history":
			changed.SourceEpoch = strings.Repeat("f", 32)
		case "worker":
			changed.Worker = h.inputs[0].Ref
		case "offer":
			changed.OfferRevision++
		}
		if _, err := h.s.ExchangePeerWork(testNode, scope, nil, "admit", changed, nil, nil); err == nil {
			t.Fatal("changed retained assignment accepted", kind)
		}
	}
}

func TestPeerWorkAdmissionNeedsExplicitMatchingRemoteProjectAuthority(t *testing.T) {
	for _, pin := range []string{"", testNode, strings.Repeat("f", 32)} {
		h, e, scope, o := peerAdmissionFixture(t, pin)
		proof, hardware := fixtureWorkerProof(h, o), workHardware(h.now)
		if _, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware); err != ErrTaskAuthority {
			t.Fatal("unrelated/missing authority accepted remote work", pin, err)
		}
	}
}

func TestConcurrentPeerAdmissionAccountsForAllDestinationCapacity(t *testing.T) {
	h, first, scope, o := peerAdmissionFixture(t)
	secondOffer := offerFixture(t, h, 0)
	second := first
	second.Worker = secondOffer.Worker
	second.OfferRevision = secondOffer.Revision
	second.Spec.Key = "other-independent-unit"
	second.Assignment = workID(second.SourceOwner, second.Project, second.Spec.Parent, second.Spec.Key)
	first.Spec.Needs.CPUMillis = 3000
	second.Spec.Needs.CPUMillis = 3000
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i, e := range []PeerWorkEnvelope{first, second} {
		offer := []WorkOffer{o, secondOffer}[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			proof, hardware := fixtureWorkerProof(h, offer), workHardware(h.now)
			_, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if err != ErrCapacity {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatal("oversubscribed destination", success)
	}
}

func TestPeerWorkReceiptCannotInventCompletionOrExecutionAdmission(t *testing.T) {
	h, e, scope, o := peerAdmissionFixture(t)
	proof, hardware := fixtureWorkerProof(h, o), workHardware(h.now)
	base, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware)
	if err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"valid", "start-permit", "hash", "assignment", "fence", "epoch", "reported", "completed", "unexpected-result", "unknown"} {
		r := base
		switch reason {
		case "start-permit":
			r.ExecutionAdmission = true
		case "hash":
			r.Hash = strings.Repeat("f", 64)
		case "assignment":
			r.Destination = strings.Repeat("f", 64)
		case "fence":
			r.Fence = 0
		case "epoch":
			r.Epoch = strings.Repeat("f", 32)
		case "reported":
			r.State = "reported"
			r.Result = "Untrusted report"
			r.Outcome = "result"
			r.StopEvidence = strings.Repeat("f", 64)
		case "completed":
			r.State = "completed"
			r.Result = "Untrusted report"
			r.Outcome = "result"
		case "unexpected-result":
			r.Result = "Not reported yet"
		case "unknown":
			r.State = "running-verified"
		}
		if r.Valid(e) != (reason == "valid") {
			t.Fatal(reason, r)
		}
	}
}
