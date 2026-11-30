package session

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestExternalTmuxAttachAcceptsOnlyReattach(t *testing.T) {
	for _, argv := range [][]string{
		{"tmux", "attach-session", "-t", "kept"},
		{"/usr/bin/tmux", "attach", "-t", "kept"},
		{"tmux", "-L", "webmux", "a", "-t", "kept"},
		{"tmux", "-S", "/private/socket", "attach-session", "-Er", "-t", "kept", "-f", "ignore-size"},
		{"tmux", "attach", "-t", "kill-session"}, // An option value is not a command.
	} {
		if !ExternalTmuxAttach(argv) {
			t.Fatalf("rejected reattach %q", argv)
		}
	}
	for _, argv := range [][]string{
		{"unsupported-launcher", "session", "attach", "unsupported"},
		{"ssh", "host", "tmux", "attach-session", "-t", "kept"},
		{"tmux", "new-session", "-s", "kept"},
		{"tmux", "kill-session", "-t", "kept"},
		{"tmux", "send-keys", "-t", "kept", "exit", "Enter"},
		{"tmux"},
		{"tmux", "attach-session"}, // No implicit most-recent session.
		{"tmux", "attach-session", "-t", "kept", ";", "kill-ser"},
		{"tmux", "attach-session", "-t", "kept;", "run-shell", "true"},
		{"tmux", "-f", "/private/config", "attach-session", "-t", "kept"},
		{"tmux", "-c", "true", "attach-session", "-t", "kept"},
		{"tmux", "-L", "attach-session", "run-shell", "true"},
		{"tmux", "attach-session", "-d", "-t", "kept"},
		{"tmux", "attach-session", "-x", "-t", "kept"},
		{"tmux", "attach-session", "-t", "kept", "-t", "other"},
		{"tmux", "-L", "one", "-S", "/private/two", "attach-session", "-t", "kept"},
		{"tmux", "attach-session", "-t", "kept\nother"},
		{"tmux", "attach-session", "-t", "kept", "-c", "#(touch /private/marker)"},
		{"tmux", "attach-session", "-t", "#{expand:session_name}"},
		{"tmux", "attach-session", "-t"},
		{"tmux", "attach-s", "-t", "kept"},
		nil,
	} {
		if ExternalTmuxAttach(argv) {
			t.Fatalf("accepted %q", argv)
		}
	}
}

func TestExternalTmuxQueuedInputDoesNotCrossReconnect(t *testing.T) {
	b, _, launched := fixture(t)
	fakeExternalRuntime(b)
	saved := create(t, b, "owner")
	<-launched
	b.mu.Lock()
	b.entries[saved.ID].value.ExecArgv = []string{"tmux", "attach-session", "-t", "kept"}
	b.entries[saved.ID].value.SavedFields = map[string]any{"source": map[string]any{"provider": "external-system", "target": "kept"}}
	b.mu.Unlock()
	reviewExternal(t, b, "owner", saved.ID)
	first := <-launched
	if err := b.Input("owner", saved.ID, "old-viewer-only"); err != nil {
		t.Fatal(err)
	}
	// Replace the viewer before it produces any native output. Its queued
	// keystrokes must be cancelled with that run, never replayed into the next.
	if _, err := b.Reconnect("owner", saved.ID, ""); err != nil {
		t.Fatal(err)
	}
	second := <-launched
	select {
	case got := <-first.input:
		t.Fatalf("input escaped before native tmux output: %q", got)
	default:
	}
	second.output(t, "native tmux screen")
	if err := b.Input("owner", saved.ID, "new-viewer-only"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-second.input:
		if got != "new-viewer-only" {
			t.Fatalf("input crossed viewer generations: %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("ready external viewer did not receive its own input")
	}
}

func TestOrdinarySilentTerminalReceivesInputWithoutOutput(t *testing.T) {
	b, _, launched := fixture(t)
	saved := create(t, b, "owner")
	p := <-launched
	if err := b.Input("owner", saved.ID, "silent-terminal-input"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-p.input:
		if got != "silent-terminal-input" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("ordinary terminal was made dependent on initial output")
	}
}

func TestExternalTmuxAttachRefusesCommandLists(t *testing.T) {
	argv := []string{"tmux", "attach-session", "-t", "kept", ";", "run-shell", "true"}
	if ExternalTmuxAttach(argv) {
		t.Fatal("compound tmux command was accepted for automatic restoration")
	}
}

func TestRestoreReattachesSavedTmuxAndLeavesOtherManagersStopped(t *testing.T) {
	b, store, _ := fixture(t)
	kept := create(t, b, "owner")
	unsupported := create(t, b, "owner")
	b.mu.Lock()
	b.entries[kept.ID].value.ExecArgv = []string{"/usr/bin/tmux", "attach-session", "-t", "kept"}
	b.entries[kept.ID].value.SavedFields = map[string]any{"source": map[string]any{"provider": "external-system", "target": "kept", "project": "Canonical", "name": "worker", "host": "localhost", "runtime": "shell"}}
	b.entries[unsupported.ID].value.ExecArgv = []string{"unsupported-launcher", "session", "attach", "unsupported"}
	b.entries[unsupported.ID].value.SavedFields = map[string]any{"source": map[string]any{"provider": "unavailable-launcher", "target": "unavailable-launcher:unsupported", "project": "Legacy", "name": "seat", "host": "localhost", "runtime": "shell"}}
	if err := b.persistLocked(); err != nil {
		b.mu.Unlock()
		t.Fatal(err)
	}
	b.mu.Unlock()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	var launched []terminal.LaunchRequest
	next, err := newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(request terminal.LaunchRequest, _ string) (process, error) {
		launched = append(launched, request)
		return fake(), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	fakeExternalRuntime(next)
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	if len(launched) != 0 {
		t.Fatalf("unverified old metadata launched %v", launched)
	}
	reviewExternal(t, next, "owner", kept.ID)
	if len(launched) != 1 || !slices.Contains(launched[0].ExecArgv, "if-shell") {
		t.Fatalf("missing native guard: %v", launched)
	}
	// A rejected compound reconnect must leave the already attached viewer live.
	next.mu.Lock()
	prior := next.entries[kept.ID].run
	next.entries[kept.ID].value.ExecArgv = []string{"tmux", "attach-session", "-t", "kept", ";", "run-shell", "true"}
	next.mu.Unlock()
	if _, err := next.Reconnect("owner", kept.ID, ""); err == nil || len(launched) != 1 {
		t.Fatalf("compound reconnect was admitted: %v", err)
	}
	next.mu.Lock()
	stillAttached := next.entries[kept.ID].run == prior
	next.entries[kept.ID].value.ExecArgv = []string{"/usr/bin/tmux", "attach-session", "-t", "kept"}
	next.mu.Unlock()
	if !stillAttached {
		t.Fatal("refused reconnect changed the existing viewer")
	}
	if _, err := next.Get("owner", unsupported.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := next.Reconnect("owner", unsupported.ID, ""); err == nil || len(launched) != 1 {
		t.Fatalf("unsupported-launcher reconnect launched or succeeded: %v %d", err, len(launched))
	}
	if _, err := next.Get("owner", unsupported.ID); err != nil {
		t.Fatal("rejected reconnect removed the saved viewer")
	}
	if _, err := next.Reconnect("owner", kept.ID, ""); err != nil {
		t.Fatal(err)
	}
	if len(launched) != 2 || !slices.Contains(launched[1].ExecArgv, "if-shell") {
		t.Fatalf("tmux reconnect launched %v", launched)
	}
	view, err := next.Recovery("owner", unsupported.ID)
	if err != nil || view.LifecycleOwner != "saved-attachment" {
		t.Fatalf("recovery still offers a removed manager: %+v %v", view, err)
	}
}

// Synthetic transport controls do not qualify native identity. Native tests
// independently exercise the real snapshot, atomic guard and client PID proof.
func fakeExternalRuntime(b *Broker) {
	b.externalProbe = func(context.Context, Session) (externalTmuxSnapshot, error) {
		return externalTmuxSnapshot{Identity: "1|1|$0|1", Socket: filepath.Join(os.TempDir(), "wmx-fake.sock"), Scope: "fixture"}, nil
	}
	b.externalWait = func(context.Context, Session, externalTmuxSnapshot, process) error { return nil }
}
func reviewExternal(t *testing.T, b *Broker, owner, id string) {
	t.Helper()
	preview, err := b.ExternalTmuxPreview(context.Background(), owner, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Reconnect(owner, id, "", preview.Selection); err != nil {
		t.Fatal(err)
	}
}
