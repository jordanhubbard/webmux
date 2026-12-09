package coordination

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func adviceOutboxFixture(t *testing.T) (*harness, NativeTaskInput, CoordinatorTask) {
	t.Helper()
	h := fixture(t)
	project := h.inputs[0].Project
	if _, err := h.s.PinTaskAuthority(testNode, "owner", project.ID, testNode); err != nil {
		t.Fatal(err)
	}
	proof := NativeTaskInput{MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: "claude:native-thread", Incarnation: strings.Repeat("d", 32)}, Active: true, ExecutionHost: testNode, Transport: "native-claude-advice", Project: project}, Runtime: "claude", NativeSession: "native-thread", NativeRevision: "original-scope", NativeIncarnation: strings.Repeat("d", 64), ScopeKind: "conversation_advice"}
	proof.NativeTask = "conversation:" + proof.NativeSession + ":" + proof.NativeIncarnation
	spec := TaskSpec{Key: "native-conversation", ScopeKind: proof.ScopeKind, Scope: "Preserve original task and required validation.", Original: proof.Ref, ExecutionHost: testNode, Transport: proof.Transport, Runtime: proof.Runtime, NativeSession: proof.NativeSession, NativeTask: proof.NativeTask, NativeRevision: proof.NativeRevision, NativeIncarnation: proof.NativeIncarnation}
	v, err := h.s.ExecuteNativeTask(testNode, "owner", proof, TaskCommand{ID: "register-advice", Action: "register", Project: project.ID, Spec: &spec})
	if err != nil {
		t.Fatal(err)
	}
	return h, proof, v.Task
}
func adviceOutboxExecute(t *testing.T, h *harness, proof NativeTaskInput, c TaskCommand) CoordinatorTask {
	t.Helper()
	v, err := h.s.ExecuteNativeTask(testNode, "owner", proof, c)
	if err != nil {
		t.Fatal(c.Action, err)
	}
	return v.Task
}
func adviceOutboxSend(t *testing.T, h *harness, proof NativeTaskInput, task CoordinatorTask, id, text string) CoordinatorTask {
	t.Helper()
	task = adviceOutboxExecute(t, h, proof, taskCommand(task, id+"-lease", "acquire"))
	prepare := taskCommand(task, id+"-prepare", "prepare")
	prepare.Dispatch = &TaskDispatch{ID: id, Action: "steer", Target: proof.Ref, InputDigest: digest([]byte(id + text)), NativeSenderPID: 123, NativeSenderStart: "fixture-native-sender", AdviceText: text}
	task = adviceOutboxExecute(t, h, proof, prepare)
	begin := taskCommand(task, id+"-begin", "begin-dispatch")
	begin.Record = id
	return adviceOutboxExecute(t, h, proof, begin)
}
func adviceOutboxReceipt(task CoordinatorTask, dispatch TaskDispatch) TaskNativeReceipt {
	return TaskNativeReceipt{Dispatch: dispatch.ID, Target: dispatch.Target, InputDigest: dispatch.InputDigest, Operation: "native-message-" + dispatch.ID, NativeSession: task.Spec.NativeSession, NativeTask: task.Spec.NativeTask, NativeRevision: task.Spec.NativeRevision, State: "acknowledged", EvidenceDigest: strings.Repeat("b", 64)}
}

func TestIndependentAdviceRetainsUnknownInputAcrossRestartAndLateReceipt(t *testing.T) {
	h, proof, original := adviceOutboxFixture(t)
	first := adviceOutboxSend(t, h, proof, original, "first", "Preserve the existing long-running job.")
	old := *first.Pending
	if err := h.s.AdvanceTaskReadback(testNode, "owner", first.ID, old.ID, "", "private-old-page"); err != nil {
		t.Fatal(err)
	}
	h.now = h.now.Add(31 * time.Second)
	second := adviceOutboxSend(t, h, proof, first, "second", "The existing job finished; inspect its retained result.")
	current := *second.Pending
	if len(second.UnresolvedAdvice) != 1 || !reflect.DeepEqual(second.UnresolvedAdvice[0], old) {
		t.Fatal("Unknown input was altered or lost", second)
	}
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	pending, err := h.s.PendingNativeTasks(testNode, "owner", proof.NativeSession)
	if err != nil || len(pending) != 2 {
		t.Fatal("Independent receipts were not retained", pending, err)
	}
	cursor, err := h.s.TaskReadbackCursor(testNode, "owner", second.ID, old.ID)
	if err != nil || cursor != "private-old-page" {
		t.Fatal(cursor, err)
	}
	after, err := h.s.RecordTaskNativeReceipt(testNode, "owner", second.ID, adviceOutboxReceipt(second, old))
	if err != nil || after.Pending == nil || after.Pending.ID != current.ID || len(after.UnresolvedAdvice) != 0 {
		t.Fatal("Late receipt displaced newer input", after, err)
	}
	after, err = h.s.RecordTaskNativeReceipt(testNode, "owner", second.ID, adviceOutboxReceipt(second, current))
	if err != nil || after.Pending != nil || len(after.UnresolvedAdvice) != 0 || after.Custodian != original.Custodian || !reflect.DeepEqual(after.Spec, original.Spec) || after.ExecutionState != original.ExecutionState {
		t.Fatal("Advice changed execution or original scope", after, err)
	}
	_, retained, err := h.s.NativeTaskRecord(testNode, "owner", after.Project, after.Spec, old.ID)
	if err != nil || retained == nil || retained.State != "acknowledged" {
		t.Fatal("Original idempotency record lost", retained, err)
	}
}

func TestIndependentAdviceRejectsContentReplayAndBoundsUnknownInputs(t *testing.T) {
	h, proof, task := adviceOutboxFixture(t)
	text := "Preserve the existing job and its required tests."
	task = adviceOutboxSend(t, h, proof, task, "original", text)
	if !task.CanQueueIndependentAdvice() {
		t.Fatal("A single unknown advisory hid independent steering")
	}
	h.now = h.now.Add(31 * time.Second)
	task = adviceOutboxExecute(t, h, proof, taskCommand(task, "duplicate-lease", "acquire"))
	c := taskCommand(task, "duplicate-prepare", "prepare")
	c.Dispatch = &TaskDispatch{ID: "another-id", Action: "steer", Target: proof.Ref, InputDigest: strings.Repeat("a", 64), NativeSenderPID: 123, NativeSenderStart: "fixture-native-sender", AdviceText: text}
	if _, err := h.s.ExecuteNativeTask(testNode, "owner", proof, c); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("New request ID replayed uncertain content", err)
	}
	for i := 0; i < maxUnresolvedAdvice; i++ {
		h.now = h.now.Add(31 * time.Second)
		task = adviceOutboxSend(t, h, proof, task, fmt.Sprintf("independent-%d", i), fmt.Sprintf("New measured finding %d; preserve original scope.", i))
	}
	h.now = h.now.Add(31 * time.Second)
	task = adviceOutboxExecute(t, h, proof, taskCommand(task, "full-lease", "acquire"))
	c = taskCommand(task, "full-prepare", "prepare")
	c.Dispatch = &TaskDispatch{ID: "too-many", Action: "steer", Target: proof.Ref, InputDigest: strings.Repeat("a", 64), NativeSenderPID: 123, NativeSenderStart: "fixture-native-sender", AdviceText: "Different measured finding."}
	if _, err := h.s.ExecuteNativeTask(testNode, "owner", proof, c); !errors.Is(err, ErrTaskLimit) {
		t.Fatal("Unbounded unknown advice", err)
	}
	pending, err := h.s.PendingNativeTasks(testNode, "owner", proof.NativeSession)
	if err != nil || len(pending) != maxUnresolvedAdvice+1 {
		t.Fatal(pending, err)
	}
	if task.CanQueueIndependentAdvice() {
		t.Fatal("Full outbox advertised more steering capacity")
	}
}

func TestUnresolvedAdviceCannotRebindNativeIdentityOrBorrowOwnerAuthority(t *testing.T) {
	h, proof, task := adviceOutboxFixture(t)
	task = adviceOutboxSend(t, h, proof, task, "old-unknown", "Preserve the original running job.")
	old := *task.Pending
	h.now = h.now.Add(31 * time.Second)
	task = adviceOutboxSend(t, h, proof, task, "new-delivery", "Inspect the newly completed job result.")
	var err error
	task, err = h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, adviceOutboxReceipt(task, *task.Pending))
	if err != nil || task.Pending != nil || len(task.UnresolvedAdvice) != 1 {
		t.Fatal(task, err)
	}
	changed := proof
	changed.NativeIncarnation = strings.Repeat("e", 64)
	changed.Ref.Incarnation = strings.Repeat("e", 32)
	spec := task.Spec
	spec.NativeIncarnation = changed.NativeIncarnation
	spec.Original = changed.Ref
	if _, err = h.s.RefreshNativeTaskRecord(testNode, "owner", changed, spec); err == nil {
		t.Fatal("Unresolved advice moved to a different native process")
	}
	receipt := adviceOutboxReceipt(task, old)
	if _, err = h.s.RecordTaskNativeReceipt(testNode, "foreign", task.ID, receipt); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("Foreign owner sealed advice", err)
	}
	receipt.InputDigest = strings.Repeat("f", 64)
	if _, err = h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, receipt); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("Different input sealed advice", err)
	}
	h.now = h.now.Add(31 * time.Second)
	inactive := proof
	inactive.Active = false
	if _, err = h.s.ExecuteNativeTask(testNode, "owner", inactive, taskCommand(task, "revoked-advice-lease", "acquire")); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("Inactive native subject acquired advice permission", err)
	}
	retained, err := h.s.PendingNativeTasks(testNode, "owner", proof.NativeSession)
	if err != nil || len(retained) != 1 || retained[0].Pending.ID != old.ID || retained[0].Pending.State != "uncertain" {
		t.Fatal("Unknown outcome was changed by failed authorization", retained, err)
	}
}
