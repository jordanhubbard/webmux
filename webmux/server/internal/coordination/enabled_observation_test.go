package coordination

import (
	"errors"
	bolt "go.etcd.io/bbolt"
	"strings"
	"testing"
	"time"
)

func TestEnabledObservationDoesNotQueueBehindPendingAuthorityWrite(t *testing.T) {
	h := fixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	// This uncommitted disable is concurrent with an availability observation.
	// Only the final live-admission transaction may grant any authority.
	if err := bucket(tx, "meta").Put([]byte("enabled"), []byte("0")); err != nil {
		t.Fatal(err)
	}
	type observation struct {
		enabled bool
		err     error
	}
	observed := make(chan observation, 1)
	go func() { value, err := h.s.Enabled(testNode); observed <- observation{value, err} }()
	select {
	case result := <-observed:
		if result.err != nil || !result.enabled {
			t.Fatalf("expected last committed enabled hint, got %v %v", result.enabled, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("availability observation queued behind a pending authority writer")
	}
	admitted := make(chan error, 1)
	go func() { _, err := h.s.AgentView(testNode, h.tokens[0], h.inputs, 0); admitted <- err }()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-admitted:
		if !errors.Is(err, ErrDisabled) {
			t.Fatalf("observation granted authority across committed disable: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("authoritative admission did not settle after writer commit")
	}
	if value, err := h.s.Enabled(testNode); err != nil || value {
		t.Fatalf("committed disable was not observed: %v %v", value, err)
	}
}

func TestEnabledObservationRetainsMigrationIdentityAndCorruptionRefusal(t *testing.T) {
	h := fixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.s.SetEnabled(testNode, false); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *bolt.Tx) error { return bucket(tx, "meta").Put([]byte("version"), []byte("2")) }); err != nil {
		t.Fatal(err)
	}
	if value, err := h.s.Enabled(testNode); err != nil || value {
		t.Fatalf("legacy disabled store changed: %v %v", value, err)
	}
	if err := db.View(func(tx *bolt.Tx) error {
		if string(bucket(tx, "meta").Get([]byte("version"))) != "3" {
			t.Fatal("legacy migration was not committed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.Enabled(strings.Repeat("b", 32)); !errors.Is(err, ErrIdentity) {
		t.Fatalf("foreign node accepted: %v", err)
	}
	if err := db.Update(func(tx *bolt.Tx) error { return bucket(tx, "meta").Put([]byte("key"), []byte("corrupt")) }); err != nil {
		t.Fatal(err)
	}
	if value, err := h.s.Enabled(testNode); err == nil || value {
		t.Fatal("corrupt authority accepted or reinitialized")
	}
}
func TestEnabledObservationInitializesOnlyItsOwnColdStore(t *testing.T) {
	s := New(t.TempDir())
	t.Cleanup(func() { _ = s.Close() })
	if value, err := s.Enabled(testNode); err != nil || !value {
		t.Fatalf("cold initialization failed: %v %v", value, err)
	}
	if _, err := s.Enabled(strings.Repeat("b", 32)); !errors.Is(err, ErrIdentity) {
		t.Fatalf("cold store owner was rebound: %v", err)
	}
}
