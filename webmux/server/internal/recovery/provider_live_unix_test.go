//go:build !windows

package recovery

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Refs #1563: only tmux's own absence diagnostics confirm a terminal's
// provider is gone; an unreachable socket or other failure stays uncertain.
func TestLocalProviderLiveWithRealTmux(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	root, err := os.MkdirTemp("", "wm-live-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0700); _ = os.RemoveAll(root) })
	env := append(os.Environ(), "TMUX_TMPDIR="+root)
	run := func(args ...string) {
		t.Helper()
		command := exec.Command(tmux, append([]string{"-f", "/dev/null"}, args...)...)
		command.Env = env
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("tmux %v: %s %v", args, output, err)
		}
	}
	ctx := context.Background()
	if live, err := localProviderLive(ctx, tmux, "webmux-a", env); live || err != nil {
		t.Fatalf("missing server: live=%v err=%v", live, err)
	}
	run("new-session", "-d", "-s", "webmux-a", "sleep 300")
	t.Cleanup(func() {
		command := exec.Command(tmux, "kill-server")
		command.Env = env
		_ = command.Run()
	})
	run("new-session", "-d", "-s", "webmux-ab", "sleep 300")
	if live, err := localProviderLive(ctx, tmux, "webmux-a", env); !live || err != nil {
		t.Fatalf("live session: live=%v err=%v", live, err)
	}
	run("kill-session", "-t", "=webmux-a")
	// A neighboring pane whose name shares a prefix must not count.
	if live, err := localProviderLive(ctx, tmux, "webmux-a", env); live || err != nil {
		t.Fatalf("stopped session beside a neighbor: live=%v err=%v", live, err)
	}
	if os.Geteuid() != 0 {
		socketDir, _ := filepath.Glob(filepath.Join(root, "tmux-*"))
		if len(socketDir) != 1 {
			t.Fatal("private tmux socket directory not found")
		}
		if err := os.Chmod(socketDir[0], 0); err != nil {
			t.Fatal(err)
		}
		if live, err := localProviderLive(ctx, tmux, "webmux-ab", env); live || err == nil {
			t.Fatalf("unreachable socket must be uncertain: live=%v err=%v", live, err)
		}
		_ = os.Chmod(socketDir[0], 0700)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if live, err := localProviderLive(canceled, tmux, "webmux-ab", env); live || err == nil {
		t.Fatalf("interrupted probe must be uncertain: live=%v err=%v", live, err)
	}
}
