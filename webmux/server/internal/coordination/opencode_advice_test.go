package coordination

import (
	"errors"
	"strings"
	"testing"
	"time"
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
}
