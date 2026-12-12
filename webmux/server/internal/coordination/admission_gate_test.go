package coordination

import (
	"errors"
	"strings"
	"testing"
)

func externalGate(_ string, _ *Binding, action string) error {
	if action == "release-claim" || action == "release-reservation" || action == "delivered" || action == "acknowledge" || action == "complete" {
		return nil
	}
	return ErrExternalAuthority
}

func TestAdmissionGateRefusesStandaloneAssignmentAndAllowsDrain(t *testing.T) {
	h, parent := workFixture(t)
	offer := offerFixture(t, h, 1)
	worker := fixtureWorkerProof(h, offer)
	admitted := admitFixture(t, h, proposeFixture(t, h, parent, "admitted-before-mac", workNeeds()), offer)
	pending := proposeFixture(t, h, parent, "proposed-before-mac", workNeeds())
	h.s.AdmissionGate = func(owner string, project *Binding, action string) error {
		if owner != parent.Owner || project == nil || project.ID != parent.Project || project.Repository == "" {
			t.Fatalf("wrong policy subject %q %+v for %s", owner, project, action)
		}
		return ErrExternalAuthority
	}
	if _, err := h.s.OfferWork(testNode, h.tokens[1], h.inputs, worker, true, 120); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("available offer crossed the authority boundary", err)
	}
	for _, key := range []string{pending.Spec.Key, "new-proposal"} {
		spec := pending.Spec
		spec.Key = key
		if _, err := h.s.ProposeWork(testNode, parent.Owner, spec); !errors.Is(err, ErrExternalAuthority) {
			t.Fatal("proposal crossed the authority boundary", key, err)
		}
	}
	for _, id := range []string{pending.ID, admitted.ID} {
		if _, err := h.s.AdmitWork(testNode, parent.Owner, id, offer.Worker, offer.Revision, h.inputs, worker, workHardware(h.now)); !errors.Is(err, ErrExternalAuthority) {
			t.Fatal("placement crossed the authority boundary", id, err)
		}
	}
	if _, err := h.s.PrepareWorkDelivery(testNode, admitted.Owner, admitted.ID, admitted.Fence, *admitted.Native, "send the assigned scope"); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("delivery crossed the authority boundary", err)
	}
	r := WorkReport{Request: "drain-ack", Assignment: admitted.ID, Fence: admitted.Fence, Action: "acknowledge"}
	if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &worker, r); err != nil {
		t.Fatal("existing assignment could not record acknowledgement", err)
	}
	r.Request, r.Action = "refused-start", "running"
	if result, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &worker, r); !errors.Is(err, ErrExternalAuthority) || result.Disposition != "" {
		t.Fatal("start-once crossed the authority boundary", result, err)
	}
	r.Request, r.Action, r.Text = "drain-failure", "failure", "Existing assignment stopped without starting."
	if result, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &worker, r); err != nil || result.Assignment.State != "reported" {
		t.Fatal("existing assignment could not drain", result, err)
	}
	if withdrawn, err := h.s.OfferWork(testNode, h.tokens[1], h.inputs, worker, false, 120); err != nil || withdrawn.Available || withdrawn.Revision != offer.Revision+1 {
		t.Fatal("existing offer could not be withdrawn", withdrawn, err)
	}
}

func TestAdmissionGateKeepsAnEarlierStartReceiptHistorical(t *testing.T) {
	h, parent := workFixture(t)
	offer := offerFixture(t, h, 1)
	proof := fixtureWorkerProof(h, offer)
	a := admitFixture(t, h, proposeFixture(t, h, parent, "running-before-mac", workNeeds()), offer)
	report := WorkReport{Request: "original-ack", Assignment: a.ID, Fence: a.Fence, Action: "acknowledge"}
	if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report); err != nil {
		t.Fatal(err)
	}
	report.Request, report.Action = "original-start", "running"
	if result, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report); err != nil || result.Disposition != "start-once" {
		t.Fatal(result, err)
	}
	h.s.AdmissionGate = externalGate
	if historical, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report); err != nil || !historical.Replayed || historical.Disposition != "historical" {
		t.Fatal("start retry did not return historical evidence", historical, err)
	}
	report.Request, report.Action, report.Text = "retained-result", "result", "Original work completed before the owner switched authority."
	if result, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report); err != nil || result.Assignment.State != "reported" {
		t.Fatal("previously running assignment could not report its result", result, err)
	}
	if stopped, err := h.s.ConfirmWorkStopped(testNode, a.Owner, a.ID, *a.Worker, a.WorkerInstance, a.Fence, fixtureWorkCompletion(h, a)); err != nil || stopped.State != "completed" {
		t.Fatal("existing capacity could not be released by verified stop", stopped, err)
	}
}

func TestAdmissionGateRefusesPeerAssignmentWithoutErasingReceipts(t *testing.T) {
	h, e, scope, offer := peerAdmissionFixture(t)
	proof, hardware := fixtureWorkerProof(h, offer), workHardware(h.now)
	admitted, err := h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware)
	if err != nil || admitted.State != "admitted" {
		t.Fatal(admitted, err)
	}
	h.s.AdmissionGate = externalGate
	if _, err = h.s.PeerWorkOfferRecord(testNode, scope, e); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("retained destination offer crossed the authority boundary", err)
	}
	snapshot, _, err := h.s.PeerWorkOffers(testNode, scope.ReceiverOwner, e.Project, h.inputs)
	if err != nil || len(snapshot.Offers) != 0 {
		t.Fatal("peer advertised a standalone offer under MAC", snapshot, err)
	}
	if _, err = h.s.ExchangePeerWork(testNode, scope, nil, "admit", e, nil, nil); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("retried destination admission crossed the authority boundary", err)
	}
	historical, err := h.s.ExchangePeerWork(testNode, scope, nil, "status", e, nil, nil)
	if err != nil || historical.State != admitted.State || historical.Fence != admitted.Fence {
		t.Fatal("existing receipt disappeared", historical, err)
	}
	e.Spec.Key = "new-after-mac"
	e.Assignment = workID(e.SourceOwner, e.Project, e.Spec.Parent, e.Spec.Key)
	if _, err = h.s.ExchangePeerWork(testNode, scope, h.inputs, "admit", e, &proof, &hardware); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("new peer admission crossed the authority boundary", err)
	}
	cancelled, err := h.s.ExchangePeerWork(testNode, scope, nil, "cancel", e, nil, nil)
	if err != nil || cancelled.State != "cancelled" || !cancelled.Valid(e) {
		t.Fatal("never-admitted work could not be excluded", cancelled, err)
	}
}

func TestAdmissionGateRefusesRetainedPeerDispatch(t *testing.T) {
	h, a, scope, proof, native := peerDeliveryFixture(t)
	const turn, input = "observed-turn", "Send the independently assigned scope."
	dispatch, err := h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, turn, input)
	if err != nil {
		t.Fatal(err)
	}
	if allowed, err := h.s.BeginPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, dispatch.Dispatch.ID, turn); err != nil || !allowed {
		t.Fatal("original send claim absent", allowed, err)
	}
	h.s.AdmissionGate = externalGate
	if _, err := h.s.PreparePeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, turn, input); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("peer delivery prepared again", err)
	}
	if err := h.s.CheckPeerWorkDelivery(testNode, a.Owner, a.ID, scope, h.inputs, proof, native, dispatch.Dispatch.ID, turn); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("previous send claim still granted a native effect", err)
	}
	if err := h.s.RecordPeerWorkDeliveryReceipt(testNode, a.Owner, a.ID, scope, native, dispatch.Dispatch.ID, "acknowledged", strings.Repeat("e", 64)); err != nil {
		t.Fatal("existing native receipt could not reconcile", err)
	}
}

func TestAdmissionGateRefusesSourcePeerPlacementAndAttempt(t *testing.T) {
	h, _, native, proof, a, route, offer := sourcePeerFixture(t)
	selected, err := h.s.PreparePeerWork(testNode, a.Owner, a.ID, route, offer, native, proof)
	if err != nil {
		t.Fatal(err)
	}
	absent := sourcePeerReceipt(selected, "absent")
	h.s.AdmissionGate = externalGate
	if _, err = h.s.RecordPeerWorkReply(testNode, a.Owner, a.ID, route, absent); err != nil {
		t.Fatal("retained placement could not reconcile", err)
	}
	if _, err = h.s.PreparePeerWork(testNode, a.Owner, a.ID, route, offer, native, proof); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("retained source placement crossed the authority boundary", err)
	}
	if _, err = h.s.BeginPeerWorkAdmission(testNode, a.Owner, a.ID, route, selected.PeerExecution.Envelope.Hash(), native, proof); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("source admission retry crossed the authority boundary", err)
	}
}

func TestAdmissionGateRefusesNewResultNoticeAndKeepsEarlierEvidence(t *testing.T) {
	for _, existed := range []bool{false, true} {
		h, _, native, _, a := sourceResultFixture(t)
		a, err := h.s.ConfirmWorkStopped(testNode, a.Owner, a.ID, *a.Worker, a.WorkerInstance, a.Fence, fixtureWorkCompletion(h, a))
		if err != nil {
			t.Fatal(err)
		}
		text, digest, err := WorkResultNotification(a)
		if err != nil {
			t.Fatal(err)
		}
		if existed {
			if _, err = h.s.RecordWorkResultNotice(testNode, a.Owner, a.ID, digest, text, "prepared", "", native); err != nil {
				t.Fatal(err)
			}
		}
		h.s.AdmissionGate = externalGate
		if _, err = h.s.RecordWorkResultNotice(testNode, a.Owner, a.ID, digest, text, "prepared", "", native); !errors.Is(err, ErrExternalAuthority) {
			t.Fatal("new result notification crossed the authority boundary", existed, err)
		}
		if existed {
			recorded, err := h.s.RecordWorkResultNotice(testNode, a.Owner, a.ID, digest, text, "acknowledged", strings.Repeat("e", 64), native)
			if err != nil || recorded.SourceNotice == nil || recorded.SourceNotice.State != "acknowledged" {
				t.Fatal("earlier notification could not record its receipt", recorded.SourceNotice, err)
			}
		}
	}
}

func TestAdmissionGateRefusesNewAndCachedLocalGrantsButAllowsDrain(t *testing.T) {
	h := fixture(t)
	request := Request{ID: "gate-original-reserve", Action: "reserve", Resource: "node:" + testNode + ":heavy", LeaseSeconds: 120}
	original := h.execute(t, 0, request)
	claim := h.execute(t, 0, Request{ID: "gate-original-claim", Action: "claim", Kind: "task", Resource: "one", LeaseSeconds: 120})
	h.s.AdmissionGate = externalGate
	for _, operation := range []Request{request, {ID: "gate-new-reserve", Action: "reserve", Resource: request.Resource, LeaseSeconds: 120}, {ID: "gate-new-claim", Action: "claim", Kind: "task", Resource: "two", LeaseSeconds: 120}, {ID: "gate-renew-existing", Action: "renew-reservation", Resource: request.Resource, Record: original.Record, Fence: original.Fence, LeaseSeconds: 120}} {
		got, err := h.s.Execute(testNode, h.tokens[0], h.inputs, operation)
		if !errors.Is(err, ErrExternalAuthority) || got.Status != "" || got.Lease != nil {
			t.Fatal("standalone authority survived its admission gate", got, err)
		}
	}
	if got := h.execute(t, 0, Request{ID: "gate-drain-resource", Action: "release-reservation", Resource: request.Resource, Record: original.Record, Fence: original.Fence}); got.Status != "released" {
		t.Fatal(got)
	}
	h.execute(t, 0, Request{ID: "gate-drain-claim", Action: "release-claim", Record: claim.Record})
}

func TestAdmissionGateRefusesPeerReservationAdmitAndCurrentStatus(t *testing.T) {
	r := sharedFixture(t)
	request := Request{ID: "gate-peer-original", Action: "reserve", Resource: "node:" + r.node + ":heavy", LeaseSeconds: 120}
	intent, _ := submitShared(t, r, request)
	original, err := r.receiver.ExchangeReservation(r.node, r.scope, r.inputs, "admit", intent.Envelope)
	if err != nil || original.Result == nil || original.Result.Status != "reserved" {
		t.Fatal(original, err)
	}
	r.receiver.AdmissionGate = externalGate
	for _, operation := range []string{"status", "admit"} {
		got, err := r.receiver.ExchangeReservation(r.node, r.scope, r.inputs, operation, intent.Envelope)
		if !errors.Is(err, ErrExternalAuthority) || got.Current || got.Result != nil {
			t.Fatal("peer replay returned a current competing grant", got, err)
		}
	}
}

func TestAdmissionGateRefusesQueuedSharedAttemptAndCachedSourceLease(t *testing.T) {
	r := sharedFixture(t)
	request := Request{ID: "gate-queued-shared", Action: "reserve", Resource: "node:" + r.node + ":heavy", LeaseSeconds: 120}
	intent, _ := submitShared(t, r, request)
	applySharedFixture(t, r, intent, "admit")
	r.source.s.AdmissionGate = externalGate
	if allowed, err := r.source.s.BeginSharedAttempt(testNode, r.source.tokens[0], r.source.inputs, request); allowed || !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("queued reservation crossed authority boundary", allowed, err)
	}
	if _, result, err := r.source.s.SharedIntent(testNode, r.source.tokens[0], r.source.inputs, request); !errors.Is(err, ErrExternalAuthority) || result.Lease != nil {
		t.Fatal("cached source-side lease survived authority switch", result, err)
	}
}

func TestAdmissionGateRefusesQueuedAndInboundPeerMessages(t *testing.T) {
	r := remoteFixture(t)
	_, _, message := r.queue(t, "gate-queued-message")
	r.source.s.AdmissionGate = externalGate
	if allowed, err := r.source.s.BeginRemoteAttempt(testNode, message.ID, r.source.inputs); allowed || !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("queued message crossed authority boundary", allowed, err)
	}
	r.receiver.AdmissionGate = externalGate
	if result, err := r.receiver.Exchange(r.node, r.scope, r.inputs, "admit", message); !errors.Is(err, ErrExternalAuthority) || result.State != "" && result.State != "absent" {
		t.Fatal("new inbound message crossed authority boundary", result, err)
	}
}
