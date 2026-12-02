package coordination

import (
	"errors"
	"testing"
)

func ownerMessage(id, text string, target Ref) Request {
	return Request{ID: id, Action: "message", Kind: "message", Text: text, Target: &target}
}

func TestSendFromOwnerDeliversToInboxAndIsIdempotent(t *testing.T) {
	h := fixture(t)
	target := h.inputs[0].Ref
	res, msg, err := h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-001", "please rebase", target))
	if err != nil || res.Status != "admitted" || res.Record == "" {
		t.Fatalf("send = %+v, %v", res, err)
	}
	if msg.From.Session != ExternalSessionID || msg.To != target {
		t.Fatalf("message = %+v", msg)
	}
	again, _, err := h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-001", "please rebase", target))
	if err != nil || again.Record != res.Record {
		t.Fatalf("retry = %+v, %v", again, err)
	}
	if _, _, err = h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-001", "different", target)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("changed retry error = %v", err)
	}
	view := h.view(t, 0)
	var got []Message
	for _, m := range view.Inbox {
		if m.Kind == "message" {
			got = append(got, m)
		}
	}
	if len(got) != 1 || got[0].Text != "please rebase" || got[0].State != "admitted" {
		t.Fatalf("inbox = %+v", view.Inbox)
	}
	// The recipient can advance receipt state like any peer message.
	if r := h.execute(t, 0, Request{ID: "ack-req-0001", Action: "delivered", Record: res.Record}); r.Status != "recorded" || r.State != "delivered" {
		t.Fatalf("receipt = %+v", r)
	}
	for _, m := range h.view(t, 1).Inbox {
		if m.Kind == "message" {
			t.Fatalf("another session saw the message: %+v", m)
		}
	}
}

func TestSendFromOwnerRefusals(t *testing.T) {
	h := fixture(t)
	foreign := h.inputs[3].Ref
	if _, _, err := h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-002", "hi", foreign)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("other account's session error = %v", err)
	}
	if _, _, err := h.s.SendFromOwner(testNode, "owner", h.inputs, Request{ID: "ext-req-003", Action: "work", Text: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-message action error = %v", err)
	}
	missing := Ref{testNode, "owner", "gone", h.inputs[0].Ref.Incarnation}
	if res, _, err := h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-004", "hi", missing)); err != nil || res.Status != "recipient-unavailable" {
		t.Fatalf("unknown recipient = %+v, %v", res, err)
	}
	if _, _, err := h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-005", "bad\x00text", h.inputs[0].Ref)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("control character error = %v", err)
	}
	if err := h.s.SetEnabled(testNode, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-007", "hi", h.inputs[0].Ref)); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled error = %v", err)
	}
}

// An owner message addresses a session by (node, session); the recipient needs
// no project binding to receive it or to advance its receipt.
func TestSendFromOwnerToSessionWithoutProject(t *testing.T) {
	h := fixture(t)
	h.inputs[0].Project = nil
	target := h.inputs[0].Ref
	res, _, err := h.s.SendFromOwner(testNode, "owner", h.inputs, ownerMessage("ext-req-010", "no project here", target))
	if err != nil || res.Status != "admitted" {
		t.Fatalf("send = %+v, %v", res, err)
	}
	found := false
	for _, m := range h.view(t, 0).Inbox {
		found = found || m.Text == "no project here"
	}
	if !found {
		t.Fatal("projectless recipient does not see the owner message")
	}
	if r := h.execute(t, 0, Request{ID: "ack-req-0010", Action: "delivered", Record: res.Record}); r.Status != "recorded" || r.State != "delivered" {
		t.Fatalf("receipt = %+v", r)
	}
	for _, m := range h.view(t, 1).Inbox {
		if m.Text == "no project here" {
			t.Fatal("another session saw it")
		}
	}
}
