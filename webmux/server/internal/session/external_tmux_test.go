package session

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestExternalTmuxApprovalIsOwnerRouteScopeAndPublicationBound(t *testing.T) {
	b, _, launched := fixture(t)
	fakeExternalRuntime(b)
	saved := create(t, b, "owner")
	<-launched
	b.mu.Lock()
	b.entries[saved.ID].value.ExecArgv = []string{"tmux", "-L", "private", "attach-session", "-t", "kept"}
	b.entries[saved.ID].value.Rig = &RigIdentity{Provider: "rig", Target: "kept"}
	b.mu.Unlock()
	preview, err := b.ExternalTmuxPreview(context.Background(), "owner", saved.ID)
	if err != nil || preview.Status != "unverified" {
		t.Fatalf("missing unverified review: %+v %v", preview, err)
	}
	if _, err := b.ExternalTmuxPreview(context.Background(), "foreign", saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign owner inspected destination", err)
	}
	if _, err := b.Reconnect("foreign", saved.ID, "", preview.Selection); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign owner borrowed approval", err)
	}
	if _, err := b.Reconnect("owner", saved.ID, ""); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("missing approval accepted", err)
	}
	if _, err := b.Reconnect("owner", saved.ID, "", preview.Selection); err != nil {
		t.Fatal(err)
	}
	<-launched
	b.mu.Lock()
	prior := b.entries[saved.ID].run
	b.entries[saved.ID].scrollback = "original-history-prefix"
	b.mu.Unlock()
	assertPreserved := func() {
		t.Helper()
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.entries[saved.ID].run != prior || b.entries[saved.ID].scrollback != "original-history-prefix" {
			t.Fatal("refusal changed live viewer/history")
		}
	}
	b.mu.Lock()
	b.entries[saved.ID].value.Rig.AttachmentTarget = "changed"
	b.mu.Unlock()
	if _, err := b.Reconnect("owner", saved.ID, "", preview.Selection); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("stale metadata approval accepted", err)
	}
	assertPreserved()
	b.mu.Lock()
	b.entries[saved.ID].value.Rig.AttachmentTarget = ""
	b.mu.Unlock()
	originalProbe := b.externalProbe
	b.externalProbe = func(ctx context.Context, s Session) (externalTmuxSnapshot, error) {
		v, err := originalProbe(ctx, s)
		v.Scope = "different-host-account-boot"
		return v, err
	}
	if _, err := b.Reconnect("owner", saved.ID, ""); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("foreign execution scope accepted", err)
	}
	assertPreserved()
	b.externalProbe = originalProbe
	b.mu.Lock()
	b.entries[saved.ID].value.ExternalTmux.Version = 99
	b.mu.Unlock()
	if _, err := b.ExternalTmuxPreview(context.Background(), "owner", saved.ID); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("unknown binding version reinterpreted", err)
	}
	b.mu.Lock()
	b.entries[saved.ID].value.ExternalTmux.Version = 1
	b.mu.Unlock()
	b.externalWait = func(context.Context, Session, externalTmuxSnapshot, process) error { return ErrExternalTmuxReview }
	if _, err := b.Reconnect("owner", saved.ID, ""); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("unconfirmed native client was published", err)
	}
	failed := <-launched
	select {
	case <-failed.done:
	default:
		t.Fatal("unpublished candidate not closed")
	}
	assertPreserved()
	b.externalWait = func(_ context.Context, _ Session, _ externalTmuxSnapshot, _ process) error {
		b.mu.Lock()
		b.entries[saved.ID].value.ExecCwd = "/changed-after-launch"
		b.mu.Unlock()
		return nil
	}
	if _, err := b.Reconnect("owner", saved.ID, ""); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("changed launch was published", err)
	}
	<-launched
	assertPreserved()
	// A non-exec transport must never turn a validated argv into an SSH launch.
	b.mu.Lock()
	b.entries[saved.ID].value.Transport = "ssh"
	b.mu.Unlock()
	if _, err := b.ExternalTmuxPreview(context.Background(), "owner", saved.ID); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("nonlocal transport admitted", err)
	}
}

func TestExternalTmuxDeletionDuringProbeStartsNoLateViewer(t *testing.T) {
	b, _, launched := fixture(t)
	fakeExternalRuntime(b)
	saved := create(t, b, "owner")
	<-launched
	b.mu.Lock()
	b.entries[saved.ID].value.ExecArgv = []string{"tmux", "attach", "-t", "kept"}
	b.entries[saved.ID].value.Rig = &RigIdentity{Provider: "rig", Target: "kept"}
	b.mu.Unlock()
	preview, err := b.ExternalTmuxPreview(context.Background(), "owner", saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	probe := b.externalProbe
	b.externalProbe = func(ctx context.Context, s Session) (externalTmuxSnapshot, error) {
		v, err := probe(ctx, s)
		if deleteErr := b.Delete("owner", saved.ID); deleteErr != nil {
			return v, deleteErr
		}
		return v, err
	}
	if _, err := b.Reconnect("owner", saved.ID, "", preview.Selection); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatal("deleted window revived", err)
	}
	if len(launched) != 0 {
		t.Fatal("late viewer started after deletion")
	}
}

func TestGuardedExternalTmuxPreservesServerOptionsAndQuotesData(t *testing.T) {
	saved := []string{"tmux", "-L", "isolated", "-T", "RGB", "attach", "-t", "a'b", "-c", "/private/a'b"}
	before := strings.Join(saved, "\x00")
	args, err := guardedExternalTmuxArgv(saved, externalTmuxSnapshot{Identity: "42|100|$7|101", Socket: "/private/socket", Scope: "scope"})
	if err != nil || strings.Join(saved, "\x00") != before {
		t.Fatal("saved launch mutated", err)
	}
	joined := strings.Join(args, "\x00")
	if strings.Contains(joined, "isolated") || !strings.Contains(joined, "/private/socket") || !strings.Contains(joined, "RGB") || !strings.Contains(joined, "#{==:"+externalTmuxFormat+",42|100|$7|101}") || !strings.Contains(joined, "'$7'") || !strings.Contains(joined, "'/private/a'\\''b'") {
		t.Fatalf("unsafe native queue: %q", args)
	}
}
