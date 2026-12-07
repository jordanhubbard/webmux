package coordination

import (
	"errors"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func reportedWorkFixture(t *testing.T) (*harness, WorkAssignment) {
	t.Helper()
	h, parent := workFixture(t)
	offer := offerFixture(t, h, 1)
	a := admitFixture(t, h, proposeFixture(t, h, parent, "native-completion-boundary", workNeeds()), offer)
	proof := fixtureWorkerProof(h, offer)
	for _, action := range []string{"acknowledge", "running", "result"} {
		report := WorkReport{Request: "native-completion-" + action, Assignment: a.ID, Fence: a.Fence, Action: action}
		if action == "result" {
			report.Text = "Candidate result; original mandatory validation remains required."
		}
		result, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report)
		if err != nil {
			t.Fatal(err)
		}
		a = result.Assignment
	}
	return h, a
}

func TestWorkNativeCompletionBindsQuiescenceToExactExecution(t *testing.T) {
	h, a := reportedWorkFixture(t)
	for _, reason := range []string{"busy", "new-goal", "changed-scope", "new-daemon", "different-thread", "different-runtime", "project", "directory", "host", "stale", "future", "unbounded-age"} {
		p := fixtureWorkCompletion(h, a)
		switch reason {
		case "busy":
			p.Quiet = false
		case "new-goal":
			p.Native.Task = "goal:200"
		case "changed-scope":
			p.Native.Revision = strings.Repeat("a", 64)
		case "new-daemon":
			p.Native.Instance = strings.Repeat("a", 64)
		case "different-thread":
			p.Native.Session = "another-native-thread"
		case "different-runtime":
			p.Native.Runtime = "claude"
		case "project":
			p.Project = "other-project"
		case "directory":
			p.Worktree += "-replacement"
		case "host":
			p.ExecutionHost = "remote-node"
		case "stale":
			p.ObservedAt = h.now.Add(-time.Minute)
			p.ExpiresAt = p.ObservedAt.Add(10 * time.Second)
		case "future":
			p.ObservedAt = h.now.Add(6 * time.Second)
			p.ExpiresAt = p.ObservedAt.Add(10 * time.Second)
		case "unbounded-age":
			p.ExpiresAt = h.now.Add(time.Hour)
		}
		if _, err := h.s.ConfirmWorkStopped(testNode, "owner", a.ID, *a.Worker, a.WorkerInstance, a.Fence, p); !errors.Is(err, ErrAssignmentConflict) {
			t.Fatal(reason, err)
		}
	}
	pending, _, err := h.s.PendingWorkCompletion(testNode, "", 4)
	if err != nil || len(pending) != 1 || pending[0].State != "reported" || pending[0].StopEvidence != "" {
		t.Fatal("uncertain execution released", pending, err)
	}
	proof := fixtureWorkCompletion(h, a)
	done, err := h.s.ConfirmWorkStopped(testNode, "owner", a.ID, *a.Worker, a.WorkerInstance, a.Fence, proof)
	if err != nil || done.State != "completed" || done.StopEvidence == "" {
		t.Fatal(done, err)
	}
	pending, _, err = h.s.PendingWorkCompletion(testNode, "", 4)
	if err != nil || len(pending) != 0 {
		t.Fatal("completed work stayed in native completion queue", pending, err)
	}
}

func TestWorkAdmissionAndReportsCannotCrossNativeGoalBoundaries(t *testing.T) {
	h, parent := workFixture(t)
	a := proposeFixture(t, h, parent, "native-goal-boundary", workNeeds())
	offer := offerFixture(t, h, 1)
	proof := fixtureWorkerProof(h, offer)
	changed := *proof.Native
	changed.Task = "goal:200"
	proof.Native = &changed
	if _, err := h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, proof, workHardware(h.now)); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("new goal inherited offer", err)
	}
	a = admitFixture(t, h, a, offer)
	report := WorkReport{Request: "original-native-goal-ack", Assignment: a.ID, Fence: a.Fence, Action: "acknowledge"}
	current := fixtureWorkerProof(h, offer)
	if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &current, report); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &proof, report); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal("new goal inherited prior receipt", err)
	}
}

func TestMetadataOnlyAvailabilityCannotAdmitExecution(t *testing.T) {
	h, parent := workFixture(t)
	a := proposeFixture(t, h, parent, "metadata-only", workNeeds())
	proof := fixtureWorkerProof(h, offerFixture(t, h, 1))
	proof.Native = nil
	offer, err := h.s.OfferWork(testNode, h.tokens[1], h.inputs, proof, true, 120)
	if err != nil {
		t.Fatal(err)
	}
	if offer.NativeQualified || offer.NativeUnavailable == "" {
		t.Fatal("metadata-only readiness was unclear", offer)
	}
	_, offers, err := h.s.WorkCandidates(testNode, "owner", parent.Project, h.inputs)
	if err != nil || len(offers) != 0 {
		t.Fatal("unenrolled worker offered execution", offers, err)
	}
	if _, err = h.s.AdmitWork(testNode, "owner", a.ID, offer.Worker, offer.Revision, h.inputs, proof, workHardware(h.now)); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatal(err)
	}
}

func TestWorkCompletionQueueIsBoundedAndPreservesUnknownHistory(t *testing.T) {
	h, original := reportedWorkFixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, id := range []string{"0", "1", "2", "3", "4", "5"} {
			row := original
			row.ID = strings.Repeat(id, 64)
			if e := put(bucket(tx, "work_assignments"), row.ID, row); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	cursor := ""
	for {
		page, next, err := h.s.PendingWorkCompletion(testNode, cursor, 2)
		if err != nil || len(page) > 2 {
			t.Fatal(page, err)
		}
		for _, a := range page {
			if ids[a.ID] {
				t.Fatal("queue repeated", a.ID)
			}
			ids[a.ID] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(ids) != 7 {
		t.Fatal("queue lost work", ids)
	}
	if err = db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket([]byte("work_reports")) }); err != nil {
		t.Fatal(err)
	}
	if _, _, err = h.s.PendingWorkCompletion(testNode, "", 4); err == nil {
		t.Fatal("missing history treated as an empty queue")
	}
}
