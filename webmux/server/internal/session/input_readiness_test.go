package session

import (
	"fmt"
	"strings"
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

func TestFreshLocalStartupRetainsInputUntilShellReady(t *testing.T) {
	b, _, launched := fixture(t)
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		p := fake()
		launched <- p
		return &outputReadyProcess{p}, nil
	}
	saved := create(t, b, "owner")
	p := <-launched
	sendRecovery(t, b, saved.ID, p, recovery.Event{Kind: "provider", Mode: "starting-shell", Platform: "linux"})
	p.output(t, "login profile output")
	if err := b.InputIfConnected("owner", saved.ID, "first "); err != nil {
		t.Fatal(err)
	}
	if err := b.InputIfConnected("owner", saved.ID, "command\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-p.input:
		t.Fatalf("profile output released early input: %q", got)
	case <-time.After(100 * time.Millisecond):
	}
	sendRecovery(t, b, saved.ID, p, recovery.Event{Kind: "shell", Platform: "linux", Cwd: "/tmp"})
	var joined strings.Builder
	deadline := time.After(time.Second)
	for joined.Len() < len("first command\r") {
		select {
		case got := <-p.input:
			joined.WriteString(got)
		case <-deadline:
			t.Fatal("shell readiness did not release the input")
		}
	}
	if got := joined.String(); got != "first command\r" {
		t.Fatalf("first command changed: %q", got)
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

func TestProviderStartupInputRetainsByteBudgetAndOrder(t *testing.T) {
	b, _, launched := fixture(t)
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		p := fake()
		launched <- p
		return &outputReadyProcess{p}, nil
	}
	saved := create(t, b, "owner")
	p := <-launched
	b.mu.Lock()
	r := b.entries[saved.ID].run
	b.mu.Unlock()
	// Let the startup writer consume each batch, while withholding PTY output.
	// More than one channel's worth of frames must remain charged and ordered.
	var expected strings.Builder
	for i := 0; i < 512; i++ {
		chunk := fmt.Sprintf("%03dλ", i)
		expected.WriteString(chunk)
		if err := b.InputIfConnected("owner", saved.ID, chunk); err != nil {
			t.Fatal(err)
		}
		eventually(t, func() bool { return len(r.input) == 0 })
	}
	if got := r.inputBytes.Load(); got != int64(expected.Len()) {
		t.Fatalf("startup bytes lost accounting: %d", got)
	}
	if err := b.InputIfConnected("owner", saved.ID, strings.Repeat("z", 2<<20)); err != ErrInputBusy {
		t.Fatalf("startup exceeded original byte budget: %v", err)
	}
	if got := r.inputBytes.Load(); got != int64(expected.Len()) {
		t.Fatalf("refused input changed queued bytes: %d", got)
	}
	p.output(t, "native screen")
	var received string
	for len(received) < expected.Len() {
		select {
		case part := <-p.input:
			received += part
		case <-time.After(time.Second):
			t.Fatal("startup input missing", len(received))
		}
	}
	if received != expected.String() {
		t.Fatal("startup input changed")
	}
	eventually(t, func() bool { return r.inputBytes.Load() == 0 })
}

func TestProviderStartupInputDropsStaleEpochWithoutLosingNewInput(t *testing.T) {
	b, _, launched := fixture(t)
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		p := fake()
		launched <- p
		return &outputReadyProcess{p}, nil
	}
	saved := create(t, b, "owner")
	p := <-launched
	b.mu.Lock()
	r := b.entries[saved.ID].run
	b.mu.Unlock()
	oldEpoch := r.inputEpoch.Load()
	if err := b.InputIfConnected("owner", saved.ID, "before-fence"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return len(r.input) == 0 })
	r.inputEpoch.Add(1)
	const current = "after-fence-λ"
	if err := b.InputIfConnected("owner", saved.ID, current); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return r.inputBytes.Load() == int64(len(current)) })
	// An input caller can capture the old epoch before another caller advances
	// it, then reach the channel after newer input. It must not erase that input.
	stale := terminalInput{data: "delayed-old-input", epoch: oldEpoch}
	r.inputBytes.Add(int64(len(stale.data)))
	r.input <- stale
	eventually(t, func() bool { return r.inputBytes.Load() == int64(len(current)) })
	p.output(t, "native screen")
	select {
	case got := <-p.input:
		if got != current {
			t.Fatalf("startup epoch fence changed current input: %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("current input did not cross ready gate")
	}
	eventually(t, func() bool { return r.inputBytes.Load() == 0 })
	select {
	case got := <-p.input:
		t.Fatalf("stale startup input crossed epoch fence: %q", got)
	default:
	}
}
