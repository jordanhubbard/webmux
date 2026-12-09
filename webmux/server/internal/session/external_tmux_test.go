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
	b.entries[saved.ID].value.SavedFields = map[string]any{"source": map[string]any{"provider": "external-system", "target": "kept"}}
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
	b.entries[saved.ID].value.SavedFields["source"].(map[string]any)["attachment_target"] = "changed"
	b.mu.Unlock()
	if _, err := b.Reconnect("owner", saved.ID, "", preview.Selection); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("stale metadata approval accepted", err)
	}
	assertPreserved()
	b.mu.Lock()
	delete(b.entries[saved.ID].value.SavedFields["source"].(map[string]any), "attachment_target")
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
	originalBindingVersion := b.entries[saved.ID].value.ExternalTmux.Version
	b.entries[saved.ID].value.ExternalTmux.Version = 99
	b.mu.Unlock()
	if _, err := b.ExternalTmuxPreview(context.Background(), "owner", saved.ID); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("unknown binding version reinterpreted", err)
	}
	b.mu.Lock()
	b.entries[saved.ID].value.ExternalTmux.Version = originalBindingVersion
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

func TestPreviousBindingRequiresExplicitReviewEvenWithMatchingSelection(t *testing.T) {
	b, _, launched := fixture(t)
	fakeExternalRuntime(b)
	saved := create(t, b, "owner")
	<-launched
	b.mu.Lock()
	e := b.entries[saved.ID]
	e.value.ExecArgv = []string{"tmux", "-L", "private", "attach-session", "-t", "kept"}
	e.value.SavedFields = map[string]any{"unknown_attachment": map[string]any{"target": "kept"}}
	prior := e.run
	b.mu.Unlock()
	preview, err := b.ExternalTmuxPreview(context.Background(), "owner", saved.ID)
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	e.value.ExternalTmux = &ExternalTmuxBinding{Version: 1, Selection: preview.Selection}
	b.mu.Unlock()
	preview, err = b.ExternalTmuxPreview(context.Background(), "owner", saved.ID)
	if err != nil || preview.Status != "changed" {
		t.Fatalf("old binding was not marked for review: %+v %v", preview, err)
	}
	if _, err := b.Reconnect("owner", saved.ID, ""); !errors.Is(err, ErrExternalTmuxReview) {
		t.Fatal("old approval authorized an automatic attachment", err)
	}
	b.mu.Lock()
	preserved := e.run == prior
	b.mu.Unlock()
	if !preserved || len(launched) != 0 {
		t.Fatal("refusal replaced the original viewer or launched a candidate")
	}
	if _, err := b.Reconnect("owner", saved.ID, "", preview.Selection); err != nil {
		t.Fatal(err)
	}
	<-launched
	current, err := b.Get("owner", saved.ID)
	if err != nil || current.ExternalTmux == nil || current.ExternalTmux.Version != 2 {
		t.Fatalf("explicit review did not record the current binding: %+v %v", current, err)
	}
}

func TestExternalTmuxDeletionDuringProbeStartsNoLateViewer(t *testing.T) {
	b, _, launched := fixture(t)
	fakeExternalRuntime(b)
	saved := create(t, b, "owner")
	<-launched
	b.mu.Lock()
	b.entries[saved.ID].value.ExecArgv = []string{"tmux", "attach", "-t", "kept"}
	b.entries[saved.ID].value.SavedFields = map[string]any{"source": map[string]any{"provider": "external-system", "target": "kept"}}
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
