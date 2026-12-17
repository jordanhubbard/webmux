package session

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Refs #1563: on a Unix host without a verified Stop (macOS), an explicit
// DELETE must never detach a live tmux owner and drop its registration.
func unverifiedLocal(t *testing.T) (*Broker, Session, *fakeProcess, *[]string) {
	t.Helper()
	b, _, launched := fixture(t)
	probes := &[]string{}
	b.unixProviderLive = func(_ context.Context, id string) (bool, error) {
		*probes = append(*probes, id)
		return true, nil
	}
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	return b, s, <-launched, probes
}

func disconnect(t *testing.T, b *Broker, p *fakeProcess, id string) {
	t.Helper()
	p.exit()
	eventually(t, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.entries[id] != nil && b.entries[id].run == nil
	})
}

func TestUnverifiedUnixDeleteRetainsAttachedOwner(t *testing.T) {
	b, s, p, probes := unverifiedLocal(t)
	if err := b.DeleteWindow("owner", s.ID); !errors.Is(err, ErrWindowKeepsSession) {
		t.Fatalf("window close must keep hiding the terminal, got %v", err)
	}
	if err := b.Delete("owner", s.ID); !errors.Is(err, ErrLocalStopUnverified) || !errors.Is(err, ErrLocalStopRequired) {
		t.Fatalf("attached local delete returned %v", err)
	}
	if len(*probes) != 0 || len(b.List("owner")) != 1 {
		t.Fatal("an attached owner must be retained without relying on a probe")
	}
	select {
	case <-p.done:
		t.Fatal("refused delete closed the tmux client")
	default:
	}
}

func TestUnverifiedUnixDeleteRequiresConfirmedProviderAbsence(t *testing.T) {
	b, s, p, probes := unverifiedLocal(t)
	disconnect(t, b, p, s.ID)
	// A surviving detached pane (for example after a lost reply or a
	// controller restart) keeps its registration.
	if err := b.Delete("owner", s.ID); !errors.Is(err, ErrLocalStopUnverified) {
		t.Fatalf("live detached provider delete returned %v", err)
	}
	// An uncertain probe is not evidence of termination.
	b.unixProviderLive = func(context.Context, string) (bool, error) {
		return false, errors.New("permission denied")
	}
	if err := b.Delete("owner", s.ID); !errors.Is(err, ErrLocalStopRequired) || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("uncertain probe delete returned %v", err)
	}
	if len(b.List("owner")) != 1 || len(*probes) != 1 || (*probes)[0] != s.ID {
		t.Fatal("refused delete removed the registration or probed the wrong provider")
	}
	b.unixProviderLive = func(context.Context, string) (bool, error) { return false, nil }
	if err := b.Delete("owner", s.ID); err != nil {
		t.Fatalf("confirmed-absent provider delete returned %v", err)
	}
	if len(b.List("owner")) != 0 {
		t.Fatal("confirmed termination did not remove the registration")
	}
}

func TestUnverifiedUnixDeleteRefusesReplacementDuringProbe(t *testing.T) {
	b, s, p, _ := unverifiedLocal(t)
	disconnect(t, b, p, s.ID)
	b.unixProviderLive = func(context.Context, string) (bool, error) {
		// A reconnect launches a replacement attach while the probe runs.
		b.mu.Lock()
		b.entries[s.ID].generation++
		b.mu.Unlock()
		return false, nil
	}
	if err := b.Delete("owner", s.ID); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatalf("replaced target delete returned %v", err)
	}
	if len(b.List("owner")) != 1 {
		t.Fatal("a replacement target lost its registration")
	}
}

func TestUnverifiedUnixDeleteLeavesOtherTransportsAlone(t *testing.T) {
	b, _, _ := fixture(t)
	b.unixProviderLive = func(context.Context, string) (bool, error) {
		t.Fatal("non-local session probed a local tmux provider")
		return true, nil
	}
	s := create(t, b, "owner")
	if err := b.Delete("owner", s.ID); err != nil {
		t.Fatal(err)
	}
}
