package coordination

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestWorkContextBindsCommittedInputsAndRefusesDirtySource(t *testing.T) {
	repo := repositoryFixture(t)
	binding, err := InspectRepository(repositoryContext(t), repo)
	if err != nil {
		t.Fatal(err)
	}
	input := membersFixture()[0]
	input.Project = binding
	first, err := InspectWorkContext(repositoryContext(t), input, repo, true)
	if err != nil || first.Project != binding.ID || first.Worktree != binding.Worktree || !validHex(first.ContextDigest, 32) {
		t.Fatal(first, err)
	}
	// Different worktrees at the same verified commit identify identical source.
	linked := t.TempDir()
	gitFixture(t, repo, "worktree", "add", "--detach", linked, "HEAD")
	another, err := InspectRepository(repositoryContext(t), linked)
	if err != nil {
		t.Fatal(err)
	}
	input.Project = another
	second, err := InspectWorkContext(repositoryContext(t), input, repo, true)
	if err != nil || first.ContextDigest != second.ContextDigest || first.Worktree == second.Worktree {
		t.Fatal(second, err)
	}
	if err = os.WriteFile(filepath.Join(linked, "untracked.txt"), []byte("not captured by committed context"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("untracked source accepted")
	}
	gitFixture(t, linked, "add", "untracked.txt")
	if _, err = InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("staged source accepted")
	}
	gitFixture(t, linked, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-m", "input change")
	third, err := InspectWorkContext(repositoryContext(t), input, repo, true)
	if err != nil || third.ContextDigest == first.ContextDigest {
		t.Fatal("changed source retained old digest", third, err)
	}
	if err = os.WriteFile(filepath.Join(linked, "untracked.txt"), []byte("dirty tracked input"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("dirty tracked source accepted")
	}
}
func TestWorkContextRefusesProxyPathsAndCancelledObservation(t *testing.T) {
	input := membersFixture()[0]
	if _, err := InspectWorkContext(context.Background(), input, t.TempDir(), false); err == nil {
		t.Fatal("SSH proxy offered local capacity")
	}
	repo := repositoryFixture(t)
	binding, err := InspectRepository(repositoryContext(t), repo)
	if err != nil {
		t.Fatal(err)
	}
	input.Project = binding
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = InspectWorkContext(ctx, input, repo, true); err == nil {
		t.Fatal("cancelled observation admitted")
	}
	copy := *binding
	copy.ID = "forged-project"
	input.Project = &copy
	if _, err = InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("unverified binding supplied source identity")
	}
}

func TestWorkContextDoesNotExecuteRepositoryFilters(t *testing.T) {
	repo := repositoryFixture(t)
	binding, err := InspectRepository(repositoryContext(t), repo)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "filter-ran")
	gitFixture(t, repo, "config", "filter.hostile.clean", "touch "+marker)
	input := membersFixture()[0]
	input.Project = binding
	if _, err = InspectWorkContext(repositoryContext(t), input, repo, true); err == nil {
		t.Fatal("configured repository filter admitted")
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("inspection executed a repository filter", err)
	}
}
