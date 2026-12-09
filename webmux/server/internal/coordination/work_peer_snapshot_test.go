package coordination

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPeerWorkOffersAreScopedCurrentAndContainNoInvocation(t *testing.T) {
	h := fixture(t) // No task authority: discovery must not elect one.
	for i := range h.inputs {
		h.inputs[i].ExecutionHost = testNode
		h.inputs[i].BrokerRun = 1
	}
	for _, i := range []int{0, 1, 2, 3} {
		offerFixture(t, h, i)
	}
	view, at, err := h.s.PeerWorkOffers(testNode, "owner", h.inputs[0].Project.ID, h.inputs)
	if err != nil || len(view.Offers) != 2 || view.Incomplete || !view.Valid(testNode, "owner", h.inputs[0].Project.ID, at) {
		t.Fatal(view, err)
	}
	raw, _ := json.Marshal(view)
	for _, private := range []string{"native_execution", "invocation_id", "worktree", "execution_instance", "worker-one", "foreign", "unrelated"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("private offer data leaked", private, string(raw))
		}
	}
	// Broker replacement is sufficient to withdraw the old offer; a cached
	// native qualification cannot authorize the new broker incarnation.
	h.inputs[1].Ref.Incarnation = strings.Repeat("c", 32)
	view, _, err = h.s.PeerWorkOffers(testNode, "owner", h.inputs[0].Project.ID, h.inputs)
	if err != nil || len(view.Offers) != 1 || view.Offers[0].Worker != h.inputs[0].Ref {
		t.Fatal(view, err)
	}
	h.inputs[0].BrokerRun++
	view, _, err = h.s.PeerWorkOffers(testNode, "owner", h.inputs[0].Project.ID, h.inputs)
	if err != nil || len(view.Offers) != 0 {
		t.Fatal("replaced provider retained old offer", view, err)
	}
	h.inputs[0].BrokerRun--
	h.now = h.now.Add(121 * time.Second)
	view, _, err = h.s.PeerWorkOffers(testNode, "owner", h.inputs[0].Project.ID, h.inputs)
	if err != nil || len(view.Offers) != 0 {
		t.Fatal("expired offer remained visible", view, err)
	}
}

func TestPeerWorkOffersExcludeReservedWorkersAndWorktrees(t *testing.T) {
	h, parent := workFixture(t)
	a := proposeFixture(t, h, parent, "peer-reserved-worker", workNeeds())
	o := offerFixture(t, h, 1)
	admitFixture(t, h, a, o)
	view, _, err := h.s.PeerWorkOffers(testNode, "owner", parent.Project, h.inputs)
	if err != nil || len(view.Offers) != 0 {
		t.Fatal("busy worker was advertised", view, err)
	}
}

func TestPeerWorkOfferPageIsExplicitlyIncomplete(t *testing.T) {
	h := fixture(t)
	for i := 0; i < 18; i++ {
		input := h.inputs[0]
		input.Ref.Session = fmt.Sprintf("offered-worker-%02d", i)
		input.Ref.Incarnation = fmt.Sprintf("%032x", 100+i)
		input.ExecutionHost, input.BrokerRun = testNode, 1
		p := *input.Project
		p.Worktree = fmt.Sprintf("/work/peer-%d", i)
		input.Project = &p
		h.inputs = append(h.inputs, input)
		if err := h.s.Sync(testNode, h.inputs); err != nil {
			t.Fatal(err)
		}
		token, err := h.s.Provision(testNode, input)
		if err != nil {
			t.Fatal(err)
		}
		o := fixtureWorkNative(input.Ref)
		_, err = h.s.OfferWork(testNode, token, h.inputs, WorkerContext{Invocation: strings.Repeat("a", 32), Native: o, Instance: strings.Repeat("d", 64), BrokerRun: 1, ObservedAt: h.now, ExpiresAt: h.now.Add(10 * time.Second), Local: true, ExecutionHost: testNode, Worktree: p.Worktree, Ref: input.Ref, Project: p.ID, ContextDigest: strings.Repeat("e", 64)}, true, 120)
		if err != nil {
			t.Fatal(err)
		}
	}
	view, _, err := h.s.PeerWorkOffers(testNode, "owner", h.inputs[0].Project.ID, h.inputs)
	if err != nil || len(view.Offers) != 16 || !view.Incomplete {
		t.Fatal(view, err)
	}
}

func TestPeerWorkSnapshotRejectsForgedAuthorityAndProjection(t *testing.T) {
	h, _ := workFixture(t)
	offerFixture(t, h, 1)
	base, at, err := h.s.PeerWorkOffers(testNode, "owner", h.inputs[0].Project.ID, h.inputs)
	if err != nil || len(base.Offers) != 1 {
		t.Fatal(base, err)
	}
	for _, reason := range []string{"valid", "permit", "owner", "node", "project", "digest", "revision", "expired", "duration", "duplicate"} {
		t.Run(reason, func(t *testing.T) {
			v := base
			v.Offers = append([]PeerWorkOffer{}, base.Offers...)
			switch reason {
			case "permit":
				v.ExecutionAdmission = true
			case "owner":
				v.Offers[0].Worker.Owner = "foreign"
			case "node":
				v.Offers[0].Worker.Node = strings.Repeat("c", 32)
			case "project":
				v.Offers[0].Project = "other"
			case "digest":
				v.Offers[0].Context = "not-a-digest"
			case "revision":
				v.Offers[0].Revision = 0
			case "expired":
				v.Offers[0].Expires = at
			case "duration":
				v.Offers[0].Expires = at.Add(121 * time.Second)
			case "duplicate":
				v.Offers = append(v.Offers, v.Offers[0])
			}
			if v.Valid(testNode, "owner", h.inputs[0].Project.ID, at) != (reason == "valid") {
				t.Fatal(reason, v)
			}
		})
	}
}
