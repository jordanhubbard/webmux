package session

import (
	"io"
	"log/slog"
	"slices"
	"testing"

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
		{"agent-deck", "session", "attach", "deck"},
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

func TestExternalTmuxAttachRefusesCommandLists(t *testing.T) {
	argv := []string{"tmux", "attach-session", "-t", "kept", ";", "run-shell", "true"}
	if ExternalTmuxAttach(argv) {
		t.Fatal("compound tmux command was accepted for automatic restoration")
	}
}

func TestRestoreReattachesSavedTmuxAndLeavesOtherManagersStopped(t *testing.T) {
	b, store, _ := fixture(t)
	kept := create(t, b, "owner")
	deck := create(t, b, "owner")
	b.mu.Lock()
	b.entries[kept.ID].value.ExecArgv = []string{"/usr/bin/tmux", "attach-session", "-t", "kept"}
	b.entries[kept.ID].value.Rig = &RigIdentity{Provider: "rig", Target: "kept", Project: "Canonical", Name: "worker", Host: "localhost", Runtime: "shell"}
	b.entries[deck.ID].value.ExecArgv = []string{"agent-deck", "session", "attach", "deck"}
	b.entries[deck.ID].value.Rig = &RigIdentity{Provider: "agent-deck", Target: "agent-deck:deck", Project: "Deck", Name: "seat", Host: "localhost", Runtime: "shell"}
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
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	if len(launched) != 1 || !slices.Equal(launched[0].ExecArgv, []string{"/usr/bin/tmux", "-N", "attach-session", "-t", "=kept"}) {
		t.Fatalf("restore launched %v", launched)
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
	if _, err := next.Get("owner", deck.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := next.Reconnect("owner", deck.ID, ""); err == nil || len(launched) != 1 {
		t.Fatalf("agent-deck reconnect launched or succeeded: %v %d", err, len(launched))
	}
	if _, err := next.Get("owner", deck.ID); err != nil {
		t.Fatal("rejected reconnect removed the saved viewer")
	}
	if _, err := next.Reconnect("owner", kept.ID, ""); err != nil {
		t.Fatal(err)
	}
	if len(launched) != 2 || !ExternalTmuxAttach(launched[1].ExecArgv) {
		t.Fatalf("tmux reconnect launched %v", launched)
	}
	view, err := next.Recovery("owner", deck.ID)
	if err != nil || view.CanResumeManaged || view.LifecycleOwner == "agent-deck" || view.LifecycleOwner == "rig" {
		t.Fatalf("recovery still offers a removed manager: %+v %v", view, err)
	}
}
