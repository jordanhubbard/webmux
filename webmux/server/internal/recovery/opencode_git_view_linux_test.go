//go:build linux

package recovery

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOpenCodeGitViewKeepsGitConfigAndNativeWrites(t *testing.T) {
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("FUSE unavailable")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git unavailable")
	}
	executable, err := readNativeExecutable(t.Context(), git)
	if err != nil {
		t.Fatal(err)
	}
	for _, linked := range []bool{false, true} {
		name := "ordinary"
		if linked {
			name = "linked"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			original := filepath.Join(root, "repo")
			working := original
			run := func(cwd string, args ...string) string {
				t.Helper()
				cmd := exec.Command(git, args...)
				cmd.Dir = cwd
				cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
				return strings.TrimSpace(string(out))
			}
			run(root, "init", original)
			run(original, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "seed")
			run(original, "config", "fixture.admission", "captured")
			gitDir := filepath.Join(original, ".git")
			common := gitDir
			if linked {
				working = filepath.Join(root, "worktree")
				run(original, "worktree", "add", "-b", "linked", working)
				gitDir = run(working, "rev-parse", "--absolute-git-dir")
			}
			config := filepath.Join(common, "config")
			known, err := os.ReadFile(config)
			if err != nil {
				t.Fatal(err)
			}
			plan := &openCodeSnapshotLaunch{
				Root: root, ModelCatalog: []byte(openCodeBundledCatalog),
				Git: openCodeGitConfigFiles{Executable: executable, Global: []string{""}},
			}
			for _, path := range []string{config, filepath.Join(gitDir, "config.worktree"), filepath.Join(working, ".git")} {
				info, err := os.Lstat(path)
				if err == nil && info.IsDir() {
					continue
				}
				var parent unix.Stat_t
				if err := unix.Stat(filepath.Dir(path), &parent); err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				plan.Git.Local = append(plan.Git.Local, openCodeGitLocalInput{
					Path: path, Content: data, Present: err == nil, ParentDevice: uint64(parent.Dev), ParentInode: parent.Ino,
				})
			}
			view, err := startOwnedOpenCodeGitView(plan)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(view.close)
			if !validOpenCodeGitLocalInputs(view.state.Inputs) {
				for _, input := range view.state.Inputs {
					t.Logf("mount identity dev=%d ino=%d", input.ParentDevice, input.ParentInode)
				}
				t.Fatal("invalid Git mount verification input")
			}
			mounted := func(path string) string {
				t.Helper()
				for _, route := range view.state.Routes {
					if gitMountContains(route.Destination, path) {
						rel, err := filepath.Rel(route.Destination, path)
						if err != nil {
							t.Fatal(err)
						}
						return filepath.Join(route.Mount, rel)
					}
				}
				t.Fatalf("no mount for %s", path)
				return ""
			}
			run(original, "config", "fixture.admission", "replacement")
			if current, err := os.ReadFile(mounted(config)); err != nil || string(current) != string(known) {
				t.Fatalf("sealed config changed: %v", err)
			}
			absent := filepath.Join(gitDir, "config.worktree")
			if err := os.WriteFile(absent, []byte("new data"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(mounted(absent)); !os.IsNotExist(err) {
				t.Fatalf("absent captured config became visible: %v", err)
			}
			if err := os.WriteFile(mounted(config), nil, 0600); err == nil {
				t.Fatal("sealed config was writable")
			}
			if selected := run(working, "--git-dir="+mounted(gitDir), "config", "--local", "fixture.admission"); selected != "captured" {
				t.Fatalf("native Git read changed settings: %q", selected)
			}
			if !linked {
				run(working, "--git-dir="+mounted(gitDir), "update-ref", "refs/heads/preserved", "HEAD")
				run(working, "rev-parse", "--verify", "refs/heads/preserved")
				saved := gitDir + "-original"
				if err := os.Rename(gitDir, saved); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(gitDir, 0700); err != nil {
					t.Fatal(err)
				}
				run(working, "--git-dir="+mounted(gitDir), "update-ref", "refs/heads/after-exchange", "HEAD")
				if _, err := os.Stat(filepath.Join(saved, "refs", "heads", "after-exchange")); err != nil {
					t.Fatalf("original Git directory did not receive ref update: %v", err)
				}
				if _, err := os.Stat(filepath.Join(gitDir, "refs")); !os.IsNotExist(err) {
					t.Fatalf("substituted Git directory was touched: %v", err)
				}
			}
			// A staged mount must disappear on EOF or explicit detachment.
			routes := view.state.Routes
			if linked {
				testOpenCodeGitWatchAfterDetach(t, view, working, mounted(working))
			}
			if !linked {
				// A service manager can signal the mount helper before the
				// owning process has had a chance to close its lease.
				if err := view.process.Signal(unix.SIGTERM); err != nil {
					t.Fatal(err)
				}
			} else {
				view.close()
			}
			select {
			case <-view.done:
			case <-time.After(5 * time.Second):
				t.Fatal("mount owner did not exit")
			}
			for _, route := range routes {
				if active, err := isOpenCodeGitMounted(route.Mount); active || err != nil {
					t.Fatalf("temporary host mount still present: %v", err)
				}
				if _, err := os.Stat(filepath.Dir(route.Mount)); !os.IsNotExist(err) {
					t.Fatalf("temporary staging directory still present: %v", err)
				}
			}
		})
	}
}

// A retained FUSE descriptor must continue to report host edits after the
// public staging mount has gone away, without rewriting the backing data.
func testOpenCodeGitWatchAfterDetach(t *testing.T, view *openCodeGitViewProcess, source, projected string) {
	t.Helper()
	mount, err := os.Open(projected)
	if err != nil {
		t.Fatal(err)
	}
	defer mount.Close()
	alias := fmt.Sprintf("/proc/self/fd/%d", mount.Fd())
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if _, err := unix.InotifyAddWatch(fd, alias, unix.IN_MODIFY); err != nil {
		t.Fatal(err)
	}
	if err := view.detach(); err != nil {
		t.Fatal(err)
	}
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	name := "watched.txt"
	live := filepath.Join(source, name)
	check := func(want []byte) {
		t.Helper()
		if n, err := unix.Poll(poll, 2000); err != nil || n != 1 {
			t.Fatalf("external edit did not reach the detached Git view: %v", err)
		}
		var event [512]byte
		n, err := unix.Read(fd, event[:])
		if err != nil || !bytes.Contains(event[:n], []byte(name)) {
			t.Fatalf("wrong filesystem change observed: %v", err)
		}
		for _, path := range []string{live, filepath.Join(alias, name)} {
			if contents, err := os.ReadFile(path); err != nil || !bytes.Equal(contents, want) {
				t.Fatalf("edit readback differs: %q, %v", contents, err)
			}
		}
	}
	initial := []byte("ordinary file written on the host")
	if err := os.WriteFile(live, initial, 0600); err != nil {
		t.Fatal(err)
	}
	check(initial)
	replacement := []byte("atomic editor save")
	incoming := filepath.Join(source, ".new-watched")
	if err := os.WriteFile(incoming, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(incoming, live); err != nil {
		t.Fatal(err)
	}
	check(replacement)
}
