package coordination

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLocalWorkCustodyIsolationAndExplicitReceipts(t *testing.T) {
	h, original := taskFixture(t)
	message := h.execute(t, 1, Request{ID: "local-worker-inbox", Action: "message", Kind: "handoff", Target: &h.inputs[0].Ref, Text: "Read this; it grants no execution."})
	claim := h.execute(t, 0, Request{ID: "local-worker-claim", Action: "claim", Kind: "file", Resource: "owned.go"})
	reservation := h.execute(t, 0, Request{ID: "local-worker-resource", Action: "reserve", Resource: "node:" + testNode + ":heavy"})
	h.execute(t, 1, Request{ID: "other-worker-claim", Action: "claim", Kind: "file", Resource: "private.go"})
	view, err := h.s.LocalWork(testNode, h.tokens[0], h.inputs, 0)
	if err != nil || len(view.RetainedTasks) != 1 || view.RetainedTasks[0].ID != original.ID || view.RetainedTasks[0].Scope != original.Spec.Scope || view.ExecutionAdmission {
		t.Fatal("lost original scope or invented admission", view, err)
	}
	if len(view.LegacyClaims) != 1 || view.LegacyClaims[0].ID != claim.Record || len(view.LegacyReservations) != 1 || view.LegacyReservations[0].ID != reservation.Record {
		t.Fatal("legacy obligations hidden or another worker exposed", view)
	}
	for _, item := range view.Inbox {
		if item.State != "admitted" || item.To != h.inputs[0].Ref {
			t.Fatal("read changed receipt or exposed another inbox", item)
		}
	}
	for _, who := range []int{1, 2, 3} {
		other, err := h.s.LocalWork(testNode, h.tokens[who], h.inputs, 0)
		if err != nil || len(other.RetainedTasks) != 0 || len(other.LegacyReservations) != 0 {
			t.Fatal("another session borrowed custody", who, other, err)
		}
	}
	for _, action := range []string{"delivered", "acknowledge", "complete"} {
		report, err := (WorkerReport{ID: "worker-receipt-" + action, Action: action, Record: message.Record}).Request()
		if err != nil || h.execute(t, 0, report).Status != "recorded" {
			t.Fatal(action, err)
		}
	}
	status, _ := (WorkerReport{ID: "worker-progress-one", Action: "work", Text: "Tests passed; awaiting human approval"}).Request()
	first := h.execute(t, 0, status)
	if repeat := h.execute(t, 0, status); !reflect.DeepEqual(repeat, first) {
		t.Fatal("report retry changed receipt", repeat, first)
	}
	view, err = h.s.LocalWork(testNode, h.tokens[0], h.inputs, view.NextCursor)
	if err != nil || len(view.Inbox) != 0 || view.Self.Task != status.Text || view.RetainedTasks[0].ExecutionState != original.ExecutionState {
		t.Fatal("report invented execution completion or cursor replayed", view, err)
	}
	// Receipt and self-report survive restart; they are still not task completion.
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	t.Cleanup(func() { _ = h.s.Close() })
	view, err = h.s.LocalWork(testNode, h.tokens[0], h.inputs, 0)
	if err != nil || view.Self.Task != status.Text || view.RetainedTasks[0].ExecutionState != original.ExecutionState {
		t.Fatal("restart lost custody or progress", view, err)
	}
	h.now = h.now.Add(10 * time.Minute)
	view, err = h.s.LocalWork(testNode, h.tokens[0], h.inputs, 0)
	if err != nil || len(view.LegacyReservations) != 1 || !view.LegacyReservations[0].Expires.Before(h.now) || view.ExecutionAdmission {
		t.Fatal("expiry hid old obligations or granted execution", view, err)
	}
	raw, _ := json.Marshal(view)
	for _, forbidden := range []string{"steering_lease", "pending_dispatch", "provider", "capability", "private.go"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatal("private/global field exposed", forbidden)
		}
	}
}

func TestLocalWorkRefusesOldIncarnationDisabledAndForgedReports(t *testing.T) {
	h := fixture(t)
	for _, report := range []WorkerReport{
		{ID: "cannot-acquire", Action: "reserve"}, {ID: "cannot-claim", Action: "claim"},
		{ID: "cannot-transfer", Action: "handoff"}, {ID: "cannot-complete-job", Action: "completed"},
		{ID: "malformed-report", Action: "work", Text: "ok", Record: strings.Repeat("a", 64)},
		{ID: "malformed-receipt", Action: "complete", Text: "done", Record: strings.Repeat("a", 64)},
	} {
		if _, err := report.Request(); !errors.Is(err, ErrInvalid) {
			t.Fatal("forged report admitted", report, err)
		}
	}
	if err := h.s.SetEnabled(testNode, false); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.LocalWork(testNode, h.tokens[0], h.inputs, 0); !errors.Is(err, ErrDisabled) {
		t.Fatal(err)
	}
	if err := h.s.SetEnabled(testNode, true); err != nil {
		t.Fatal(err)
	}
	h.inputs[0].Ref.Incarnation = strings.Repeat("e", 32)
	if _, err := h.s.LocalWork(testNode, h.tokens[0], h.inputs, 0); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("old incarnation authorized", err)
	}
}
