package coordination

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestScopedWorkRequestRechecksCallerAndNativeParentOnRetries(t *testing.T) {
	for _, reason := range []string{"valid", "other-capability", "broker-run", "inactive", "native-thread", "native-goal", "directory", "project", "context", "stale", "no-invocation", "remote", "removed"} {
		t.Run(reason, func(t *testing.T) {
			h, parent, native, context := nativeWorkParentFixture(t)
			input := h.inputs[0]
			input.BrokerRun = 1
			input.ExecutionHost = testNode
			h.inputs[0] = input
			p := context
			p.Ref = input.Ref
			p.BrokerRun = 1
			p.Instance = strings.Repeat("a", 64)
			p.Invocation = strings.Repeat("b", 32)
			p.Native = &WorkNativeIdentity{Runtime: native.Runtime, Session: native.NativeSession, Task: native.NativeTask, Revision: native.NativeRevision, Instance: native.NativeIncarnation}
			spec := WorkSpec{Key: "own-scoped-request", Parent: parent.ID, Scope: "Review one independent case; preserve required validation.", ContextDigest: context.ContextDigest, Needs: workNeeds()}
			token := h.tokens[0]
			first, err := h.s.RequestNativeWork(testNode, token, h.inputs, p, spec, native, context)
			if err != nil {
				t.Fatal(err)
			}
			switch reason {
			case "other-capability":
				token = h.tokens[1]
			case "broker-run":
				h.inputs[0].BrokerRun++
			case "inactive":
				h.inputs[0].Active = false
			case "native-thread":
				p.Native.Session = "another-thread"
			case "native-goal":
				p.Native.Task = "replacement-goal"
			case "directory":
				p.Worktree += "-other"
			case "project":
				p.Project = "git:" + strings.Repeat("f", 64)
			case "context":
				p.ContextDigest = strings.Repeat("f", 64)
			case "stale":
				p.ObservedAt = h.now.Add(-time.Minute)
				p.ExpiresAt = p.ObservedAt.Add(10 * time.Second)
			case "no-invocation":
				p.Invocation = ""
			case "remote":
				p.Local = false
			case "removed":
				h.inputs = h.inputs[1:]
			}
			again, err := h.s.RequestNativeWork(testNode, token, h.inputs, p, spec, native, context)
			if reason != "valid" {
				if err == nil {
					t.Fatal("changed caller reused proposal", reason)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(first, again) || again.State != "proposed" || again.Worker != nil {
				t.Fatal(again, err)
			}
			spec.Scope = "Changed request under the same work key"
			if _, err = h.s.RequestNativeWork(testNode, token, h.inputs, p, spec, native, context); err == nil {
				t.Fatal("changed request accepted")
			}
		})
	}
}
