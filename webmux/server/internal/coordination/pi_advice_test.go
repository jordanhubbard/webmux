package coordination

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPiPermitBindsRetainedInputAndLeaseWithoutGrantingExecution(t *testing.T) {
	h := fixture(t)
	project := h.inputs[0].Project.ID
	external := false
	h.s.AdmissionGate = func(owner string, binding *Binding, action string) error {
		if owner != "owner" || binding == nil || binding.ID != project || binding.Repository != h.inputs[0].Project.Repository {
			t.Fatalf("permit %s used the wrong repository subject: %q %+v", action, owner, binding)
		}
		if external {
			return ErrExternalAuthority
		}
		return nil
	}
	if _, err := h.s.PinTaskAuthority(testNode, "owner", project, testNode); err != nil {
		t.Fatal(err)
	}
	binding := PiAdviceBinding{Provider: h.inputs[0].Ref, Invocation: strings.Repeat("a", 32), Session: "a2530ae1-5803-4d2b-83f3-bdbfa19e022b", Generation: "b2530ae1-5803-4d2b-83f3-bdbfa19e022b", Run: "c2530ae1-5803-4d2b-83f3-bdbfa19e022b"}
	instance := strings.Repeat("b", 64)
	spec := TaskSpec{ScopeKind: "conversation_advice", Key: binding.SourceKey(), Scope: "Preserve the original Pi conversation and validation.", Original: Ref{Node: testNode, Owner: "owner", Session: "pi:" + binding.Session, Incarnation: instance[:32]}, ExecutionHost: testNode, Transport: "native-pi-advice", Runtime: "pi", NativeSession: binding.Session, NativeIncarnation: instance, NativeTask: "conversation:" + binding.Session + ":" + instance, NativeRevision: "original-pi-conversation"}
	subject := NativeTaskInput{ScopeKind: spec.ScopeKind, Runtime: "pi", NativeSession: spec.NativeSession, NativeTask: spec.NativeTask, NativeRevision: spec.NativeRevision, NativeIncarnation: instance, MemberInput: MemberInput{Ref: spec.Original, Active: true, Transport: spec.Transport, ExecutionHost: testNode, Project: h.inputs[0].Project}}
	result, err := h.s.ExecuteNativeTask(testNode, "owner", subject, TaskCommand{ID: "register-pi-original", Action: "register", Project: project, Spec: &spec})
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
	execute(taskCommand(task, "pi-controller-lease", "acquire"))
	text := "Retain the original task and use focused validation."
	prepare := taskCommand(task, "pi-original-prepare", "prepare")
	prepare.Dispatch = &TaskDispatch{ID: "pi-original-input", Action: "steer", InputDigest: digest([]byte(text)), AdviceText: text, Pi: &binding, Target: spec.Original}
	execute(prepare)
	begin := taskCommand(task, "pi-original-begin", "begin-dispatch")
	begin.Record = prepare.Dispatch.ID
	execute(begin)
	claim := taskCommand(task, begin.ID, "begin-dispatch")
	claim.Record = begin.Record
	permit := PiDispatchPermit{Operation: "steer", Binding: binding, InputDigest: digest([]byte(text)), Command: claim}
	if err := h.s.CheckPiDispatchPermit(testNode, "owner", permit); err != nil {
		t.Fatal("live original claim refused", err)
	}
	external = true
	if err := h.s.CheckPiDispatchPermit(testNode, "owner", permit); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("old native input permit crossed the backend boundary", err)
	}
	readback := permit
	readback.Operation = "receipt"
	if err := h.s.CheckPiDispatchPermit(testNode, "owner", readback); err != nil {
		t.Fatal("backend decision blocked existing receipt readback", err)
	}
	external = false
	for _, kind := range []string{"run", "generation", "provider", "invocation", "input", "dispatch", "fence", "owner"} {
		p := permit
		owner := "owner"
		switch kind {
		case "run":
			p.Binding.Run = p.Binding.Session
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
		if h.s.CheckPiDispatchPermit(testNode, owner, p) == nil {
			t.Fatal("unbound permit accepted", kind)
		}
	}
	h.now = h.now.Add(31 * time.Second)
	if h.s.CheckPiDispatchPermit(testNode, "owner", permit) == nil {
		t.Fatal("expired lease allowed native input")
	}
	permit.Operation = "receipt"
	if err := h.s.CheckPiDispatchPermit(testNode, "owner", permit); err != nil {
		t.Fatal("expired lease blocked read-only reconciliation", err)
	}
	if task.ExecutionState != "conversation advice only; execution is not controlled" || task.Pending == nil {
		t.Fatal("permit conferred execution or released uncertainty", task)
	}
}
