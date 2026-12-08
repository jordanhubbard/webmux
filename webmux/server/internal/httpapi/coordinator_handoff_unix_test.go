//go:build unix

package httpapi

import (
	"context"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

func TestNativeHandoffFreezeRefusesSteeringAndGoalResumeBeforeRPC(t *testing.T) {
	for _, paused := range []bool{false, true} {
		name := "steer"
		if paused {
			name = "resume_goal"
		}
		t.Run(name, func(t *testing.T) {
			f := nativePermitFixture(t)
			if paused {
				f.taskGoalStatus.Store("paused")
				f.taskTurnStatus.Store("completed")
				f.statusType.Store("idle")
				policy, err := f.s.loadEvaluatorConfiguration()
				if err != nil {
					t.Fatal(err)
				}
				policy.Provider, policy.BaseURL, policy.Model = "openai-compatible", "http://127.0.0.1:1/v1", "handoff-fixture"
				policy.ResumePausedGoals = true
				if err := f.s.store.WriteConfig(evaluatorConfigFile, policy); err != nil {
					t.Fatal(err)
				}
			}
			ctx := context.Background()
			source, err := f.s.coordinatorNativeSource(ctx, "owner", "public-one")
			if err != nil {
				t.Fatal(err)
			}
			if paused && !source.task.CanResumeGoal {
				t.Fatal("fixture must be otherwise eligible for goal resume")
			}
			registered, err := f.s.registerNativeCoordinatorTask("owner", "register-before-handoff", "", source)
			if err != nil {
				t.Fatal(err)
			}
			lease, err := f.s.sessionCoord.service.ExecuteNativeTask(source.node, "owner", source.input, plane.TaskCommand{ID: "acquire-before-handoff", Action: "acquire", Project: registered.Task.Project, Task: registered.Task.ID, Revision: registered.Task.Revision, Holder: plane.SteeringHolder{Node: source.node, Instance: "handoff-controller"}, Seconds: 120})
			if err != nil {
				t.Fatal(err)
			}
			task := lease.Task
			unit := "webmux-work-" + strings.Repeat("c", 32) + ".service"
			_, err = f.s.sessionCoord.service.BeginNativeHandoff(source.node, "owner", source.input, plane.HandoffBegin{Command: plane.TaskCommand{ID: "freeze-before-native-effect", Action: "handoff", Project: task.Project, Task: task.ID, Revision: task.Revision, Holder: task.Lease.Holder, Lease: task.Lease.ID, Fence: task.Fence}, ID: "native-handoff-freeze", Destination: plane.Ref{Node: strings.Repeat("b", 32), Owner: "owner", Session: "codex:target", Incarnation: strings.Repeat("e", 32)}, Domain: executiondomain.Identity{Unit: unit, Invocation: strings.Repeat("a", 32), Boot: "source-boot", Group: "/private/" + unit, Device: 1, Inode: 2}})
			if err != nil {
				t.Fatal(err)
			}
			before := len(f.methods())
			if paused {
				_, err = f.s.resumeNativeCoordinatorTask(ctx, "owner", "public-one", "Resume the existing goal.", "resume-during-handoff", source.task.ResumeBinding)
			} else {
				_, err = sendNativePermit(f, "steer-during-handoff")
			}
			if err == nil || !strings.Contains(err.Error(), "handoff") {
				t.Fatal("source was not refused by its retained handoff", err)
			}
			for _, method := range f.methods()[before:] {
				if method == "thread/goal/set" || method == "turn/start" || method == "turn/steer" {
					t.Fatal("handoff reached a native mutation", method)
				}
			}
			advice, allowed, reason := f.s.nativeCoordinatorAdvice(ctx, "owner", codexNativeThread{ID: "public-one", Cwd: f.taskCwd.Load().(string)}, source.task, source.assert)
			if allowed || advice["state"] != "handoff frozen" || !strings.Contains(reason, "frozen") {
				t.Fatal("reviewer was offered a known-refused intervention", advice, allowed, reason)
			}
		})
	}
}
