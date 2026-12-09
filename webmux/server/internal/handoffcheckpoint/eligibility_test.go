package handoffcheckpoint

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSelfContainedGitRefusesExternalMetadataBeforeEffects(t *testing.T) {
	for _, kind := range []string{"directory", "linked-worktree", "git-symlink", "alternates", "http-alternates", "common-directory", "subdirectory"} {
		t.Run(kind, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if kind == "linked-worktree" {
				err = os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /external/worktree\n"), 0600)
			} else if kind == "git-symlink" {
				target := t.TempDir()
				err = os.Symlink(target, filepath.Join(root, ".git"))
				if err != nil {
					t.Skip("symlinks unavailable")
				}
			} else {
				err = os.MkdirAll(filepath.Join(root, ".git", "objects", "info"), 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			names := map[string]string{"alternates": "objects/info/alternates", "http-alternates": "objects/info/http-alternates", "common-directory": "commondir"}
			if name := names[kind]; name != "" {
				if err = os.WriteFile(filepath.Join(root, ".git", filepath.FromSlash(name)), []byte("/external/metadata\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "subdirectory" {
				root = filepath.Join(root, "src")
				if err = os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
			}
			err = CheckSelfContainedGit(root)
			if (err == nil) != (kind == "directory") {
				t.Fatal("source eligibility", kind, err)
			}
		})
	}
}
