package coordination

import (
	"errors"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func TestOpenCodePermitBindsRetainedInputAndLeaseWithoutGrantingExecution(t *testing.T) {
	h := fixture(t)
	project := h.inputs[0].Project.ID
	external := false
	policy := func(owner string, binding *Binding, action string) error {
		if owner != "owner" || binding == nil || binding.ID != project || binding.Repository != h.inputs[0].Project.Repository {
			t.Fatalf("permit %s used the wrong repository subject: %q %+v", action, owner, binding)
		}
		if external {
			return ErrExternalAuthority
		}
		return nil
	}
	h.s.AdmissionGate = policy
	if _, err := h.s.PinTaskAuthority(testNode, "owner", project, testNode); err != nil {
		t.Fatal(err)
	}
	binding := OpenCodeAdviceBinding{Provider: h.inputs[0].Ref, Invocation: strings.Repeat("a", 32), Session: "ses_abcdef12345678", Generation: strings.Repeat("c", 32)}
	instance := strings.Repeat("b", 64)
	spec := TaskSpec{ScopeKind: "conversation_advice", Key: binding.SourceKey(), Scope: "Preserve the original OpenCode conversation and validation.", Original: Ref{Node: testNode, Owner: "owner", Session: "opencode:" + binding.Session, Incarnation: instance[:32]}, ExecutionHost: testNode, Transport: "native-opencode-advice", Runtime: "opencode", NativeSession: binding.Session, NativeIncarnation: instance, NativeTask: "conversation:" + binding.Session + ":" + instance, NativeRevision: "original-opencode-conversation"}
	subject := NativeTaskInput{ScopeKind: spec.ScopeKind, Runtime: "opencode", NativeSession: spec.NativeSession, NativeTask: spec.NativeTask, NativeRevision: spec.NativeRevision, NativeIncarnation: instance, MemberInput: MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: testNode, Project: h.inputs[0].Project}}
	result, err := h.s.ExecuteNativeTask(testNode, "owner", subject, TaskCommand{ID: "register-opencode-original", Action: "register", Project: project, Spec: &spec})
	if err != nil {
		t.Fatal(err)
	}
	task := result.Task
	execute := func(c TaskCommand) {
		t.Helper()
		r, e := h.s.ExecuteNativeTask(testNode, "owner", subject, c)
		if e != nil {
			t.Fatal(c.Action, e)
		}
		task = r.Task
	}
	execute(taskCommand(task, "opencode-controller-lease", "acquire"))
	text := "Retain the original task and use focused validation."
	prepare := taskCommand(task, "opencode-original-prepare", "prepare")
	prepare.Dispatch = &TaskDispatch{ID: "opencode-original-input", Action: "steer", InputDigest: digest([]byte(text)), AdviceText: text, OpenCode: &binding, Target: spec.Original}
	execute(prepare)
	begin := taskCommand(task, "opencode-original-begin", "begin-dispatch")
	begin.Record = prepare.Dispatch.ID
	execute(begin)
	claim := taskCommand(task, begin.ID, "begin-dispatch")
	claim.Record = begin.Record
	permit := OpenCodeDispatchPermit{Operation: "steer", Binding: binding, InputDigest: digest([]byte(text)), Command: claim}
	if err := h.s.CheckOpenCodeDispatchPermit(testNode, "owner", permit); err != nil {
		t.Fatal("live original claim refused", err)
	}
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	h.s.AdmissionGate = policy
	external = true
	if err := h.s.CheckOpenCodeDispatchPermit(testNode, "owner", permit); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("old native input permit crossed the backend boundary", err)
	}
	readback := permit
	readback.Operation = "receipt"
	if err := h.s.CheckOpenCodeDispatchPermit(testNode, "owner", readback); err != nil {
		t.Fatal("backend decision blocked existing receipt readback", err)
	}
	external = false
	for _, kind := range []string{"generation", "provider", "invocation", "input", "dispatch", "fence", "owner"} {
		p := permit
		owner := "owner"
		switch kind {
		case "generation":
			p.Binding.Generation = p.Binding.Session
		case "provider":
			p.Binding.Provider.Session = "another-provider"
		case "invocation":
			p.Binding.Invocation = strings.Repeat("f", 32)
		case "input":
			p.InputDigest = strings.Repeat("f", 64)
		case "dispatch":
			p.Command.Record = "another-dispatch"
		case "fence":
			p.Command.Fence++
		case "owner":
			owner = "foreign"
		}
		if h.s.CheckOpenCodeDispatchPermit(testNode, owner, p) == nil {
			t.Fatal("unbound permit accepted", kind)
		}
	}
	h.now = h.now.Add(31 * time.Second)
	if h.s.CheckOpenCodeDispatchPermit(testNode, "owner", permit) == nil {
		t.Fatal("expired lease allowed native input")
	}
	permit.Operation = "receipt"
	if err := h.s.CheckOpenCodeDispatchPermit(testNode, "owner", permit); err != nil {
		t.Fatal("expired lease blocked read-only reconciliation", err)
	}
	if task.ExecutionState != "conversation advice only; execution is not controlled" || task.Pending == nil {
		t.Fatal("permit conferred execution or released uncertainty", task)
	}
	delivery := adviceOutboxReceipt(task, *task.Pending)
	delivery.OpenCodeStep = "pending"
	task, err = h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, delivery)
	if err != nil || task.Pending != nil {
		t.Fatal("delivery retained exclusive steering state", err)
	}
	execute(taskCommand(task, "opencode-following-lease", "acquire"))
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	readRevision := func() int {
		t.Helper()
		var rev int
		if err := db.View(func(tx *bolt.Tx) error { rev = tx.ID(); return nil }); err != nil {
			t.Fatal(err)
		}
		return rev
	}
	originalRevision := readRevision()

	queue, err := h.s.PendingOpenCodeSteps(testNode)
	if err != nil || len(queue) != 1 || queue[0].Dispatch.OpenCodeStep != "pending" || queue[0].Task.Revision != task.Revision {
		t.Fatal("pending outcome disappeared across database reopen", len(queue), err)
	}
	if originalRevision != readRevision() {
		t.Fatal("step polling wrote to the shared coordination ledger")
	}

	if err := h.s.CheckOpenCodeDispatchPermit(testNode, "owner", permit); err != nil {
		t.Fatal("new lease blocked read-only reconciliation", err)
	}
	permit.Operation = "steer"
	if h.s.CheckOpenCodeDispatchPermit(testNode, "owner", permit) == nil {
		t.Fatal("delivery retained its original native write authority")
	}
	evidence := strings.Repeat("d", 64)
	if err := h.s.SettleOpenCodeStep(testNode, queue[0], "failed", evidence); err != nil {
		t.Fatal(err)
	}
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	audit, err := h.s.PendingOpenCodeSteps(testNode)
	if err != nil || len(audit) != 1 || audit[0].Dispatch.OpenCodeStep != "failed" ||
		audit[0].Dispatch.State != "acknowledged" || audit[0].Dispatch.OpenCodeStepDigest != evidence ||
		audit[0].Task.Custodian != task.Custodian || audit[0].Task.Revision != task.Revision {
		t.Fatal("failed step lost its independent audit obligation", len(audit), err)
	}
	if err := h.s.ConfirmOpenCodeStepAudit(testNode, audit[0]); err != nil {
		t.Fatal(err)
	}
	queue, err = h.s.PendingOpenCodeSteps(testNode)
	if err != nil || len(queue) != 0 {
		t.Fatal("audited outcome still queued", len(queue), err)
	}
	_, retained, err := h.s.NativeTaskRecord(testNode, "owner", task.Project, task.Spec, delivery.Dispatch)
	if err != nil || retained == nil || retained.OpenCodeStep != "failed" || retained.Receipt != delivery.Operation {
		t.Fatal("audited outcome lost retained receipt", retained, err)
	}

}
