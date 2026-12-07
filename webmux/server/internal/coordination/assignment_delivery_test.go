package coordination

import (
	"strings"
	"testing"
)

func TestWorkDeliveryProjectionPreservesCapacityAndOwnerIsolation(t *testing.T) {
	h, parent := workFixture(t)
	a := proposeFixture(t, h, parent, "delivery", workNeeds())
	offer := offerFixture(t, h, 1)
	a = admitFixture(t, h, a, offer)
	input := "Exact retained work notification"
	bound, err := h.s.PrepareWorkDelivery(testNode, "owner", a.ID, a.Fence, *a.Native, input)
	if err != nil || bound.DeliveryInput != input {
		t.Fatal(bound, err)
	}
	again, err := h.s.PrepareWorkDelivery(testNode, "owner", a.ID, a.Fence, *a.Native, "A changed instruction after restart")
	if err != nil || again.DeliveryInput != input {
		t.Fatal("retry replaced bound input", again, err)
	}
	if _, err = h.s.WorkAssignment(testNode, "foreign", a.ID); err == nil {
		t.Fatal("foreign retained work read")
	}
	pending, err := h.s.PendingOwnerWork(testNode, "owner")
	if err != nil || len(pending) != 1 {
		t.Fatal(pending, err)
	}
	foreign, err := h.s.PendingOwnerWork(testNode, "foreign")
	if err != nil || len(foreign) != 0 {
		t.Fatal("foreign pending work", foreign, err)
	}
	native := *a.Native
	native.Task = "goal:999"
	if _, err = h.s.RecordWorkDelivery(testNode, "owner", a.ID, a.Fence, native, "acknowledged", strings.Repeat("d", 64)); err == nil {
		t.Fatal("replacement native goal retained receipt")
	}
	for _, outcome := range []string{"uncertain", "acknowledged", "uncertain"} {
		result, err := h.s.RecordWorkDelivery(testNode, "owner", a.ID, a.Fence, *a.Native, outcome, strings.Repeat("d", 64))
		if err != nil || result.State != "admitted" || !holdsCapacity(result) || result.StopEvidence != "" {
			t.Fatal(result, err)
		}
		if outcome == "uncertain" && result.DeliveryState == "acknowledged" {
			break
		}
	}
	pending, err = h.s.PendingOwnerWork(testNode, "owner")
	if err != nil || len(pending) != 0 {
		t.Fatal("acknowledged delivery stayed pending", pending, err)
	}
	a2 := proposeFixture(t, h, parent, "another-work-unit", workNeeds())
	if _, err = h.s.AdmitWork(testNode, "owner", a2.ID, offer.Worker, offer.Revision, h.inputs, fixtureWorkerProof(h, offer), workHardware(h.now)); err == nil {
		t.Fatal("notification released reserved worker")
	}
}
