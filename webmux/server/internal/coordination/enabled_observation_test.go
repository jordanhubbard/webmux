package coordination

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

type agentViewWaitContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *agentViewWaitContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

func TestCanceledAgentViewDoesNotWriteAfterLedgerWait(t *testing.T) {
	h := fixture(t)
	committed := h.now
	h.now = h.now.Add(time.Minute)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	writer, err := db.Begin(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Rollback() })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	waiting := &agentViewWaitContext{Context: ctx, checked: make(chan struct{})}
	var timing AgentViewTiming
	result := make(chan error, 1)
	go func() {
		// This snapshot would revoke all but the caller if it were published.
		_, err := h.s.AgentViewContext(waiting, testNode, h.tokens[0], h.inputs[:1], 0, &timing)
		result <- err
	}()
	select {
	case <-waiting.checked:
	case <-time.After(5 * time.Second):
		t.Fatal("view did not reach its initial cancellation check")
	}
	cancel()
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) || !timing.Entered {
			t.Fatalf("queued view did not refuse the canceled transaction: %v, entered=%t", err, timing.Entered)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled view did not release the ledger")
	}
	if err := db.View(func(tx *bolt.Tx) error {
		clock, present, err := get[time.Time](bucket(tx, "meta"), "clock")
		if err != nil || !present || !clock.Equal(committed) {
			t.Errorf("canceled view advanced the authority clock: %v, present=%t, error=%v", clock, present, err)
		}
		peer, present, err := get[Member](bucket(tx, "members"), h.inputs[1].Ref.Key())
		if err != nil || !present || !peer.Active || peer.Revoked != nil {
			t.Errorf("canceled view changed committed membership: active=%t, present=%t, error=%v", peer.Active, present, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestTryAgentViewDoesNotQueueBehindPendingLedgerWriter(t *testing.T) {
	h := fixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	writer := make(chan error, 1)
	var releaseOnce sync.Once
	finishWriter := func() { releaseOnce.Do(func() { close(release) }) }
	defer finishWriter()
	go func() {
		writer <- db.Update(func(*bolt.Tx) error {
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("fixture did not enter the ledger writer")
	}

	attempt := make(chan error, 1)
	go func() {
		_, err := h.s.TryAgentView(t.Context(), testNode, h.tokens[0], h.inputs[:1], 0, nil)
		attempt <- err
	}()
	select {
	case err := <-attempt:
		if !errors.Is(err, ErrLedgerWriterBusy) {
			t.Fatalf("expected busy writer without admission, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scoped view waited on the ledger writer")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := h.s.WaitForLedgerWriter(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled writer wait returned %v", err)
	}

	finishWriter()
	if err := <-writer; err != nil {
		t.Fatal(err)
	}
	if err := h.s.WaitForLedgerWriter(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.TryAgentView(t.Context(), testNode, h.tokens[0], h.inputs, 0, nil); err != nil {
		t.Fatalf("fresh view after writer release: %v", err)
	}
}

func TestTryExecuteWithPeersLeavesCanceledRequestIDAvailable(t *testing.T) {
	h := fixture(t)
	db, err := h.s.database()
	if err != nil {
		t.Fatal(err)
	}
	request := Request{ID: "scoped-action-retry", Action: "work", Text: "canceled action"}
	attempt := func(ctx context.Context) (Result, error) {
		return h.s.TryExecuteWithPeers(ctx, testNode, h.tokens[0], h.inputs, request, nil, nil)
	}

	func() {
		db.writer <- struct{}{}
		defer func() { <-db.writer }()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		busy := make(chan error, 1)
		go func() {
			_, err := attempt(ctx)
			busy <- err
		}()
		select {
		case err := <-busy:
			if !errors.Is(err, ErrLedgerWriterBusy) {
				t.Fatalf("action admitted behind another writer: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("scoped action waited on the ledger writer")
		}
	}()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.s.Now = func() time.Time {
		cancel() // Cancel inside the transaction after it passes its entry check.
		return h.now.Add(time.Minute)
	}
	if _, err := attempt(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("action failed to roll back on cancellation before commit: %v", err)
	}

	h.s.Now = func() time.Time { return h.now }
	view := h.view(t, 0)
	if view.Self.Task != "" || !view.AuthorityTime.Equal(h.now) {
		t.Fatal("the canceled transaction published task or clock changes")
	}
	request.Text = "current action"
	if result, err := attempt(t.Context()); err != nil || result.Status != "updated" {
		t.Fatalf("canceled action consumed its request ID: status=%q err=%v", result.Status, err)
	}
	if view := h.view(t, 0); view.Self.Task != request.Text {
		t.Fatal("the successful action did not publish its task")
	}
}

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
