//go:build !windows

package session

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/browseropen"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestMain(m *testing.M) {
	if os.Getenv("WEBMUX_TEST_TMUX_SHELL_EXIT") == "1" && len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "--session-shell":
			err = terminal.SessionShell()
		case "--browser-shell":
			err = browseropen.Shell()
		default:
			os.Exit(m.Run())
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func TestTmuxShellExitClosesWindowOnlyOnSuccess(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	dir, err := os.MkdirTemp("", "wm-exit-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("ENV", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("WEBMUX_TEST_TMUX_SHELL_EXIT", "1")
	run := func(t *testing.T, args ...string) string {
		t.Helper()
		output, err := exec.Command(tmux, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %s (%v)", args, output, err)
		}
		return strings.TrimSpace(string(output))
	}
	run(t, "-f", "/dev/null", "new-session", "-d", "-s", "keeper", "sleep 60", ";", "set-option", "-gw", "remain-on-exit", "off")
	defer exec.Command(tmux, "kill-server").Run()

	for _, tc := range []struct {
		name      string
		command   string
		minimized bool
		live      bool
	}{
		{name: "success", command: "test -t 0 && exit 0; exit 9", minimized: true},
		{name: "failure", command: "exit 7"},
		{name: "signal", command: "kill -KILL $$"},
		{name: "detach", live: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, store, _ := fixture(t)
			launcher := terminal.Launcher{Store: store}
			b.launch = func(r terminal.LaunchRequest, password string) (process, error) {
				return launcher.Launch(r, password)
			}
			s, err := b.Create("owner", CreateRequest{Hostname: "localhost", Transport: "local"})
			if err != nil {
				t.Fatal(err)
			}
			target := "=webmux-" + s.ID
			t.Cleanup(func() {
				if t.Failed() {
					t.Log(run(t, "list-panes", "-a", "-F", "#{session_name} #{pane_id} #{pane_dead} #{pane_dead_status} #{remain-on-exit} #{session_attached}"))
					if exec.Command(tmux, "has-session", "-t", target).Run() == nil {
						t.Log(run(t, "capture-pane", "-p", "-t", target+":"))
					}
				}
			})
			eventually(t, func() bool {
				value, err := b.Get("owner", s.ID)
				return err == nil && value.State == "connected" &&
					exec.Command(tmux, "has-session", "-t", target).Run() == nil
			})
			if tc.live {
				// SessionShell can report a live provider before starting attach-session.
				var client string
				eventually(t, func() bool {
					output, err := exec.Command(tmux, "list-clients", "-t", target, "-F", "#{client_name}").Output()
					client = strings.TrimSpace(string(output))
					return err == nil && client != ""
				})
				run(t, "detach-client", "-t", client)
			} else if err := b.Input("owner", s.ID, tc.command+"\r"); err != nil {
				t.Fatal(err)
			}
			eventually(t, func() bool {
				value, err := b.Get("owner", s.ID)
				return err == nil && value.State == "disconnected"
			})
			value, err := b.Get("owner", s.ID)
			if err != nil || value.Minimized != tc.minimized {
				t.Fatalf("registered window minimized = %v, want %v (%v)", value.Minimized, tc.minimized, err)
			}
			if live := exec.Command(tmux, "has-session", "-t", target).Run() == nil; live != tc.live {
				t.Fatalf("provider live = %v, want %v", live, tc.live)
			}
		})
	}
}
