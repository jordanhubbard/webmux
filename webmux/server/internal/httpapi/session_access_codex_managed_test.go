package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

// The fake catalog represents two distinct native endpoints with shared disk
// history. Counters prove which endpoint actually receives each operation.
type managedRoutingCatalog struct {
	hints chan struct{}
	completeCodexCatalog
	rows        []codexNativeThread
	reads       int
	writes      int
	closed      int
	unavailable bool
	beforeWrite func()
}

func (c *managedRoutingCatalog) ActivityHints() <-chan struct{} { return c.hints }
func (c *managedRoutingCatalog) Current() error {
	if c.unavailable {
		return errCodexUnavailable
	}
	return nil
}
func (c *managedRoutingCatalog) Close() error { c.closed++; return nil }
func (c *managedRoutingCatalog) Check(owner string, assert func() error) (string, error) {
	if c.unavailable || owner != "owner" || assert == nil || assert() != nil {
		return "", errCodexUnavailable
	}
	return "enrolled-reservations", nil
}
func (c *managedRoutingCatalog) Read(_ context.Context, owner, id string, assert func() error) (codexNativeThread, string, error) {
	if _, err := c.Check(owner, assert); err != nil {
		return codexNativeThread{}, "", err
	}
	c.reads++
	for _, row := range c.rows {
		if row.ID == id {
			return row, "enrolled-reservations", nil
		}
	}
	return codexNativeThread{}, "", errCodexUnavailable
}
func (c *managedRoutingCatalog) Inventory(_ context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	rev, err := c.Check(owner, assert)
	return codexNativeInventory{Pages: [][]codexNativeThread{c.rows}, ReservationRevision: rev, Membership: "base-membership"}, err
}
func (c *managedRoutingCatalog) Loaded(ctx context.Context, owner string, assert func() error) (codexNativeInventory, error) {
	return c.Inventory(ctx, owner, assert)
}
func (c *managedRoutingCatalog) List(_ context.Context, owner, _ string, assert func() error) (codexNativePage, error) {
	rev, err := c.Check(owner, assert)
	return codexNativePage{Threads: c.rows, ReservationRevision: rev}, err
}
func (c *managedRoutingCatalog) QueueObserved(_ context.Context, owner string, _ codexNativeThread, _, _ string, assert func() error) (codexMessageObservation, error) {
	if _, err := c.Check(owner, assert); err != nil {
		return codexMessageObservation{}, err
	}
	c.writes++
	return codexMessageObservation{StartOutcome: "acknowledged"}, nil
}
func (c *managedRoutingCatalog) Task(_ context.Context, owner string, _ codexNativeThread, assert func() error) (json.RawMessage, error) {
	if _, err := c.Check(owner, assert); err != nil {
		return nil, err
	}
	c.reads++
	return json.RawMessage(`{"status":"active"}`), nil
}
func (c *managedRoutingCatalog) PendingReviews(_ context.Context, owner, _ string, assert func() error) ([]codexNativeReview, error) {
	if _, err := c.Check(owner, assert); err != nil {
		return nil, err
	}
	c.reads++
	return []codexNativeReview{}, nil
}
func (c *managedRoutingCatalog) RespondReview(_ context.Context, owner, _, _ string, _ json.RawMessage, assert func() error) (codexNativeReview, error) {
	if _, err := c.Check(owner, assert); err != nil {
		return codexNativeReview{}, err
	}
	c.writes++
	return codexNativeReview{}, nil
}
func (c *managedRoutingCatalog) CoordinatorTask(_ context.Context, owner string, _ codexNativeThread, assert func() error) (nativeCoordinatorTask, error) {
	return nativeCoordinatorTask{Steer: func(_ context.Context, _, _ string, permit func() error) (nativeSteeringReceipt, error) {
		if _, err := c.Check(owner, assert); err != nil || permit() != nil {
			return nativeSteeringReceipt{}, errCodexNotDispatched
		}
		if c.beforeWrite != nil {
			c.beforeWrite()
			if permit() != nil {
				return nativeSteeringReceipt{}, errCodexNotDispatched
			}
		}
		c.writes++
		return nativeSteeringReceipt{Outcome: "acknowledged"}, nil
	}}, nil
}
func (c *managedRoutingCatalog) Activity(_ context.Context, owner string, assert func() error) (codexActivitySnapshot, error) {
	rev, err := c.Check(owner, assert)
	rows := []codexActivityThread{}
	for _, row := range c.rows {
		rows = append(rows, codexActivityThread{Thread: row})
	}
	return codexActivitySnapshot{Rows: rows, ReservationRevision: rev}, err
}

func managedRoutingFixture(t *testing.T) (*managedCodexCatalog, *managedRoutingCatalog, *managedRoutingCatalog, plane.ManagedExecution) {
	t.Helper()
	s := &Server{sessionCoord: sessionCoordination{service: plane.New(t.TempDir())}}
	t.Cleanup(func() { s.closeManagedCodex(); s.sessionCoord.service.Close() })
	claim := plane.ManagedExecution{Owner: "owner", Thread: "managed-thread", ThreadCreated: 100, NativeInstance: strings.Repeat("a", 64), Socket: "/private/worker/native.sock", Directory: "/workspace", NativeHome: "/private/native-home", PID: 123, StartTicks: "456", BinarySHA256: strings.Repeat("b", 64), Domain: executiondomain.Identity{Unit: "webmux-work-" + strings.Repeat("c", 32) + ".service", Invocation: strings.Repeat("d", 32), Boot: "boot-one", Group: "/private/domain", Device: 30, Inode: 900}}
	if err := s.sessionCoord.service.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	base := &managedRoutingCatalog{rows: []codexNativeThread{{ID: "ordinary", ObservedStatus: "active"}, {ID: claim.Thread, ObservedStatus: "notLoaded"}}}
	worker := &managedRoutingCatalog{rows: []codexNativeThread{{ID: claim.Thread, Cwd: claim.Directory, CreatedAt: claim.ThreadCreated, ObservedStatus: "active"}}}
	s.managedCodex.bindings = map[string]*codexManagedBinding{managedCodexKey(claim.Owner, claim.Thread): {claim: claim, catalog: worker, current: func() error { return nil }, profile: "profile-one"}}
	return &managedCodexCatalog{base: base, server: s, profile: "profile-one"}, base, worker, claim
}

func TestManagedCodexRoutesOwnedThreadsWithoutSharedDaemonFallback(t *testing.T) {
	r, base, worker, claim := managedRoutingFixture(t)
	allow := func() error { return nil }
	ctx := context.Background()
	row, revision, err := r.Read(ctx, "owner", claim.Thread, allow)
	if err != nil || row.ObservedStatus != "active" || revision == "enrolled-reservations" || worker.reads != 1 || base.reads != 0 {
		t.Fatal("owned conversation used shared history", row, err, base.reads, worker.reads)
	}
	if _, err = r.QueueObserved(ctx, "owner", row, "message", "Continue original work", allow); err != nil || worker.writes != 1 || base.writes != 0 {
		t.Fatal("owned message routed incorrectly", err)
	}
	if _, err = r.PendingReviews(ctx, "owner", row.ID, allow); err != nil {
		t.Fatal(err)
	}
	if _, err = r.RespondReview(ctx, "owner", row.ID, "review", json.RawMessage(`{}`), allow); err != nil || worker.writes != 2 || base.writes != 0 {
		t.Fatal("owned review response routed incorrectly", err)
	}
	if _, err = r.Task(ctx, "owner", row, allow); err != nil || base.reads != 0 {
		t.Fatal("owned task used shared daemon", err)
	}
	if _, _, err = r.Read(ctx, "owner", "ordinary", allow); err != nil || base.reads != 1 {
		t.Fatal("ordinary conversation lost its original daemon", err)
	}
}

func TestManagedCodexInventoryReplacesSharedHistoryWithActualOwnedStatus(t *testing.T) {
	r, _, _, claim := managedRoutingFixture(t)
	ctx, allow := context.Background(), func() error { return nil }
	for _, kind := range []string{"inventory", "loaded", "list", "activity"} {
		rows := []codexNativeThread{}
		switch kind {
		case "inventory", "loaded":
			fn := r.Inventory
			if kind == "loaded" {
				fn = r.Loaded
			}
			page, err := fn(ctx, "owner", allow)
			if err != nil || page.Partial {
				t.Fatal(kind, page, err)
			}
			for _, batch := range page.Pages {
				rows = append(rows, batch...)
			}
		case "list":
			page, err := r.List(ctx, "owner", "", allow)
			if err != nil {
				t.Fatal(err)
			}
			rows = page.Threads
		case "activity":
			page, err := r.Activity(ctx, "owner", allow)
			if err != nil || page.Partial {
				t.Fatal(page, err)
			}
			for _, row := range page.Rows {
				rows = append(rows, row.Thread)
			}
		}
		seen := 0
		for _, row := range rows {
			if row.ID == claim.Thread {
				seen++
				if row.ObservedStatus != "active" {
					t.Fatal("stale shared status", kind, row)
				}
			}
		}
		if seen != 1 || len(rows) != 2 {
			t.Fatal("missing/duplicate owned row", kind, rows)
		}
	}
}

func TestManagedCodexUnavailableRetainsClaimAndRefusesSharedWrites(t *testing.T) {
	for _, kind := range []string{"restart", "lost-peer", "profile-changed", "registry-closed"} {
		t.Run(kind, func(t *testing.T) {
			r, base, _, claim := managedRoutingFixture(t)
			switch kind {
			case "restart":
				r.server.managedCodex.bindings = nil
			case "lost-peer":
				r.server.managedCodex.bindings[managedCodexKey(claim.Owner, claim.Thread)].current = func() error { return errors.New("worker lost") }
			case "profile-changed":
				r.profile = "different-profile"
			case "registry-closed":
				r.server.managedCodex.closed = true
			}
			allow := func() error { return nil }
			if _, _, err := r.Read(context.Background(), "owner", claim.Thread, allow); err == nil || base.reads != 0 {
				t.Fatal("missing managed binding used shared daemon", err)
			}
			if _, err := r.QueueObserved(context.Background(), "owner", codexNativeThread{ID: claim.Thread}, "id", "input", allow); err == nil || base.writes != 0 {
				t.Fatal("missing managed binding admitted shared input", err)
			}
			page, err := r.Inventory(context.Background(), "owner", allow)
			if err != nil || !page.Partial {
				t.Fatal("missing owned worker reported complete coverage", page, err)
			}
			for _, batch := range page.Pages {
				for _, row := range batch {
					if row.ID == claim.Thread {
						t.Fatal("shared ghost row resurrected", row)
					}
				}
			}
		})
	}
}

func TestManagedCodexRetainedSteeringClosureRechecksRoutingAtDispatch(t *testing.T) {
	r, base, worker, claim := managedRoutingFixture(t)
	allow := func() error { return nil }
	task, err := r.CoordinatorTask(context.Background(), "owner", codexNativeThread{ID: claim.Thread}, allow)
	if err != nil {
		t.Fatal(err)
	}
	r.server.managedCodex.bindings = nil
	if _, err = task.Steer(context.Background(), "id", "input", allow); err == nil || base.writes != 0 || worker.writes != 0 {
		t.Fatal("retained closure bypassed routing loss", err)
	}
}

func TestManagedCodexBoundWriteRouteRechecksAfterInitialPermit(t *testing.T) {
	r, base, worker, claim := managedRoutingFixture(t)
	allow := func() error { return nil }
	task, err := r.CoordinatorTask(context.Background(), "owner", codexNativeThread{ID: claim.Thread}, allow)
	if err != nil {
		t.Fatal(err)
	}
	worker.beforeWrite = func() { r.server.managedCodex.bindings = nil }
	if _, err = task.Steer(context.Background(), "id", "input", allow); err == nil || base.writes != 0 || worker.writes != 0 {
		t.Fatal("bound route cached permission after worker revocation", err)
	}
}

func TestManagedCodexDoesNotDependOnSharedDaemonAvailability(t *testing.T) {
	r, base, _, claim := managedRoutingFixture(t)
	base.unavailable = true
	allow := func() error { return nil }
	ctx := context.Background()
	if err := r.Current(); err != nil {
		t.Fatal("live managed endpoint lost with shared daemon", err)
	}
	row, _, err := r.Read(ctx, "owner", claim.Thread, allow)
	if err != nil || row.ID != claim.Thread {
		t.Fatal("owned route depended on shared daemon", row, err)
	}
	for _, read := range []func(context.Context, string, func() error) (codexNativeInventory, error){r.Inventory, r.Loaded} {
		page, err := read(ctx, "owner", allow)
		if err != nil || !page.Partial || len(page.Pages) != 1 || len(page.Pages[0]) != 1 || page.Pages[0][0].ID != claim.Thread {
			t.Fatal("shared outage hid owned work or claimed complete coverage", page, err)
		}
	}
	activity, err := r.Activity(ctx, "owner", allow)
	if err != nil || !activity.Partial || len(activity.Rows) != 1 || activity.Rows[0].Thread.ID != claim.Thread {
		t.Fatal("activity lost independently owned work", activity, err)
	}
	if _, _, err = r.Read(ctx, "owner", "ordinary", allow); err == nil {
		t.Fatal("unowned history was redirected to a managed endpoint")
	}
	if _, _, err = r.Read(ctx, "another-owner", claim.Thread, allow); err == nil {
		t.Fatal("managed fallback granted another owner")
	}
	if _, _, err = r.Read(ctx, "owner", claim.Thread, func() error { return errCodexUnavailable }); err == nil {
		t.Fatal("managed fallback bypassed revoked grant")
	}
}

func TestManagedCodexRefusesChangedNativeThreadAnchors(t *testing.T) {
	for _, kind := range []string{"directory", "created-at"} {
		t.Run(kind, func(t *testing.T) {
			r, base, worker, claim := managedRoutingFixture(t)
			if kind == "directory" {
				worker.rows[0].Cwd = "/different-workspace"
			} else {
				worker.rows[0].CreatedAt++
			}
			if _, _, err := r.Read(context.Background(), "owner", claim.Thread, func() error { return nil }); err == nil || base.reads != 0 {
				t.Fatal("changed thread anchor accepted or fell back", err)
			}
		})
	}
}

func TestManagedCodexInventoryKeepsBoundedPages(t *testing.T) {
	r, _, _, original := managedRoutingFixture(t)
	for i := 1; i < 34; i++ {
		claim := original
		claim.Thread = fmt.Sprintf("owned-%02d", i)
		claim.Directory = fmt.Sprintf("/workspace/%02d", i)
		claim.Socket = fmt.Sprintf("/private/worker-%02d/native.sock", i)
		claim.Domain.Unit = fmt.Sprintf("webmux-work-%032x.service", i)
		claim.Domain.Invocation = fmt.Sprintf("%032x", i)
		claim.Domain.Group = "/private/" + claim.Domain.Unit
		claim.Domain.Inode += uint64(i)
		if err := r.server.sessionCoord.service.RegisterManagedExecution(claim); err != nil {
			t.Fatal(err)
		}
		worker := &managedRoutingCatalog{rows: []codexNativeThread{{ID: claim.Thread, Cwd: claim.Directory, CreatedAt: claim.ThreadCreated, ObservedStatus: "active"}}}
		r.server.managedCodex.bindings[managedCodexKey(claim.Owner, claim.Thread)] = &codexManagedBinding{claim: claim, catalog: worker, current: func() error { return nil }, profile: r.profile}
	}
	page, err := r.Inventory(context.Background(), "owner", func() error { return nil })
	if err != nil || page.Partial || len(page.Pages) != 2 || len(page.Pages[0]) != 32 || len(page.Pages[1]) != 3 {
		t.Fatal("managed inventory flattened its pagination", len(page.Pages), page.Partial, err)
	}
	seen := map[string]bool{}
	for _, batch := range page.Pages {
		for _, row := range batch {
			if seen[row.ID] {
				t.Fatal("duplicate page member", row.ID)
			}
			seen[row.ID] = true
		}
	}
	if len(seen) != 35 {
		t.Fatal("lost session in managed pages", len(seen))
	}
}

func TestManagedActivitySubscriptionRetainsImmediateRegistryChange(t *testing.T) {
	r, _, _, _ := managedRoutingFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hints := r.SubscribeActivityHints(ctx, "owner")
	registry := &r.server.managedCodex
	registry.mu.Lock()
	registry.notifyHintsLocked()
	registry.mu.Unlock()
	select {
	case _, open := <-hints:
		if !open {
			t.Fatal("subscription closed before registry wake")
		}
	case <-time.After(time.Second):
		t.Fatal("registration immediately after subscription was lost")
	}
}

func TestManagedActivitySubscriptionWakesForOwnedWorkersAndEnds(t *testing.T) {
	r, base, worker, claim := managedRoutingFixture(t)
	base.hints = make(chan struct{}, 1)
	worker.hints = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	hints := r.SubscribeActivityHints(ctx, "owner")
	worker.hints <- struct{}{}
	select {
	case _, open := <-hints:
		if !open {
			t.Fatal("subscription closed")
		}
	case <-time.After(time.Second):
		t.Fatal("owned worker hint was lost")
	}
	base.hints <- struct{}{}
	select {
	case <-hints:
	case <-time.After(time.Second):
		t.Fatal("base hint was lost")
	}
	// A newly registered peer must wake the existing subscription and become
	// observable without waiting for the periodic two-second resync.
	next := &managedRoutingCatalog{hints: make(chan struct{}, 1)}
	registry := &r.server.managedCodex
	registry.mu.Lock()
	another := claim
	another.Thread = "new-owned-thread"
	registry.bindings[managedCodexKey("owner", another.Thread)] = &codexManagedBinding{claim: another, catalog: next, profile: r.profile}
	registry.notifyHintsLocked()
	registry.mu.Unlock()
	select {
	case <-hints:
	case <-time.After(time.Second):
		t.Fatal("registry change was lost")
	}
	next.hints <- struct{}{}
	select {
	case <-hints:
	case <-time.After(time.Second):
		t.Fatal("new worker hint was lost")
	}
	cancel()
	for {
		select {
		case _, open := <-hints:
			if !open {
				return
			}
		case <-time.After(time.Second):
			t.Fatal("subscription leaked after cancellation")
		}
	}
}

func TestManagedActivitySubscriptionScopesHintsAndHandlesClosedPeers(t *testing.T) {
	r, base, worker, claim := managedRoutingFixture(t)
	base.hints = make(chan struct{})
	close(base.hints) // A closed provider must not create a busy resampling loop.
	worker.hints = make(chan struct{}, 1)
	foreign := &managedRoutingCatalog{hints: make(chan struct{}, 1)}
	stale := &managedRoutingCatalog{hints: make(chan struct{}, 1)}
	registry := &r.server.managedCodex
	registry.mu.Lock()
	other := claim
	other.Owner = "other-owner"
	registry.bindings[managedCodexKey(other.Owner, other.Thread)] = &codexManagedBinding{claim: other, catalog: foreign, profile: r.profile}
	old := claim
	old.Thread = "old-profile"
	registry.bindings[managedCodexKey(old.Owner, old.Thread)] = &codexManagedBinding{claim: old, catalog: stale, profile: "superseded-profile"}
	registry.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hints := r.SubscribeActivityHints(ctx, "owner")
	foreign.hints <- struct{}{}
	stale.hints <- struct{}{}
	worker.hints <- struct{}{}
	select {
	case _, open := <-hints:
		if !open {
			t.Fatal("subscription closed")
		}
	case <-time.After(time.Second):
		t.Fatal("live peer blocked by closed provider")
	}
	select {
	case <-hints:
		t.Fatal("foreign, stale or closed provider generated invalidation")
	case <-time.After(50 * time.Millisecond):
	}
	if len(foreign.hints) != 1 || len(stale.hints) != 1 {
		t.Fatal("subscription consumed unauthorized hint")
	}
	if err := r.server.closeManagedCodex(); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case _, open := <-hints:
			if !open {
				return
			}
		case <-time.After(time.Second):
			t.Fatal("subscription leaked after registry shutdown")
		}
	}
}
