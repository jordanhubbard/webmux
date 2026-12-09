//go:build unix

package httpapi

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
)

// The real native adapter talks to the isolated protocol fixture. The ledger is
// seeded through public service operations; no worker/production daemon is run.
func nativeReportedAssignmentFixture(t *testing.T, admittedOnly ...bool) (*nativeCodexHTTPFixture, plane.WorkAssignment) {
	t.Helper()
	f := nativePermitFixture(t)
	source, err := f.s.nativeSourceForRuntime(context.Background(), "owner", "codex", "public-one", false)
	if err != nil {
		t.Fatal(err)
	}
	service := f.s.sessionCoord.service
	parentDir := filepath.Join(t.TempDir(), "parent")
	coordinationGit(t, source.input.Project.Worktree, "worktree", "add", "--detach", parentDir, "HEAD")
	parentBinding, err := plane.InspectRepository(context.Background(), parentDir)
	if err != nil {
		t.Fatal(err)
	}
	nativeParent := source.input
	nativeParent.Project = parentBinding
	nativeParent.NativeSession = "original-parent"
	nativeParent.Ref.Session = "codex:original-parent"
	if len(admittedOnly) > 1 && admittedOnly[1] {
		nativeParent.NativeSession = "public-one"
		nativeParent.Ref.Session = "codex:public-one"
	}
	parentSpec := source.spec
	parentSpec.Key = "original-parent"
	parentSpec.Original = nativeParent.Ref
	parentSpec.NativeSession = nativeParent.NativeSession
	parent, err := service.ExecuteNativeTask(source.node, "owner", nativeParent, plane.TaskCommand{ID: "native-completion-parent", Action: "register", Project: parentBinding.ID, Spec: &parentSpec})
	if err != nil {
		t.Fatal(err)
	}
	ctxProof, err := plane.InspectWorkContext(context.Background(), nativeParent.MemberInput, f.s.store.Home, true)
	if err != nil {
		t.Fatal(err)
	}
	a, err := service.ProposeNativeWork(source.node, "owner", plane.WorkSpec{Key: "native-independent-completion", Parent: parent.Task.ID, Scope: "One independent bounded work unit; mandatory validation remains required.", ContextDigest: ctxProof.ContextDigest, Needs: plane.WorkNeeds{OS: "linux", Arch: "amd64", CPUMillis: 1000, MemoryBytes: 1 << 30}}, nativeParent, ctxProof)
	if err != nil {
		t.Fatal(err)
	}
	if len(admittedOnly) > 1 && admittedOnly[1] {
		source, err = f.s.nativeSourceForRuntime(context.Background(), "owner", "codex", "public-two", false)
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	ref := plane.Ref{Node: source.node, Owner: "owner", Session: "worker-broker-session", Incarnation: strings.Repeat("1", 32)}
	input := plane.MemberInput{Ref: ref, Active: true, BrokerRun: 1, Transport: "local", ExecutionHost: source.node, Project: source.input.Project}
	if err = service.Sync(source.node, []plane.MemberInput{input}); err != nil {
		t.Fatal(err)
	}
	capability, err := service.Provision(source.node, input)
	if err != nil {
		t.Fatal(err)
	}
	proof := plane.WorkerContext{Invocation: strings.Repeat("a", 32), Native: workNativeIdentity(source), Instance: strings.Repeat("d", 64), BrokerRun: 1, ObservedAt: now, ExpiresAt: now.Add(10 * time.Second), Local: true, ExecutionHost: source.node, Ref: ref, Project: source.input.Project.ID, Worktree: source.input.Project.Worktree, ContextDigest: ctxProof.ContextDigest}
	offer, err := service.OfferWork(source.node, capability, []plane.MemberInput{input}, proof, true, 120)
	if err != nil {
		t.Fatal(err)
	}
	metric := func(value float64) hostmetrics.Metric { return hostmetrics.Metric{Value: &value, Source: "fixture"} }
	hardware := hostmetrics.Snapshot{Contract: hostmetrics.Contract, OS: "linux", Arch: "amd64", ObservedAt: now, ExpiresAt: now.Add(hostmetrics.MaxAge), CPU: hostmetrics.CPU{Logical: 4, Utilization: metric(0), Load1: metric(0)}, Memory: hostmetrics.Memory{Total: metric(8 << 30), Available: metric(8 << 30), Pressure: metric(0)}, Swap: hostmetrics.Swap{Total: metric(0), Used: metric(0), In: metric(0), Out: metric(0)}, Disk: hostmetrics.Disk{Scope: "webmux-home", Total: metric(100 << 30), Available: metric(100 << 30)}, GPUStatus: "observed", GPUs: []hostmetrics.GPU{}}
	a, err = service.AdmitWork(source.node, "owner", a.ID, ref, offer.Revision, []plane.MemberInput{input}, proof, hardware)
	if err != nil {
		t.Fatal(err)
	}
	if len(admittedOnly) > 0 && admittedOnly[0] {
		return f, a
	}
	for _, action := range []string{"acknowledge", "running", "result"} {
		report := plane.WorkReport{Request: "native-worker-" + action, Assignment: a.ID, Fence: a.Fence, Action: action}
		if action == "result" {
			report.Text = "Candidate result; source acceptance remains required."
		}
		result, e := service.ReportWork(source.node, capability, []plane.MemberInput{input}, &proof, report)
		if e != nil {
			t.Fatal(e)
		}
		a = result.Assignment
	}
	return f, a
}

func TestWorkCompletionMaintenanceUsesNativeGoalAndQuiescenceWithoutModel(t *testing.T) {
	f, a := nativeReportedAssignmentFixture(t)
	original := len(f.s.sessions.List("owner"))
	node, _ := f.s.coordinationNode()
	check := func(state string) {
		t.Helper()
		view, err := f.s.sessionCoord.service.WorkInventory(node, "owner", "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range view.Assignments {
			if row.ID == a.ID {
				if row.State != state {
					t.Fatal(row.State, state)
				}
				return
			}
		}
		t.Fatal("assignment disappeared")
	}
	f.s.maintainWorkCompletion(context.Background())
	check("reported")
	f.taskGoalStatus.Store("complete")
	f.s.maintainWorkCompletion(context.Background())
	check("reported") // final native turn still in flight
	f.statusType.Store("idle")
	f.s.maintainWorkCompletion(context.Background())
	check("reported") // idle alone is insufficient
	f.taskTurnStatus.Store("completed")
	f.backgroundOverride.Store(map[string]any{"data": []any{map[string]any{"processId": "managed-worker-command", "command": "private command", "cwd": "/private"}}})
	f.s.maintainWorkCompletion(context.Background())
	check("reported") // Native completion alone cannot release a managed background command.
	f.backgroundOverride.Store(map[string]any{"data": []any{}})
	f.backgroundReject.Store(true)
	f.s.maintainWorkCompletion(context.Background())
	check("reported") // Unsupported inventory is unknown, never empty.
	f.backgroundReject.Store(false)
	f.s.maintainWorkCompletion(context.Background())
	check("completed")
	if len(f.s.sessions.List("owner")) != original {
		t.Fatal("completion replaced terminal ownership")
	}
	for _, method := range f.methods() {
		switch method {
		case "initialize", "initialized", "thread/read", "thread/goal/get", "thread/turns/list", "thread/backgroundTerminals/list":
		default:
			t.Fatal("completion caused native writes/model activity", method)
		}
	}
}

func TestWorkCompletionMaintenanceCannotReleaseReplacementGoal(t *testing.T) {
	f, a := nativeReportedAssignmentFixture(t)
	f.taskGoalCreation.Store(200)
	f.taskGoalStatus.Store("complete")
	f.taskTurnStatus.Store("completed")
	f.statusType.Store("idle")
	f.s.maintainWorkCompletion(context.Background())
	node, _ := f.s.coordinationNode()
	rows, _, err := f.s.sessionCoord.service.PendingWorkCompletion(node, "", 4)
	if err != nil || len(rows) != 1 || rows[0].ID != a.ID || rows[0].StopEvidence != "" {
		t.Fatal("replacement goal released original execution", rows, err)
	}
}

func TestWorkCompletionMaintenancePreservesTerminalModeBoundary(t *testing.T) {
	f, _ := nativeReportedAssignmentFixture(t)
	f.taskGoalStatus.Store("complete")
	f.taskTurnStatus.Store("completed")
	f.statusType.Store("idle")
	admin := token(t, f.s, "owner")
	requireStatus(t, request(f.handler, "PUT", "/api/operation-mode", `{"mode":"terminal"}`, admin), 200)
	before := len(f.methods())
	f.s.maintainWorkCompletion(context.Background())
	if len(f.methods()) != before {
		t.Fatal("Terminal mode probed native execution")
	}
	requireStatus(t, request(f.handler, "GET", "/api/coordinator/assignments", "", admin), 409)
}
