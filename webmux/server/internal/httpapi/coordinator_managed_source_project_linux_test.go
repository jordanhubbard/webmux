//go:build linux

package httpapi

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestManagedSourceCheckoutMustMatchOriginalProjectAndCommit(t *testing.T) {
	ctx := t.Context()
	source := t.TempDir()
	scratch := filepath.Join(t.TempDir(), "checkout")
	git := func(directory string, args ...string) string {
		t.Helper()
		output, err := sourceGit(ctx, directory, args...)
		if err != nil {
			t.Fatalf("Git fixture %v: %v", args, err)
		}
		return output
	}
	commit := func(directory, message string) {
		t.Helper()
		git(directory, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
			"commit", "--allow-empty", "-m", message)
	}

	const remote = "https://original.invalid/project/repo.git"
	git(source, "init", "-q")
	git(source, "remote", "add", "origin", remote)
	commit(source, "initial")
	head := git(source, "rev-parse", "HEAD")
	original, err := coordination.InspectRepository(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	git(source, "clone", "--local", "--no-hardlinks", "--dissociate", "--no-checkout", source, scratch)
	git(scratch, "remote", "set-url", "origin", remote)
	git(scratch, "checkout", "--detach", head)
	if err := verifyManagedSourceCheckout(ctx, scratch, original.ID, head); err != nil {
		t.Fatalf("original project and commit refused: %v", err)
	}

	git(scratch, "remote", "set-url", "origin", "https://replacement.invalid/project/repo.git")
	if err := verifyManagedSourceCheckout(ctx, scratch, original.ID, head); !errors.Is(err, coordination.ErrRepository) {
		t.Fatalf("same commit in a different project accepted: %v", err)
	}

	git(scratch, "remote", "set-url", "origin", remote)
	commit(scratch, "moved")
	if err := verifyManagedSourceCheckout(ctx, scratch, original.ID, head); !errors.Is(err, coordination.ErrRepository) {
		t.Fatalf("different commit in the original project accepted: %v", err)
	}
}
