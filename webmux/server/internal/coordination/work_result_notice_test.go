package coordination

import (
	"reflect"
	"strings"
	"testing"
)

func TestSourceResultNoticeBindsNativeCompletionAndOriginalCustody(t *testing.T) {
	for _, reason := range []string{"valid", "unconfirmed", "other-owner", "goal", "revision", "worktree", "digest", "accepted"} {
		t.Run(reason, func(t *testing.T) {
			h, parent, native, caller, a := sourceResultFixture(t)
			if reason != "unconfirmed" {
				var err error
				a, err = h.s.ConfirmWorkStopped(testNode, "owner", a.ID, *a.Worker, a.WorkerInstance, a.Fence, fixtureWorkCompletion(h, a))
				if err != nil {
					t.Fatal(err)
				}
			}
			text, resultDigest, err := WorkResultNotification(a)
			if reason == "unconfirmed" {
				if err == nil {
					t.Fatal("report alone generated a notice")
				}
				return
			}
			if err != nil || strings.Contains(text, a.Result) {
				t.Fatal("worker result entered steering input", text, err)
			}
			owner := "owner"
			switch reason {
			case "other-owner":
				owner = "other"
			case "goal":
				native.NativeTask = "goal:999"
			case "revision":
				native.NativeRevision = strings.Repeat("f", 64)
			case "worktree":
				p := *native.Project
				p.Worktree += "-other"
				native.Project = &p
			case "digest":
				resultDigest = strings.Repeat("f", 64)
			case "accepted":
				_, err = h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, WorkResultDecision{Request: "accepted-before-notification", Key: a.Spec.Key, Digest: resultDigest, Decision: "accept", Evidence: "Independent source validation already finished."})
				if err != nil {
					t.Fatal(err)
				}
			}
			before := parent
			prepared, err := h.s.RecordWorkResultNotice(testNode, owner, a.ID, resultDigest, text, "prepared", "", native)
			if reason != "valid" {
				if err == nil {
					t.Fatal("invalid source/result accepted", prepared)
				}
				return
			}
			if err != nil || prepared.SourceNotice == nil || prepared.SourceNotice.State != "prepared" {
				t.Fatal(prepared, err)
			}
			if _, err = h.s.RecordWorkResultNotice(testNode, owner, a.ID, resultDigest, text+"changed", "prepared", "", native); err == nil {
				t.Fatal("changed notification input accepted")
			}
			for _, state := range []string{"uncertain", "acknowledged", "uncertain", "prepared"} {
				receipt := strings.Repeat("c", 64)
				if state == "prepared" {
					receipt = ""
				}
				prepared, err = h.s.RecordWorkResultNotice(testNode, owner, a.ID, resultDigest, text, state, receipt, native)
				if err != nil {
					t.Fatal(err)
				}
			}
			if prepared.SourceNotice.State != "acknowledged" || prepared.State != "completed" || prepared.Acceptance != nil || holdsCapacity(prepared) {
				t.Fatal(prepared)
			}
			pending, err := h.s.PendingWorkResultNotices(testNode)
			if err != nil || len(pending) != 0 {
				t.Fatal(pending, err)
			}
			rows, err := h.s.TaskInventory(testNode, owner, parent.Project, "", 100)
			if err != nil || len(rows.Tasks) != 1 || !reflect.DeepEqual(before, rows.Tasks[0]) {
				t.Fatal("notice mutated source task", rows, err)
			}
		})
	}
}

func TestSourceDecisionRacingNoticeReceiptKeepsAcknowledgement(t *testing.T) {
	h, parent, native, caller, a := sourceResultFixture(t)
	a, err := h.s.ConfirmWorkStopped(testNode, "owner", a.ID, *a.Worker, a.WorkerInstance, a.Fence, fixtureWorkCompletion(h, a))
	if err != nil {
		t.Fatal(err)
	}
	text, digest, err := WorkResultNotification(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.RecordWorkResultNotice(testNode, "owner", a.ID, digest, text, "prepared", "", native); err != nil {
		t.Fatal(err)
	}
	if _, err = h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, WorkResultDecision{Request: "source-decision-before-receipt", Key: a.Spec.Key, Digest: digest, Decision: "accept", Evidence: "Independent validation finished before notification receipt persisted."}); err != nil {
		t.Fatal(err)
	}
	current, err := h.s.RecordWorkResultNotice(testNode, "owner", a.ID, digest, text, "acknowledged", strings.Repeat("a", 64), native)
	if err != nil || current.SourceNotice.State != "acknowledged" || current.Acceptance == nil {
		t.Fatal(current, err)
	}
	if _, err = h.s.RecordWorkResultNotice(testNode, "owner", a.ID, digest, text, "prepared", "", native); err == nil {
		t.Fatal("accepted result permitted another notification preparation")
	}
}
