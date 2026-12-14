package coordination

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeSteeringBindingDoesNotGrantRepositoryMembership(t *testing.T) {
	for _, runtime := range []string{"codex", "claude", "pi", "opencode"} {
		t.Run(runtime, func(t *testing.T) {
			h := fixture(t)
			project, err := NativeSteeringBinding(testNode, "owner", runtime, "native-thread", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if validBinding(project) {
				t.Fatal("native namespace became a repository/member binding")
			}
			if _, err = h.s.PinTaskAuthority(testNode, "owner", project.ID, testNode); err != nil {
				t.Fatal(err)
			}
			proof := NativeTaskInput{MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: runtime + ":native-thread", Incarnation: strings.Repeat("d", 32)}, Active: true, ExecutionHost: testNode, Transport: "native-" + runtime + "-advice", Project: project}, ScopeKind: "conversation_advice", Runtime: runtime, NativeSession: "native-thread", NativeTask: "conversation:native-thread:" + strings.Repeat("d", 64), NativeRevision: "original-native-scope", NativeIncarnation: strings.Repeat("d", 64)}
			if runtime == "codex" {
				proof.ScopeKind = ""
				proof.Transport = "native-codex"
				proof.NativeTask = "goal:100"
			}
			spec := TaskSpec{ScopeKind: proof.ScopeKind, Key: "nonrepo-native", Scope: "Preserve the original task and validation.", Original: proof.Ref, ExecutionHost: testNode, Transport: proof.Transport, Runtime: runtime, NativeSession: proof.NativeSession, NativeTask: proof.NativeTask, NativeRevision: proof.NativeRevision, NativeIncarnation: proof.NativeIncarnation}
			command := TaskCommand{ID: "register-nonrepo-native", Action: "register", Project: project.ID, Spec: &spec}
			registered, err := h.s.ExecuteNativeTask(testNode, "owner", proof, command)
			if err != nil {
				t.Fatal("valid native steering refused without Git", err)
			}
			if _, err = h.s.ExecuteNativeTask(testNode, "owner", proof, taskCommand(registered.Task, "acquire-nonrepo-native", "acquire")); err != nil {
				t.Fatal(err)
			}
			if err = h.s.Sync(testNode, []MemberInput{proof.MemberInput}); err == nil {
				t.Fatal("native binding admitted ordinary repository member")
			}
			for _, kind := range []string{"owner", "node", "runtime", "session", "repository", "source", "branch"} {
				changed := proof
				b := *project
				changed.Project = &b
				switch kind {
				case "owner":
					changed.Ref.Owner = "other"
				case "node":
					changed.Ref.Node = strings.Repeat("f", 32)
				case "runtime":
					changed.Runtime = "cursor"
				case "session":
					changed.NativeSession = "another-thread"
				case "repository":
					b.Repository = "https://example.test/repo"
				case "source":
					b.Source = "explicit-map"
				case "branch":
					b.Branch = "main"
				}
				if _, err = h.s.ExecuteNativeTask(testNode, "owner", changed, command); err == nil {
					t.Fatal("namespace accepted changed identity", kind)
				}
			}
		})
	}
}

func TestNativeSteeringBindingIsolatesHostOwnerRuntimeAndConversation(t *testing.T) {
	dir := filepath.Clean(t.TempDir())
	seen := map[string]bool{}
	for _, v := range [][4]string{{testNode, "owner", "claude", "one"}, {testNode, "other", "claude", "one"}, {strings.Repeat("f", 32), "owner", "claude", "one"}, {testNode, "owner", "pi", "one"}, {testNode, "owner", "claude", "two"}} {
		b, err := NativeSteeringBinding(v[0], v[1], v[2], v[3], dir)
		if err != nil || seen[b.ID] {
			t.Fatal("native namespace collision", err)
		}
		seen[b.ID] = true
	}
}

func TestNativeSteeringBindingRetainsNamespaceAndCannotEscapeRepositoryTask(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "git-appears", true: "git-disappears"}[legacy], func(t *testing.T) {
			h := fixture(t)
			repo := h.inputs[0].Project
			if _, err := h.s.PinTaskAuthority(testNode, "owner", repo.ID, testNode); err != nil {
				t.Fatal(err)
			}
			binding, err := NativeSteeringBinding(testNode, "owner", "claude", "owned-conversation", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			project := binding
			if legacy {
				project = repo
			} else {
				if _, err = h.s.ResolveNativeSteeringBinding(testNode, "owner", "claude", "owned-conversation", binding.Worktree, nil, true); err != nil {
					t.Fatal(err)
				}
			}
			instance := strings.Repeat("e", 64)
			proof := NativeTaskInput{ScopeKind: "conversation_advice", Runtime: "claude", NativeSession: "owned-conversation", NativeTask: "conversation:owned-conversation:" + instance, NativeIncarnation: instance, NativeRevision: "original-scope", MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: "claude:owned-conversation", Incarnation: instance[:32]}, Active: true, Transport: "native-claude-advice", ExecutionHost: testNode, Project: project}}
			spec := TaskSpec{ScopeKind: proof.ScopeKind, Key: "retained-native-context", Scope: "Preserve the original conversation.", Original: proof.Ref, ExecutionHost: testNode, Transport: proof.Transport, Runtime: proof.Runtime, NativeSession: proof.NativeSession, NativeTask: proof.NativeTask, NativeRevision: proof.NativeRevision, NativeIncarnation: instance}
			command := TaskCommand{ID: "register-retained-context", Action: "register", Project: project.ID, Spec: &spec}
			if _, err = h.s.ExecuteNativeTask(testNode, "owner", proof, command); err != nil {
				t.Fatal(err)
			}
			if legacy {
				if _, err = h.s.ResolveNativeSteeringBinding(testNode, "owner", "claude", proof.NativeSession, binding.Worktree, nil, true); err == nil {
					t.Fatal("lost Git identity escaped retained repository authority")
				}
			} else {
				chosen, err := h.s.ResolveNativeSteeringBinding(testNode, "owner", "claude", proof.NativeSession, binding.Worktree, repo, true)
				if err != nil || *chosen != *binding {
					t.Fatal("new Git metadata replaced retained native namespace", err)
				}
				proof.Project = repo
				command.Project = repo.ID
				command.ID = "stale-git-registration"
				if _, err = h.s.ExecuteNativeTask(testNode, "owner", proof, command); err == nil {
					t.Fatal("stale Git proof forked a native conversation's steering authority")
				}
			}
		})
	}
}

func TestManagedSteeringRetainsOriginalProjectAfterRestart(t *testing.T) {
	h := fixture(t)
	claim := managedFixture()
	project := Binding{ID: strings.Repeat("3", 64), Repository: "original.example/project", Worktree: claim.Directory, Source: "verified-git"}
	claim.Project = project.ID
	if err := h.s.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	if err := h.s.Close(); err != nil {
		t.Fatal(err)
	}
	h.s = New(h.home)
	if got, err := h.s.ResolveNativeSteeringBinding(testNode, claim.Owner, "codex", claim.Thread, claim.Directory, &project, true); err != nil || *got != project {
		t.Fatalf("original project was not retained: %v, %v", got, err)
	}

	replacement := project
	replacement.ID, replacement.Repository = strings.Repeat("4", 64), "replacement.example/project"
	foreignDirectory := project
	foreignDirectory.Worktree = "/different-workspace"
	for _, binding := range []*Binding{nil, &replacement, &foreignDirectory} {
		if _, err := h.s.ResolveNativeSteeringBinding(testNode, claim.Owner, "codex", claim.Thread, claim.Directory, binding, true); !errors.Is(err, ErrTaskAuthority) {
			t.Fatalf("managed scope drift was not refused: %v, %v", binding, err)
		}
	}

	if _, err := h.s.PinTaskAuthority(testNode, claim.Owner, replacement.ID, testNode); err != nil {
		t.Fatal(err)
	}
	ref := Ref{Node: testNode, Owner: claim.Owner, Session: "codex:" + claim.Thread, Incarnation: claim.NativeInstance[:32]}
	proof := NativeTaskInput{
		MemberInput: MemberInput{Ref: ref, Active: true, Transport: "native-codex", ExecutionHost: testNode, Project: &replacement},
		Runtime:     "codex", NativeSession: claim.Thread, NativeTask: "goal:1", NativeRevision: "fixture-revision", NativeIncarnation: claim.NativeInstance,
	}
	spec := TaskSpec{Key: "test-managed-goal", Scope: "Continue the original task.", Original: ref,
		ExecutionHost: testNode, Transport: proof.Transport, Runtime: proof.Runtime, NativeSession: proof.NativeSession,
		NativeTask: proof.NativeTask, NativeRevision: proof.NativeRevision, NativeIncarnation: proof.NativeIncarnation}
	if _, err := h.s.RefreshNativeTaskRecord(testNode, claim.Owner, proof, spec); !errors.Is(err, ErrTaskAuthority) {
		t.Fatalf("managed native readback accepted the new scope: %v", err)
	}
	input := TaskCommand{ID: "test-reject-managed-scope", Action: "register", Project: replacement.ID, Spec: &spec}
	if _, err := h.s.ExecuteNativeTask(testNode, claim.Owner, proof, input); !errors.Is(err, ErrTaskAuthority) {
		t.Fatalf("managed native registration accepted the new scope: %v", err)
	}
}
