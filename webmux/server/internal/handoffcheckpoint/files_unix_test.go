//go:build unix

package handoffcheckpoint

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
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

func TestPreflightWorkspaceRefusesUnsupportedAndOversizeWithoutCapture(t *testing.T) {
	for _, kind := range []string{"valid-dirty", "fifo", "symlink", "hardlink", "file-limit", "total-limit", "entry-limit", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err = os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(root, "untracked")
			if err = os.WriteFile(file, []byte("dirty work"), 0600); err != nil {
				t.Fatal(err)
			}
			limits := Limits{}
			want := ErrUnsupported
			switch kind {
			case "valid-dirty":
				want = nil
			case "fifo":
				err = syscall.Mkfifo(filepath.Join(root, "pipe"), 0600)
			case "symlink":
				err = os.Symlink(file, filepath.Join(root, "link"))
			case "hardlink":
				err = os.Link(file, filepath.Join(root, "link"))
			case "file-limit":
				limits.FileBytes = 4
				want = ErrLimit
			case "total-limit":
				err = os.WriteFile(filepath.Join(root, "second"), []byte("more dirty work"), 0600)
				limits = Limits{Bytes: 20, FileBytes: 20}
				want = ErrLimit
			case "entry-limit":
				limits.Entries = 1
				want = ErrLimit
			case "cancelled":
				want = context.Canceled
			}
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if kind == "cancelled" {
				cancel()
			}
			err = PreflightWorkspace(ctx, root, limits)
			if !errors.Is(err, want) {
				t.Fatalf("preflight: got %v, want %v", err, want)
			}
			data, err := os.ReadFile(file)
			if err != nil || string(data) != "dirty work" {
				t.Fatal("preflight changed original workspace", err)
			}
		})
	}
}
