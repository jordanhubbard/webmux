package coordination

import (
	"strings"
	"testing"
)

func TestGoalResumeDispatchBindsNativeIntentAndClaimsOnce(t *testing.T) {
	for _, kind := range []string{"valid", "goal", "scope", "instance", "digest", "turn", "advice", "broker"} {
		t.Run(kind, func(t *testing.T) {
			h := fixture(t)
			project := h.inputs[0].Project
			if _, e := h.s.PinTaskAuthority(testNode, "owner", project.ID, testNode); e != nil {
				t.Fatal(e)
			}
			proof := NativeTaskInput{MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: "codex:native-thread", Incarnation: strings.Repeat("d", 32)}, Active: true, ExecutionHost: testNode, Transport: "native-codex", Project: project}, Runtime: "codex", NativeSession: "native-thread", NativeTask: "goal:100", NativeRevision: strings.Repeat("e", 64), NativeIncarnation: strings.Repeat("d", 64)}
			spec := TaskSpec{Key: "native-resume", Scope: "Original paused goal.", Original: proof.Ref, ExecutionHost: testNode, Transport: proof.Transport, Runtime: proof.Runtime, NativeSession: proof.NativeSession, NativeTask: proof.NativeTask, NativeRevision: proof.NativeRevision, NativeIncarnation: proof.NativeIncarnation}
			registered, e := h.s.ExecuteNativeTask(testNode, "owner", proof, TaskCommand{ID: "resume-register", Action: "register", Project: project.ID, Spec: &spec})
			if e != nil {
				t.Fatal(e)
			}
			held, e := h.s.ExecuteNativeTask(testNode, "owner", proof, taskCommand(registered.Task, "resume-acquire", "acquire"))
			if e != nil {
				t.Fatal(e)
			}
			budget := int64(10000)
			intent := GoalResumeIntent{ThreadID: proof.NativeSession, GoalID: proof.NativeTask, Revision: proof.NativeRevision, NativeInstance: proof.NativeIncarnation, ObjectiveSHA256: strings.Repeat("f", 64), TokenBudget: &budget}
			switch kind {
			case "goal":
				intent.GoalID = "goal:101"
			case "scope":
				intent.Revision = strings.Repeat("a", 64)
			case "instance":
				intent.NativeInstance = strings.Repeat("a", 64)
			}
			draft := TaskDispatch{ID: "resume-operation", Action: "resume_goal", Target: proof.Ref, InputDigest: intent.Digest(), GoalResume: &intent}
			switch kind {
			case "digest":
				draft.InputDigest = strings.Repeat("a", 64)
			case "turn":
				draft.NativeTurn = "invented-turn"
			case "advice":
				draft.NativeSenderPID = 123
				draft.NativeSenderStart = "process-start"
				draft.AdviceText = "invented advice"
			}
			prepare := taskCommand(held.Task, "resume-prepare", "prepare")
			prepare.Dispatch = &draft
			var result TaskResult
			if kind == "broker" {
				result, e = h.s.ExecuteTask(testNode, "owner", h.inputs, prepare)
			} else {
				result, e = h.s.ExecuteNativeTask(testNode, "owner", proof, prepare)
			}
			if kind != "valid" {
				if e == nil {
					t.Fatal("unbound goal operation admitted", kind)
				}
				return
			}
			if e != nil || result.Task.Pending == nil || result.Task.Pending.GoalResume == nil {
				t.Fatal("resume intent not retained", e)
			}
			begin := taskCommand(result.Task, "resume-begin", "begin-dispatch")
			begin.Record = draft.ID
			first, e := h.s.ExecuteNativeTask(testNode, "owner", proof, begin)
			if e != nil || first.Status != "dispatch-once" {
				t.Fatal(first, e)
			}
			second, e := h.s.ExecuteNativeTask(testNode, "owner", proof, begin)
			if e != nil || second.Status != "dispatch-uncertain" {
				t.Fatal("resume replay received another permit", second, e)
			}
		})
	}
}
