package coordination

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWorkInventoryPagesRetainedOwnerDataWithoutWorkerProbes(t *testing.T) {
	h, parent := workFixture(t)
	for i := 0; i < 5; i++ {
		proposeFixture(t, h, parent, fmt.Sprintf("page-unit-%d", i), workNeeds())
	}
	cursor, epoch := "", ""
	ids := map[string]bool{}
	for {
		page, err := h.s.WorkInventory(testNode, "owner", parent.Project, cursor, 2)
		if err != nil || page.Contract != AssignmentContract || len(page.Assignments) > 2 || page.HistoryEpoch == "" {
			t.Fatal(page, err)
		}
		if epoch != "" && epoch != page.HistoryEpoch {
			t.Fatal("unstable retained history")
		}
		epoch = page.HistoryEpoch
		for _, a := range page.Assignments {
			if ids[a.ID] {
				t.Fatal("repeated page", a.ID)
			}
			ids[a.ID] = true
		}
		if page.Next == "" {
			break
		}
		if page.Next == cursor {
			t.Fatal("cursor stalled")
		}
		cursor = page.Next
	}
	if len(ids) != 5 {
		t.Fatal(ids)
	}
	for _, owner := range []string{"other", "foreign"} {
		page, err := h.s.WorkInventory(testNode, owner, "", "", 100)
		if err != nil || len(page.Assignments) != 0 {
			t.Fatal("foreign work leaked", page, err)
		}
	}
	for _, limit := range []int{0, 101} {
		if _, err := h.s.WorkInventory(testNode, "owner", "", "", limit); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := h.s.WorkInventory(testNode, "owner", "", "not-a-cursor", 10); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	// A valid but absent project returns an empty inventory, never another project.
	page, err := h.s.WorkInventory(testNode, "owner", "git:"+strings.Repeat("a", 64), "", 10)
	if err != nil || len(page.Assignments) != 0 {
		t.Fatal(page, err)
	}
}

func nativeWorkParentFixture(t *testing.T) (*harness, CoordinatorTask, NativeTaskInput, WorkerContext) {
	t.Helper()
	h := fixture(t)
	project := h.inputs[0].Project
	if _, err := h.s.PinTaskAuthority(testNode, "owner", project.ID, testNode); err != nil {
		t.Fatal(err)
	}
	native := NativeTaskInput{MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: "codex:native-thread", Incarnation: strings.Repeat("d", 32)}, Active: true, ExecutionHost: testNode, Transport: "native-codex", Project: project}, Runtime: "codex", NativeSession: "native-thread", NativeTask: "goal:100", NativeRevision: "native-scope-revision", NativeIncarnation: strings.Repeat("d", 64)}
	spec := TaskSpec{Key: "native-work-parent", Scope: "Original task, required reviews and tests remain required.", Original: native.Ref, ExecutionHost: native.ExecutionHost, Transport: native.Transport, Runtime: native.Runtime, NativeSession: native.NativeSession, NativeTask: native.NativeTask, NativeRevision: native.NativeRevision, NativeIncarnation: native.NativeIncarnation}
	parent, err := h.s.ExecuteNativeTask(testNode, "owner", native, TaskCommand{ID: "native-work-parent-registration", Action: "register", Project: project.ID, Spec: &spec})
	if err != nil {
		t.Fatal(err)
	}
	proof := WorkerContext{ObservedAt: h.now, ExpiresAt: h.now.Add(10 * time.Second), Local: true, ExecutionHost: testNode, Ref: native.Ref, Project: project.ID, Worktree: project.Worktree, ContextDigest: strings.Repeat("e", 64)}
	return h, parent.Task, native, proof
}

func TestNativeWorkProposalRequiresExactParentAndCommittedInputProof(t *testing.T) {
	h, parent, native, proof := nativeWorkParentFixture(t)
	spec := WorkSpec{Key: "independent-native-unit", Parent: parent.ID, Scope: "Review only the specified component; preserve required validation.", ContextDigest: proof.ContextDigest, Needs: workNeeds()}
	for _, change := range []string{"revision", "instance", "account", "project", "inactive", "proxy", "context", "stale", "source-ref", "worktree"} {
		n, p := native, proof
		switch change {
		case "revision":
			n.NativeRevision = "different-native-goal"
		case "instance":
			n.NativeIncarnation = strings.Repeat("a", 64)
		case "account":
			n.Ref.Owner = "other"
		case "project":
			p.Project = "git:" + strings.Repeat("a", 64)
		case "inactive":
			n.Active = false
		case "proxy":
			p.Local = false
		case "context":
			p.ContextDigest = strings.Repeat("f", 64)
		case "stale":
			p.ObservedAt = h.now.Add(-time.Minute)
			p.ExpiresAt = p.ObservedAt.Add(10 * time.Second)
		case "source-ref":
			p.Ref.Session = "codex:replacement"
		case "worktree":
			p.Worktree += "-replacement"
		}
		if _, err := h.s.ProposeNativeWork(testNode, "owner", spec, n, p); !errors.Is(err, ErrAssignmentConflict) {
			t.Fatal(change, err)
		}
	}
	a, err := h.s.ProposeNativeWork(testNode, "owner", spec, native, proof)
	if err != nil || a.State != "proposed" || a.Worker != nil || a.ParentScope != parent.Spec.Scope {
		t.Fatal(a, err)
	}
	repeated, err := h.s.ProposeNativeWork(testNode, "owner", spec, native, proof)
	if err != nil || !reflect.DeepEqual(a, repeated) {
		t.Fatal(repeated, err)
	}
	tasks, err := h.s.TaskInventory(testNode, "owner", parent.Project, "", 100)
	if err != nil || len(tasks.Tasks) != 1 || !reflect.DeepEqual(tasks.Tasks[0], parent) {
		t.Fatal("proposal changed original task", tasks, err)
	}
}
