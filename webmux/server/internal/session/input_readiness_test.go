package session

import (
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

type outputReadyProcess struct{ *fakeProcess }

func (*outputReadyProcess) InputAfterOutput() bool { return true }

func TestProviderInputWaitsForTerminalOutputBeyondMetadata(t *testing.T) {
	b, _, launched := fixture(t)
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		p := fake()
		launched <- p
		return &outputReadyProcess{p}, nil
	}
	saved := create(t, b, "owner")
	p := <-launched
	if err := b.InputIfConnected("owner", saved.ID, "early-command\r"); err != nil {
		t.Fatal(err)
	}
	sendRecovery(t, b, saved.ID, p, recovery.Event{Kind: "provider", Mode: "ready", Platform: "linux", Helper: "/owned/helper"})
	eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.entries[saved.ID].shellHelper == "/owned/helper"
	})
	select {
	case got := <-p.input:
		t.Fatalf("provider metadata released input before PTY readiness: %q", got)
	case <-time.After(100 * time.Millisecond):
	}
	p.output(t, "native tmux screen")
	select {
	case got := <-p.input:
		if got != "early-command\r" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("ready native terminal did not receive queued input")
	}
	// Subsequent output cannot close the readiness channel twice.
	p.output(t, "later screen")
	if err := b.InputIfConnected("owner", saved.ID, "later-command\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-p.input:
		if got != "later-command\r" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("ready terminal stopped accepting input")
	}
}

func TestProviderQueuedInputDoesNotCrossRunReplacement(t *testing.T) {
	b, _, launched := fixture(t)
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		p := fake()
		launched <- p
		return &outputReadyProcess{p}, nil
	}
	saved := create(t, b, "owner")
	first := <-launched
	if err := b.InputIfConnected("owner", saved.ID, "old-input"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Reconnect("owner", saved.ID, ""); err != nil {
		t.Fatal(err)
	}
	second := <-launched
	second.output(t, "new native screen")
	if err := b.InputIfConnected("owner", saved.ID, "new-input"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-second.input:
		if got != "new-input" {
			t.Fatalf("old input crossed runs: %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("new ready run did not accept its input")
	}
	select {
	case got := <-first.input:
		t.Fatalf("replaced provider received queued input: %q", got)
	default:
	}
}
