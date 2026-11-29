//go:build !windows

package session

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestNativeLegacyTmuxRestorePreservesExactServerAndProvider(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("native tmux is required for legacy viewer acceptance")
	}
	root, err := os.MkdirTemp("", "wmx-821-")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_SESSION_CHILD", "1")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(socket string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, tmux, append([]string{"-S", socket}, args...)...)
		command.Env = append(os.Environ(), "TMUX=", "TERM=xterm-256color")
		output, err := command.CombinedOutput()
		return strings.TrimSpace(string(output)), err
	}
	type ownedServer struct{ socket, pid string }
	var servers []ownedServer
	t.Cleanup(func() {
		settled := true
		for _, server := range servers {
			pid, err := run(server.socket, "display-message", "-p", "#{pid}")
			if err != nil || pid != server.pid {
				t.Errorf("private tmux ownership changed; retaining %s: %q %v", root, pid, err)
				settled = false
				continue
			}
			if _, err := run(server.socket, "kill-server"); err != nil {
				t.Error(err)
				settled = false
			}
		}
		if settled {
			_ = os.RemoveAll(root)
		}
	})
	start := func(name, target string) string {
		socket := filepath.Join(root, name+".sock")
		if output, err := run(socket, "-f", "/dev/null", "new-session", "-d", "-s", target, executable, "-test.run=^TestSessionChild$"); err != nil {
			t.Fatalf("start private tmux: %s %v", output, err)
		}
		pid, err := run(socket, "display-message", "-p", "#{pid}")
		if err != nil || pid == "" {
			t.Fatalf("identify private tmux: %s %v", pid, err)
		}
		servers = append(servers, ownedServer{socket, pid})
		return socket
	}
	first, sibling := start("first", "kept"), start("sibling", "kept")
	pane := func(socket string) string {
		pid, err := run(socket, "display-message", "-p", "-t", "kept:0.0", "#{pane_pid}")
		if err != nil || pid == "" {
			t.Fatalf("identify provider: %s %v", pid, err)
		}
		return pid
	}
	firstPID, siblingPID := pane(first), pane(sibling)
	unused, store, _ := fixture(t)
	saved := create(t, unused, "owner")
	unused.mu.Lock()
	unused.entries[saved.ID].value.ExecArgv = []string{tmux, "-S", first, "attach-session", "-t", "kept"}
	unused.entries[saved.ID].value.Rig = &RigIdentity{Provider: "rig", Target: "kept", Project: "fixture", Name: "kept", Host: "localhost", Runtime: "shell"}
	if err := unused.persistLocked(); err != nil {
		unused.mu.Unlock()
		t.Fatal(err)
	}
	unused.mu.Unlock()
	if err := unused.Close(); err != nil {
		t.Fatal(err)
	}
	launcher := terminal.Launcher{Store: store}
	broker, err := newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(request terminal.LaunchRequest, password string) (process, error) {
		return launcher.Launch(request, password)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = broker.Close() })
	phase := "restore"
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		value, lookupErr := broker.Get("owner", saved.ID)
		text, scrollErr := broker.Scrollback("owner", saved.ID)
		if len(text) > 8192 {
			text = text[len(text)-8192:]
		}
		clients, clientErr := run(first, "list-clients", "-F", "#{client_pid}|#{session_name}")
		paneText, paneErr := run(first, "capture-pane", "-p", "-t", "kept:0.0")
		t.Logf("legacy restore phase=%s state=%s lookup=%v scroll=%v clients=%q client_error=%v pane=%q pane_error=%v viewer_tail=%q", phase, value.State, lookupErr, scrollErr, clients, clientErr, paneText, paneErr, text)
	})
	if err := broker.Restore(); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		text, _ := broker.Scrollback("owner", saved.ID)
		return strings.Contains(text, "session-ready:")
	})
	for _, marker := range []string{"before-reconnect", "after-reconnect"} {
		phase = marker
		if marker == "after-reconnect" {
			if _, err := broker.Reconnect("owner", saved.ID, ""); err != nil {
				t.Fatal(err)
			}
		}
		if err := broker.Input("owner", saved.ID, marker+"\r"); err != nil {
			t.Fatal(err)
		}
		eventually(t, func() bool {
			text, _ := broker.Scrollback("owner", saved.ID)
			return strings.Contains(text, "session-reply:"+marker+":")
		})
		other, err := run(sibling, "capture-pane", "-p", "-t", "kept:0.0")
		if err != nil || strings.Contains(other, marker) {
			t.Fatalf("input reached a different server: %q %v", other, err)
		}
	}
	if err := broker.Close(); err != nil {
		t.Fatal(err)
	}
	if pane(first) != firstPID || pane(sibling) != siblingPID {
		t.Fatal("viewer restore/reconnect/close replaced an original provider")
	}

	// Missing identity must not attach a similarly named session or start a server.
	for _, socket := range []string{first, filepath.Join(root, "missing.sock")} {
		argv, ok := externalTmuxAttachArgv([]string{tmux, "-S", socket, "attach-session", "-t", "kep"})
		if !ok {
			t.Fatal("invalid native refusal control")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		command := exec.CommandContext(ctx, argv[0], argv[1:]...)
		output, err := command.CombinedOutput()
		cancel()
		if err == nil {
			t.Fatal("missing exact provider was silently replaced by another attachment")
		}
		if socket == first && !strings.Contains(string(output), "can't find session") {
			t.Fatalf("missing exact session was not refused before terminal attachment: %q %v", output, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "missing.sock")); !os.IsNotExist(err) {
		t.Fatalf("missing tmux server was started: %v", err)
	}
}
