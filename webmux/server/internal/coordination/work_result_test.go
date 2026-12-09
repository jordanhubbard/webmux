package coordination

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sourceResultFixture(t *testing.T) (*harness, CoordinatorTask, NativeTaskInput, WorkerContext, WorkAssignment) {
	t.Helper()
	h, parent, native, context := nativeWorkParentFixture(t)
	for i := 0; i < 2; i++ {
		h.inputs[i].ExecutionHost = testNode
		h.inputs[i].BrokerRun = 1
	}
	caller := context
	caller.Ref = h.inputs[0].Ref
	caller.Instance = strings.Repeat("a", 64)
	caller.Invocation = strings.Repeat("b", 32)
	caller.BrokerRun = 1
	caller.Native = &WorkNativeIdentity{Runtime: native.Runtime, Session: native.NativeSession, Task: native.NativeTask, Revision: native.NativeRevision, Instance: native.NativeIncarnation}
	a, err := h.s.RequestNativeWork(testNode, h.tokens[0], h.inputs, caller, WorkSpec{Key: "own-result", Parent: parent.ID, Scope: "Independently verify the immutable input; preserve validation.", ContextDigest: context.ContextDigest, Needs: workNeeds()}, native, context)
	if err != nil {
		t.Fatal(err)
	}
	offer := offerFixture(t, h, 1)
	a = admitFixture(t, h, a, offer)
	worker := fixtureWorkerProof(h, offer)
	for _, action := range []string{"acknowledge", "running", "result"} {
		report := WorkReport{Request: "worker-result-" + action, Assignment: a.ID, Fence: a.Fence, Action: action}
		if action == "result" {
			report.Text = "The requested result and validation evidence."
		}
		result, e := h.s.ReportWork(testNode, h.tokens[1], h.inputs, &worker, report)
		if e != nil {
			t.Fatal(e)
		}
		a = result.Assignment
	}
	return h, parent, native, caller, a
}
func TestSourceWorkResultSeparatesReportCompletionAndAcceptance(t *testing.T) {
	h, parent, native, caller, a := sourceResultFixture(t)
	read := func() WorkSourceResult {
		t.Helper()
		v, e := h.s.SourceWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, a.Spec.Key)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	provisional := read()
	if provisional.NativeStopped || provisional.ExecutionAdmission || provisional.Result != a.Result || provisional.Acceptance != nil {
		t.Fatal(provisional)
	}
	decision := WorkResultDecision{Request: "source-validate-result", Key: a.Spec.Key, Digest: provisional.Digest, Decision: "accept", Evidence: "Compared the immutable input and independently reran the required check."}
	if _, e := h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, decision); e == nil {
		t.Fatal("worker report was accepted as independent completion")
	}
	stopped, e := h.s.ConfirmWorkStopped(testNode, "owner", a.ID, *a.Worker, a.WorkerInstance, a.Fence, fixtureWorkCompletion(h, a))
	if e != nil {
		t.Fatal(e)
	}
	result := read()
	if !result.NativeStopped || result.Digest == provisional.Digest || result.Acceptance != nil || holdsCapacity(stopped) {
		t.Fatal(result)
	}
	if _, e = h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, decision); e == nil {
		t.Fatal("stale provisional result digest was accepted")
	}
	decision.Digest = result.Digest
	accepted, e := h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, decision)
	if e != nil || accepted.Replayed || accepted.Acceptance == nil || accepted.Acceptance.Decision != "accept" || accepted.ExecutionAdmission {
		t.Fatal(accepted, e)
	}
	repeat, e := h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, decision)
	if e != nil || !repeat.Replayed || !reflect.DeepEqual(accepted.Acceptance, repeat.Acceptance) {
		t.Fatal(repeat, e)
	}
	decision.Evidence = "Different evidence under the same request"
	if _, e = h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, decision); e == nil {
		t.Fatal("changed retry was accepted")
	}
	decision.Request = "source-reject-after-review"
	decision.Decision = "reject"
	rejected, e := h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, caller, native, parent.ID, decision)
	if e != nil || rejected.Acceptance.Decision != "reject" {
		t.Fatal(rejected, e)
	}
	if current := read(); current.Acceptance.Decision != "reject" || current.State != "completed" {
		t.Fatal("decision changed native execution state", current)
	}
	rows, e := h.s.TaskInventory(testNode, "owner", parent.Project, "", 100)
	if e != nil || len(rows.Tasks) != 1 || !reflect.DeepEqual(rows.Tasks[0], parent) {
		t.Fatal("source decision changed parent", rows, e)
	}
	data, _ := json.Marshal(rejected)
	for _, field := range []string{"worker", "native_session", "owner", "worktree", "execution_host", "parent_scope"} {
		if strings.Contains(string(data), `"`+field+`"`) {
			t.Fatal("source result leaked placement inventory", field)
		}
	}
}
func TestSourceResultRetriesRecheckCurrentGoalAndCaller(t *testing.T) {
	for _, reason := range []string{"valid", "context-advanced", "other-capability", "goal", "revision", "directory", "stale", "broker", "remote", "unknown-key", "rebound-daemon"} {
		t.Run(reason, func(t *testing.T) {
			h, parent, native, p, a := sourceResultFixture(t)
			if _, e := h.s.ConfirmWorkStopped(testNode, "owner", a.ID, *a.Worker, a.WorkerInstance, a.Fence, fixtureWorkCompletion(h, a)); e != nil {
				t.Fatal(e)
			}
			initial, e := h.s.SourceWorkResult(testNode, h.tokens[0], h.inputs, p, native, parent.ID, a.Spec.Key)
			if e != nil {
				t.Fatal(e)
			}
			d := WorkResultDecision{Request: "source-accept-once", Key: a.Spec.Key, Digest: initial.Digest, Decision: "accept", Evidence: "Source independently validated the result."}
			if _, e = h.s.DecideWorkResult(testNode, h.tokens[0], h.inputs, p, native, parent.ID, d); e != nil {
				t.Fatal(e)
			}
			token := h.tokens[0]
			n := *p.Native
			p.Native = &n
			switch reason {
			case "context-advanced":
				p.ContextDigest = strings.Repeat("f", 64)
			case "other-capability":
				token = h.tokens[1]
			case "goal":
				native.NativeTask = "goal:replacement"
				p.Native.Task = native.NativeTask
			case "revision":
				native.NativeRevision = "changed-scope"
				p.Native.Revision = native.NativeRevision
			case "directory":
				p.Worktree += "-other"
			case "stale":
				p.ObservedAt = h.now.Add(-time.Minute)
				p.ExpiresAt = p.ObservedAt.Add(10 * time.Second)
			case "broker":
				h.inputs[0].BrokerRun++
			case "remote":
				p.Local = false
			case "unknown-key":
				d.Key = "another-unit"
			case "rebound-daemon":
				native.NativeIncarnation = strings.Repeat("c", 64)
				native.Ref.Incarnation = strings.Repeat("c", 32)
				p.Native.Instance = native.NativeIncarnation
				spec := parent.Spec
				spec.NativeIncarnation = native.NativeIncarnation
				spec.Original = native.Ref
				if _, err := h.s.RefreshNativeTaskRecord(testNode, "owner", native, spec); err != nil {
					t.Fatal(err)
				}
			}
			_, e = h.s.DecideWorkResult(testNode, token, h.inputs, p, native, parent.ID, d)
			if reason == "valid" || reason == "context-advanced" || reason == "rebound-daemon" {
				if e != nil {
					t.Fatal("legitimate source cannot consume result", e)
				}
			} else if e == nil {
				t.Fatal("replacement caller inherited result decision")
			}
		})
	}
}
