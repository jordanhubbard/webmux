//go:build linux

package recovery

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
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
			run(original, "config", "extensions.worktreeConfig", "true")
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
				Git: openCodeGitConfigFiles{Executable: executable, Global: []string{""}, ConfigWriteKey: strings.Repeat("a", 64)},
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
				plan.Git.Local = append(plan.Git.Local, openCodeLocalInput{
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
			if err := os.WriteFile(absent, []byte("[fixture]\nworktree = late\n"), 0600); err != nil {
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
			for _, scope := range []string{"--local", "--worktree"} {
				cmd := exec.Command(git, "--git-dir="+mounted(gitDir), "config", scope, "fixture.admission", "unexpected")
				cmd.Dir = working
				cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "LC_ALL=C")
				if output, err := cmd.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("Read-only file system")) {
					t.Fatalf("git config %s did not reject the lock: %v\n%s", scope, err, output)
				}
			}
			for _, lock := range []string{config + ".lock", absent + ".lock"} {
				projected := mounted(lock)
				if err := os.WriteFile(projected, []byte("unexpected"), 0600); !errors.Is(err, unix.EROFS) {
					t.Fatalf("sealed Git view allowed creating %s: %v", filepath.Base(lock), err)
				}
				if _, err := os.Lstat(lock); !os.IsNotExist(err) {
					t.Fatalf("projected Git lock affected the backing directory: %v", err)
				}
				const hostLock = "active host transaction"
				if err := os.WriteFile(lock, []byte(hostLock), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(projected); !os.IsNotExist(err) {
					t.Fatalf("sealed Git view exposed a host lock: %v", err)
				}
				entries, err := os.ReadDir(filepath.Dir(projected))
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					if entry.Name() == filepath.Base(lock) {
						t.Fatal("sealed Git view listed a host lock")
					}
				}
				if err := os.Remove(projected); !os.IsNotExist(err) && !errors.Is(err, unix.EROFS) {
					t.Fatalf("sealed Git view allowed removing a host lock: %v", err)
				}
				if data, err := os.ReadFile(lock); err != nil || string(data) != hostLock {
					t.Fatalf("sealed Git view changed a host lock: %q, %v", data, err)
				}
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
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
			if linked {
				recoveredGit := nativeGitInPrivateView(t, git, working, common, mounted(common))
				testOpenCodeGitWatchAfterDetach(t, view, working, mounted(working))
				if err := view.grantConfigWrites(); err != nil {
					t.Fatal(err)
				}
				if reply := recoveredGit("local-set"); reply != "refused" {
					t.Fatalf("Git config overwrote a changed host file: %q", reply)
				}
				if selected := run(working, "config", "--local", "fixture.admission"); selected != "replacement" {
					t.Fatalf("host edit was lost: %q", selected)
				}
				if err := os.WriteFile(config, known, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(absent); err != nil {
					t.Fatal(err)
				}
				heldLock := config + ".lock"
				if err := os.WriteFile(heldLock, []byte("active host lock"), 0600); err != nil {
					t.Fatal(err)
				}
				if reply := recoveredGit("local-set"); reply != "refused" {
					t.Fatalf("Git config ignored a competing host lock: %q", reply)
				}
				if content, err := os.ReadFile(heldLock); err != nil || string(content) != "active host lock" {
					t.Fatalf("competing lock was lost: %q, %v", content, err)
				}
				if err := os.Remove(heldLock); err != nil {
					t.Fatal(err)
				}
				for _, scope := range []string{"local", "worktree"} {
					if reply := recoveredGit(scope + "-set"); reply != "applied" {
						t.Fatalf("Git config %s update: %q", scope, reply)
					}
					for _, got := range []string{
						recoveredGit(scope + "-get"),
						run(working, "config", "--"+scope, "fixture.admission"),
					} {
						if got != "admitted" {
							t.Fatalf("Git config %s returned %q after publication", scope, got)
						}
					}
				}
			}
			routes := view.state.Routes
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

// Keep the real project paths inside a private mount namespace. Git must
// resolve the linked worktree's relative commondir path as it does normally.
func nativeGitInPrivateView(t *testing.T, git, working, common, mount string) func(string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/usr/bin/bwrap", "--ro-bind", "/", "/", "--dev", "/dev", "--bind", mount, common,
		"--chdir", working, "--", "/bin/sh", "-c", `
printf '%s\n' ready
while IFS= read -r operation; do
	case "$operation" in
	local-set|worktree-set)
		scope=${operation%-set}
		if "$1" config "--$scope" fixture.admission admitted; then
			printf '%s\n' applied
		else
			printf '%s\n' refused
		fi ;;
	local-get|worktree-get)
		scope=${operation%-get}
		"$1" config "--$scope" fixture.admission ;;
	esac
done
`, "sh", git)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "LC_ALL=C")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		cmd.Wait()
	})
	responses := bufio.NewScanner(out)
	if !responses.Scan() || responses.Text() != "ready" {
		t.Fatalf("private Git namespace did not start: %v", responses.Err())
	}
	return func(command string) string {
		t.Helper()
		if _, err := fmt.Fprintln(in, command); err != nil {
			t.Fatal(err)
		}
		if !responses.Scan() {
			t.Fatalf("private Git exited while running %s: %v", command, responses.Err())
		}
		return responses.Text()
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
	events := os.NewFile(uintptr(fd), "git-view-test-inotify")
	defer events.Close()
	watch, err := unix.InotifyAddWatch(fd, alias, unix.IN_MODIFY|unix.IN_DELETE|unix.IN_CREATE)
	if err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(source, "first")
	if err := os.Mkdir(first, 0700); err != nil {
		t.Fatal(err)
	}
	watchedDir := filepath.Join(first, "nested")
	if err := os.Mkdir(watchedDir, 0700); err != nil {
		t.Fatal(err)
	}
	watchedAlias := filepath.Join(alias, "first", "nested")
	// Reading the directory gives the view its backing directory descriptor
	// before the external rename, even if the kernel can stat it from cache.
	if _, err := os.ReadDir(watchedAlias); err != nil {
		t.Fatal(err)
	}
	moveWatch, err := unix.InotifyAddWatch(fd, watchedAlias, unix.IN_MODIFY|unix.IN_DELETE|unix.IN_CREATE)
	if err != nil {
		t.Fatal(err)
	}
	if err := view.detach(); err != nil {
		t.Fatal(err)
	}
	name := "watched.txt"
	live := filepath.Join(source, name)
	type notice struct {
		watch int
		name  string
		mask  uint32
	}
	var pending []notice
	waitForEvent := func(expectedWatch int, expectedName string, mask uint32) {
		t.Helper()
		if err := events.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var event [1024]byte
		for {
			for i, event := range pending {
				if event.watch == expectedWatch && event.name == expectedName && event.mask&mask == mask {
					pending = append(pending[:i], pending[i+1:]...)
					return
				}
			}
			n, err := events.Read(event[:])
			if err != nil {
				t.Fatalf("external change %q did not reach the detached Git view: %v", expectedName, err)
			}
			for offset := 0; n-offset >= unix.SizeofInotifyEvent; {
				dir := int(binary.NativeEndian.Uint32(event[offset:]))
				eventMask := binary.NativeEndian.Uint32(event[offset+4:])
				size := int(binary.NativeEndian.Uint32(event[offset+12:]))
				start := offset + unix.SizeofInotifyEvent
				end := start + size
				if end > n {
					t.Fatal("truncated inotify fixture event")
				}
				pending = append(pending, notice{dir, string(bytes.TrimRight(event[start:end], "\x00")), eventMask})
				offset = end
			}
		}
	}
	check := func(expectedWatch int, live, visible string, want []byte) {
		t.Helper()
		waitForEvent(expectedWatch, name, unix.IN_MODIFY)
		for _, path := range []string{live, visible} {
			if contents, err := os.ReadFile(path); err != nil || !bytes.Equal(contents, want) {
				t.Fatalf("edit readback differs: %q, %v", contents, err)
			}
		}
	}
	initial := []byte("ordinary file written on the host")
	if err := os.WriteFile(live, initial, 0600); err != nil {
		t.Fatal(err)
	}
	check(watch, live, filepath.Join(alias, name), initial)
	replacement := []byte("atomic editor save")
	incoming := filepath.Join(source, ".new-watched")
	if err := os.WriteFile(incoming, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(incoming, live); err != nil {
		t.Fatal(err)
	}
	check(watch, live, filepath.Join(alias, name), replacement)
	moved := filepath.Join(source, "moved")
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	// The move produces events for the old and new names. They can arrive
	// in the same read, so retain both when reading the event batch.
	waitForEvent(watch, "first", unix.IN_DELETE|unix.IN_ISDIR)
	waitForEvent(watch, "moved", unix.IN_CREATE|unix.IN_ISDIR)
	movedFile := filepath.Join(moved, "nested", name)
	afterMove := []byte("edit after external directory move")
	if err := os.WriteFile(movedFile, afterMove, 0600); err != nil {
		t.Fatal(err)
	}
	movedAlias := filepath.Join(alias, "moved", "nested", name)
	check(moveWatch, movedFile, movedAlias, afterMove)
	if err := os.Remove(movedFile); err != nil {
		t.Fatal(err)
	}
	waitForEvent(moveWatch, name, unix.IN_DELETE)
	for _, path := range []string{movedFile, movedAlias} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("deleted file is still visible in the view: %v", err)
		}
	}
	if err := os.WriteFile(movedFile, afterMove, 0600); err != nil {
		t.Fatal(err)
	}
	check(moveWatch, movedFile, movedAlias, afterMove)
	if err := os.RemoveAll(moved); err != nil {
		t.Fatal(err)
	}
	waitForEvent(watch, "moved", unix.IN_DELETE|unix.IN_ISDIR)
	if _, err := os.Stat(filepath.Join(alias, "moved")); !os.IsNotExist(err) {
		t.Fatalf("deleted directory is still visible in the view: %v", err)
	}
}

func TestOpenCodeProjectViewMasksChangedStartupInputs(t *testing.T) {
	if _, err := os.Stat("/dev/fuse"); err != nil {
		t.Skip("FUSE unavailable")
	}
	project := t.TempDir()
	settings := filepath.Join(project, "opencode.json")
	missing := filepath.Join(project, "opencode.jsonc")
	plugins := filepath.Join(project, ".opencode", "plugins")
	overlays := filepath.Join(project, "config", "project")
	selected := filepath.Join(overlays, "selected")
	overlayConfig := filepath.Join(selected, "opencode.json")
	for _, directory := range []string{plugins, selected} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	startup := []byte(`{"model":"fixture/original"}`)
	if err := os.WriteFile(overlayConfig, startup, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, startup, 0600); err != nil {
		t.Fatal(err)
	}
	plan := &openCodeSnapshotLaunch{Root: t.TempDir()}
	for _, path := range []string{settings, missing, plugins, overlays, selected, overlayConfig} {
		var parent unix.Stat_t
		if err := unix.Stat(filepath.Dir(path), &parent); err != nil {
			t.Fatal(err)
		}
		input := openCodeLocalInput{Path: path, Present: path != missing, Directory: path == plugins || path == overlays || path == selected,
			Empty: path == plugins, ParentDevice: uint64(parent.Dev), ParentInode: parent.Ino}
		if path == settings || path == overlayConfig {
			input.Content = startup
		}
		plan.StartupInputs = append(plan.StartupInputs, input)
	}
	view, err := startOwnedOpenCodeGitView(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer view.close()
	stable := view.state.Routes[0].Mount
	atomicallyReplaced := filepath.Join(project, "studio-save")
	if err := os.WriteFile(atomicallyReplaced, []byte(`{"plugins":["external"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(atomicallyReplaced, settings); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{missing, filepath.Join(plugins, "added.js")} {
		if err := os.WriteFile(path, []byte("fixture change"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(stable, "opencode.json")); err != nil || !bytes.Equal(got, startup) {
		t.Fatalf("project loaded changed configuration: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(stable, "opencode.jsonc")); !os.IsNotExist(err) {
		t.Fatalf("project exposed formerly absent configuration: %v", err)
	}
	if entries, err := os.ReadDir(filepath.Join(stable, ".opencode", "plugins")); err != nil || len(entries) != 0 {
		t.Fatalf("project exposed a new plugin: %v, %v", entries, err)
	}
	if err := os.Mkdir(filepath.Join(overlays, "new-overlay"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overlayConfig, []byte(`{"model":"fixture/replaced"}`), 0600); err != nil {
		t.Fatal(err)
	}
	projectedOverlays := filepath.Join(stable, "config", "project")
	if entries, err := os.ReadDir(projectedOverlays); err != nil || len(entries) != 1 || entries[0].Name() != "selected" {
		t.Fatalf("startup view did not keep the original overlay list: %v, %v", entries, err)
	}
	if got, err := os.ReadFile(filepath.Join(projectedOverlays, "selected", "opencode.json")); err != nil || !bytes.Equal(got, startup) {
		t.Fatalf("startup view loaded changed personal configuration: %q, %v", got, err)
	}
	live := filepath.Join(stable, "ordinary.txt")
	if err := os.WriteFile(live, []byte("live project write"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(project, "ordinary.txt")); err != nil || string(got) != "live project write" {
		t.Fatalf("ordinary project write did not reach the backing tree: %q, %v", got, err)
	}
}
