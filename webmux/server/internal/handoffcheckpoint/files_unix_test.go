//go:build unix

package handoffcheckpoint

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCaptureRefusesLinksSpecialFilesAndUnexportedGitState(t *testing.T) {
	for _, kind := range []string{"symlink", "fifo", "hardlink", "linked-worktree", "alternates", "privilege-bits"} {
		t.Run(kind, func(t *testing.T) {
			source, store, _ := sourceFixture(t)
			switch kind {
			case "symlink":
				if err := os.Symlink(source.NativeHome, filepath.Join(source.Directory, "outside")); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := syscall.Mkfifo(filepath.Join(source.Directory, "pipe"), 0600); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err := os.Link(filepath.Join(source.Directory, "untracked.txt"), filepath.Join(source.Directory, "same-inode")); err != nil {
					t.Fatal(err)
				}
			case "linked-worktree":
				if err := os.WriteFile(filepath.Join(source.Directory, ".git"), []byte("gitdir: /external/repository/worktrees/task\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "alternates":
				dir := filepath.Join(source.Directory, ".git/objects/info")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "alternates"), []byte("/external/object-store\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "privilege-bits":
				if err := os.Chmod(filepath.Join(source.Directory, "run.sh"), 0750|os.ModeSetuid); err != nil {
					t.Fatal(err)
				}
			}
			source.ExpectedDirectory, _ = os.Stat(source.Directory)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if _, err := Capture(ctx, store, source, allow); !errors.Is(err, ErrUnsupported) {
				t.Fatal("unsupported source was partially captured", kind, err)
			}
		})
	}
}
