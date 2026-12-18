package session

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestManagedAttachmentReusesPaneAndRequiresFreshRecovery(t *testing.T) {
	b, store, launched := fixture(t)
	var allowed atomic.Bool
	allowed.Store(true)
	guard := func() error {
		if !allowed.Load() {
			return ErrManagedAttachment
		}
		return nil
	}
	directory := t.TempDir()
	argv := []string{filepath.Join(directory, "fixture-env"), "HOME=/owner", "CODEX_HOME=/private/native", "/official/codex", "resume", "--remote", "unix:///private/input.sock", "thread-one"}
	first, err := b.EnsureManagedAttachment("owner", "thread-one", "claim-digest", argv, directory, guard)
	if err != nil || first.ManagedThread != "thread-one" || first.Persistent {
		t.Fatal("managed pane not created", first, err)
	}
	<-launched
	minimized := true
	if _, err = b.Patch("owner", first.ID, Patch{Minimized: &minimized}); err != nil {
		t.Fatal(err)
	}
	again, err := b.EnsureManagedAttachment("owner", "thread-one", "claim-digest", argv, directory, guard)
	if err != nil || again.ID != first.ID || again.Minimized {
		t.Fatal("duplicate pane", again, err)
	}
	select {
	case <-launched:
		t.Fatal("repeat attachment launched another client")
	default:
	}
	if _, err = b.Reconnect("owner", first.ID, ""); !errors.Is(err, ErrManagedAttachment) {
		t.Fatal("generic reconnect reused saved authority", err)
	}
	if err = b.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := newBroker(store, slog.New(slog.NewTextHandler(io.Discard, nil)), func(terminal.LaunchRequest, string) (process, error) { p := fake(); launched <- p; return p, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if err = fresh.Restore(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-launched:
		t.Fatal("restore launched saved managed argv")
	default:
	}
	rows := fresh.List("owner")
	if len(rows) != 1 || rows[0].ID != first.ID || rows[0].Persistent {
		t.Fatal("managed metadata lost or made persistent", rows)
	}
	allowed.Store(false)
	if _, err = fresh.EnsureManagedAttachment("owner", "thread-one", "claim-digest", argv, directory, guard); !errors.Is(err, ErrManagedAttachment) {
		t.Fatal("revoked ownership attached", err)
	}
	allowed.Store(true)
	recovered, err := fresh.EnsureManagedAttachment("owner", "thread-one", "claim-digest", argv, directory, guard)
	if err != nil || recovered.ID != first.ID {
		t.Fatal("fresh owned recovery lost pane identity", recovered, err)
	}
	p := <-launched
	if err = fresh.RetireManagedAttachments("owner", "thread-one"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
	default:
		t.Fatal("retirement kept interactive process alive")
	}
	recovery, err := fresh.Recovery("owner", first.ID)
	if err != nil || recovery.LifecycleOwner != "managed-native" || recovery.CanReplay || recovery.CanResumeCLI {
		t.Fatal("managed pane offered task replay", recovery, err)
	}
	if err = fresh.InputIfConnected("owner", first.ID, "must not reach old TUI"); err == nil {
		t.Fatal("retired pane accepted input")
	}
}
func TestManagedAttachmentRechecksGuardAtNativeLaunch(t *testing.T) {
	b, _, launched := fixture(t)
	var calls atomic.Int32
	guard := func() error {
		if calls.Add(1) > 2 {
			return ErrManagedAttachment
		}
		return nil
	}
	_, err := b.EnsureManagedAttachment("owner", "thread-one", "binding", []string{filepath.Join(t.TempDir(), "fixture-codex"), "resume"}, t.TempDir(), guard)
	if err == nil || calls.Load() <= 2 {
		t.Fatal("late ownership revocation ignored or never reached", calls.Load())
	}
	select {
	case <-launched:
		t.Fatal("revoked client launched")
	default:
	}
}

func TestManagedReplacementReusesOnlyDisconnectedPredecessor(t *testing.T) {
	b, _, launched := fixture(t)
	defer b.Close()
	cwd := t.TempDir()
	guard := func() error { return nil }
	binary := filepath.Join(cwd, "fixture-codex")
	original := []string{binary, "resume", "--remote", "unix:///native/old.sock", "thread"}
	next := []string{binary, "resume", "--remote", "unix:///native/new.sock", "thread"}
	pane, err := b.EnsureManagedAttachment("owner", "thread", "old", original, cwd, guard)
	if err != nil {
		t.Fatal(err)
	}
	<-launched
	if _, err := b.RebindManagedAttachment("owner", "thread", "new", []string{"old"}, next, cwd, guard); !errors.Is(err, ErrManagedAttachment) {
		t.Fatal("replacement displaced a live pane", err)
	}
	if err := b.RetireManagedAttachments("owner", "thread"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RebindManagedAttachment("owner", "thread", "new", []string{"wrong"}, next, cwd, guard); !errors.Is(err, ErrManagedAttachment) {
		t.Fatal("replacement used a different predecessor", err)
	}
	if _, err := b.RecoverManagedAttachment("owner", "different-pane", "thread", "new", []string{"old"}, next, cwd, guard); !errors.Is(err, ErrManagedAttachment) {
		t.Fatal("Recover displaced a different pane", err)
	}
	if _, err := b.RecoverManagedAttachment("owner", pane.ID, "missing-thread", "new", []string{"old"}, next, cwd, guard); !errors.Is(err, ErrManagedAttachment) {
		t.Fatal("Recover recreated a missing pane", err)
	}
	result, err := b.RecoverManagedAttachment("owner", pane.ID, "thread", "new", []string{"old"}, next, cwd, guard)
	if err != nil || result.ID != pane.ID || result.ManagedBinding != "new" {
		t.Fatal("replacement lost the original pane", result, err)
	}
	<-launched
}
