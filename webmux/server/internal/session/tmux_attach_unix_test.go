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
		socket := filepath.Join(root, name+".sock ") // Preserve literal endpoint whitespace.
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
	quotedDirectory := filepath.Join(root, "owner's workspace")
	if err := os.Mkdir(quotedDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	relativeSocket, err := filepath.Rel(home, first)
	if err != nil {
		t.Fatal(err)
	}
	unused, store, _ := fixture(t)
	saved := create(t, unused, "owner")
	unused.mu.Lock()
	unused.entries[saved.ID].value.ExecArgv = []string{tmux, "-S", relativeSocket, "attach-session", "-t", "kept", "-c", quotedDirectory}
	unused.entries[saved.ID].value.SavedFields = map[string]any{"source": map[string]any{"provider": "external-system", "target": "kept", "project": "fixture", "name": "kept", "host": "localhost", "runtime": "shell"}}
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
	broker.mu.Lock()
	unverified := broker.entries[saved.ID].run == nil
	broker.mu.Unlock()
	if !unverified {
		t.Fatal("unverified historical name became original identity")
	}
	if _, err := broker.Reconnect("owner", saved.ID, ""); err == nil {
		t.Fatal("unreviewed old destination was attached")
	}
	reviewExternal(t, broker, "owner", saved.ID)
	// Persisted approval must support automatic same-provider controller restore.
	if err := broker.Close(); err != nil {
		t.Fatal(err)
	}
	broker, err = newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(request terminal.LaunchRequest, password string) (process, error) {
		return launcher.Launch(request, password)
	})
	if err != nil {
		t.Fatal(err)
	}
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
	// A reviewed default server is persisted as an explicit endpoint. Changing
	// the controller's inherited tmux context must not select the same-name sibling.
	broker.mu.Lock()
	broker.entries[saved.ID].value.ExecArgv = []string{tmux, "attach-session", "-t", "kept"}
	broker.mu.Unlock()
	t.Setenv("TMUX", first+","+servers[0].pid+",0")
	reviewExternal(t, broker, "owner", saved.ID)
	t.Setenv("TMUX", sibling+","+servers[1].pid+",0")
	if _, err := broker.Reconnect("owner", saved.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := broker.Input("owner", saved.ID, "pinned-default-context\r"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		v, _ := broker.Scrollback("owner", saved.ID)
		return strings.Contains(v, "session-reply:pinned-default-context:")
	})
	if other, err := run(sibling, "capture-pane", "-p", "-t", "kept:0.0"); err != nil || strings.Contains(other, "pinned-default-context") {
		t.Fatal("default-context change selected sibling", err)
	}
	// Replace the socket endpoint after native inspection, before attachment.
	// The original server/viewer stays live on its moved socket throughout.
	moved := filepath.Join(root, "original.sock")
	var replacementPID string
	changed := false
	broker.externalProbe = func(ctx context.Context, value Session) (externalTmuxSnapshot, error) {
		observed, err := inspectExternalTmux(ctx, value)
		if err == nil && !changed {
			changed = true
			if err := os.Rename(first, moved); err != nil {
				t.Fatal(err)
			}
			servers[0].socket = moved
			start("first", "kept")
			if _, err := run(first, "set-option", "-g", "@webmux-attach-observed", "no"); err != nil {
				t.Fatal(err)
			}
			if _, err := run(first, "set-hook", "-g", "client-attached", "set-option -g @webmux-attach-observed yes"); err != nil {
				t.Fatal(err)
			}
			replacementPID = pane(first)
			if replacementPID == firstPID {
				t.Fatal("fixture did not replace provider")
			}
		}
		return observed, err
	}
	broker.mu.Lock()
	prior := broker.entries[saved.ID].run
	broker.mu.Unlock()
	if _, err := broker.Reconnect("owner", saved.ID, ""); err == nil {
		t.Fatal("socket replacement after inspection was attached")
	}
	broker.externalProbe = nil
	broker.mu.Lock()
	unchanged := broker.entries[saved.ID].run == prior
	broker.mu.Unlock()
	if !unchanged {
		t.Fatal("refused atomic attachment replaced the live viewer")
	}
	if output, err := run(first, "show-option", "-gv", "@webmux-attach-observed"); err != nil || output != "no" {
		t.Fatalf("unreviewed replacement server was attached before refusal: %q %v", output, err)
	}
	if err := broker.Input("owner", saved.ID, "survives-refusal\r"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		v, _ := broker.Scrollback("owner", saved.ID)
		return strings.Contains(v, "session-reply:survives-refusal:")
	})
	preview, err := broker.ExternalTmuxPreview(context.Background(), "owner", saved.ID)
	if err != nil || preview.Status != "changed" {
		t.Fatalf("changed destination not explicit: %+v %v", preview, err)
	}
	before, _ := broker.Scrollback("owner", saved.ID)
	if _, err := broker.Reconnect("owner", saved.ID, "", preview.Selection); err != nil {
		t.Fatal(err)
	}
	if output, err := run(first, "show-option", "-gv", "@webmux-attach-observed"); err != nil || output != "yes" {
		t.Fatal("attachment hook did not observe the approved positive control")
	}
	if err := broker.Input("owner", saved.ID, "reviewed-rebind\r"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		v, _ := broker.Scrollback("owner", saved.ID)
		return strings.HasPrefix(v, before) && strings.Contains(v, "session-reply:reviewed-rebind:")
	})
	original, err := run(moved, "capture-pane", "-p", "-t", "kept:0.0")
	if err != nil || strings.Contains(original, "reviewed-rebind") {
		t.Fatalf("new input reached old provider: %q %v", original, err)
	}
	// Same server, same name, different session incarnation must also refuse.
	if _, err := run(first, "new-session", "-d", "-s", "keeper", executable, "-test.run=^TestSessionChild$"); err != nil {
		t.Fatal(err)
	}
	if pane(first) != replacementPID {
		t.Fatal("reviewed provider changed unexpectedly")
	}
	if _, err := run(first, "kill-session", "-t", "=kept"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(first, "new-session", "-d", "-s", "kept", executable, "-test.run=^TestSessionChild$"); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.Reconnect("owner", saved.ID, ""); err == nil {
		t.Fatal("same-name replacement session was automatically attached")
	}
	if err := broker.Close(); err != nil {
		t.Fatal(err)
	}
	if pane(sibling) != siblingPID {
		t.Fatal("sibling provider changed")
	}
	// The original moved server and its original provider still survive.
	oldPID, err := run(moved, "display-message", "-p", "-t", "kept:0.0", "#{pane_pid}")
	if err != nil || oldPID != firstPID {
		t.Fatal("original provider did not survive reviewed rebind")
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
