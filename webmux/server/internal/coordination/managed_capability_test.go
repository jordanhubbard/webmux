package coordination

import (
	"errors"
	"strings"
	"testing"
)

func TestManagedGrantRequiresExactExecutionAndProject(t *testing.T) {
	h := fixture(t)
	claim := managedFixture()
	claim.Project, claim.Coordination = strings.Repeat("3", 64), true
	claim.SupervisorID, claim.SupervisorDirectory = strings.Repeat("4", 32), "/private/worker/supervisor"
	if err := h.s.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	peer := MemberInput{
		Ref: claim.CoordinationRef(testNode), Active: true, Transport: ManagedCodexTransport, ExecutionHost: testNode,
		Project: &Binding{ID: claim.Project, Worktree: claim.Directory, Repository: "example.test/original", Source: "verified-git"},
	}
	token, err := h.s.ProvisionManaged(testNode, claim, peer)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := h.s.Subject(testNode, token); err != nil || got != peer.Ref {
		t.Fatalf("grant cannot address the original worker: %v, %v", got, err)
	}
	foreign := peer
	foreign.Ref.Owner = "another-account"
	if _, err := h.s.ProvisionManaged(testNode, claim, foreign); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("foreign account was granted access: %v", err)
	}
	changedClaim := claim
	changedClaim.PID++
	if _, err := h.s.ProvisionManaged(testNode, changedClaim, peer); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("replacement process was granted access: %v", err)
	}

	otherProject := *peer.Project
	otherProject.ID = strings.Repeat("5", 64)
	peer.Project = &otherProject
	if err := h.s.Sync(testNode, []MemberInput{peer}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.Subject(testNode, token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("managed grant survived a changed project: %v", err)
	}
	if _, err := h.s.ProvisionManaged(testNode, claim, peer); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("managed grant was reissued for a changed project: %v", err)
	}
}
