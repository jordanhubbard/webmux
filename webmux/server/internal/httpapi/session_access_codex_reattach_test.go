//go:build unix

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func TestManagedCodexRestoreUsesRetainedClaimsAndDoesNotReplayLiveBindings(t *testing.T) {
	r, base, worker, claim := managedRoutingFixture(t)
	r.server.managedCodex.bindings = nil
	calls := 0
	attach := func(_ context.Context, observed plane.ManagedExecution, key string, assert func() error) (*codexManagedBinding, error) {
		calls++
		if observed != claim || key != r.profile || assert() != nil {
			t.Fatal("reattachment lost retained ownership")
		}
		return &codexManagedBinding{claim: claim, profile: key, catalog: worker, current: func() error { return nil }, release: worker.Close}, nil
	}
	allow := func() error { return nil }
	r.restore(context.Background(), "owner", allow, attach)
	if calls != 1 {
		t.Fatal("missing observation not restored", calls)
	}
	if _, _, err := r.Read(context.Background(), "owner", claim.Thread, allow); err != nil || base.reads != 0 {
		t.Fatal("restored route used shared history", err)
	}
	r.restore(context.Background(), "owner", allow, attach)
	if calls != 1 {
		t.Fatal("healthy native connection reattached unnecessarily", calls)
	}
	rows, err := r.server.sessionCoord.service.ManagedExecutions("owner")
	if err != nil || len(rows) != 1 || rows[0] != claim {
		t.Fatal("reattachment changed persistent custody", rows, err)
	}
}

func TestManagedCodexRestoreBacksOffFailuresAndKeepsSharedFallbackForbidden(t *testing.T) {
	r, base, _, claim := managedRoutingFixture(t)
	r.server.managedCodex.bindings = nil
	calls := 0
	attach := func(context.Context, plane.ManagedExecution, string, func() error) (*codexManagedBinding, error) {
		calls++
		return nil, errors.New("original worker unavailable")
	}
	allow := func() error { return nil }
	for i := 0; i < 3; i++ {
		r.restore(context.Background(), "owner", allow, attach)
	}
	if calls != 1 {
		t.Fatal("dead worker repeatedly probed", calls)
	}
	r.profile = "fresh-enrollment"
	r.restore(context.Background(), "owner", allow, attach)
	if calls != 2 {
		t.Fatal("new enrollment remained blocked by old-profile backoff", calls)
	}
	if _, _, err := r.Read(context.Background(), "owner", claim.Thread, allow); err == nil || base.reads != 0 {
		t.Fatal("failed restore adopted shared history", err)
	}
}

func TestManagedCodexRestoreBoundsWorkAndPrioritizesRequestedSession(t *testing.T) {
	r, _, _, original := managedRoutingFixture(t)
	r.server.managedCodex.bindings = nil
	preferred := "requested-worker"
	for i := 1; i < 9; i++ {
		claim := original
		claim.Thread = fmt.Sprintf("owned-%02d", i)
		if i == 8 {
			claim.Thread = preferred
		}
		claim.Socket = fmt.Sprintf("/private/recover-%02d/native.sock", i)
		claim.Domain.Unit = fmt.Sprintf("webmux-work-%032x.service", i)
		claim.Domain.Invocation = fmt.Sprintf("%032x", i)
		claim.Domain.Group = "/private/" + claim.Domain.Unit
		claim.Domain.Inode += uint64(i)
		if err := r.server.sessionCoord.service.RegisterManagedExecution(claim); err != nil {
			t.Fatal(err)
		}
	}
	order := []string{}
	attach := func(_ context.Context, claim plane.ManagedExecution, key string, _ func() error) (*codexManagedBinding, error) {
		order = append(order, claim.Thread)
		worker := &managedRoutingCatalog{rows: []codexNativeThread{{ID: claim.Thread, Cwd: claim.Directory, CreatedAt: claim.ThreadCreated, ObservedStatus: "idle"}}}
		return &codexManagedBinding{claim: claim, profile: key, catalog: worker, current: func() error { return nil }, release: worker.Close}, nil
	}
	allow := func() error { return nil }
	r.restore(context.Background(), "owner", allow, attach, preferred)
	if len(order) != 8 || order[0] != preferred {
		t.Fatal("recovery was unbounded or delayed selected session", order)
	}
	r.restore(context.Background(), "owner", allow, attach)
	if len(order) != 9 {
		t.Fatal("next recovery request repeated healthy connections or lost remaining work", order)
	}
}

func TestManagedCodexRestoreRejectsChangedProofRevokedGrantAndClosedRegistry(t *testing.T) {
	for _, kind := range []string{"claim", "profile", "dead-peer", "grant", "closed"} {
		t.Run(kind, func(t *testing.T) {
			r, base, worker, claim := managedRoutingFixture(t)
			r.server.managedCodex.bindings = nil
			released := 0
			allow := func() error { return nil }
			attach := func(context.Context, plane.ManagedExecution, string, func() error) (*codexManagedBinding, error) {
				b := &codexManagedBinding{claim: claim, profile: r.profile, catalog: worker, current: func() error { return nil }, release: func() error { released++; return nil }}
				switch kind {
				case "claim":
					b.claim.PID++
				case "profile":
					b.profile = "changed-profile"
				case "dead-peer":
					b.current = func() error { return errCodexUnavailable }
				case "grant":
					allow = func() error { return errCodexUnavailable }
				case "closed":
					r.server.managedCodex.closed = true
				}
				return b, nil
			}
			// The assertion captures current grant state, as real callbacks do.
			r.restore(context.Background(), "owner", func() error { return allow() }, attach)
			if released != 1 {
				t.Fatal("refused observation leaked its connection", released)
			}
			if _, _, err := r.Read(context.Background(), "owner", claim.Thread, func() error { return nil }); err == nil || base.reads != 0 {
				t.Fatal("changed observation admitted", err)
			}
		})
	}
}

func TestManagedCodexFallbackViewKeepsStableGenerationAndRecoversSharedDaemon(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	// Retain a private claim so an absent global endpoint can bootstrap a
	// managed-only view. The worker itself is unavailable in this fixture.
	_, _, _, claim := managedRoutingFixture(t)
	claim.Owner = "owner"
	if err := f.s.sessionCoord.service.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	p := f.profile
	p.Version, p.ManagedExecutions = 2, true
	p.SocketPath += ".absent"
	if err := f.s.store.WriteConfig("codex-runtime.yaml", p); err != nil {
		t.Fatal(err)
	}
	p, key, err := f.s.codexRuntimeProfile("owner")
	if err != nil {
		t.Fatal(err)
	}
	first, generation, err := f.s.codexCatalogFor(context.Background(), p, key)
	if err != nil || generation == "" {
		t.Fatal("managed-only view could not bootstrap", err)
	}
	second, again, err := f.s.codexCatalogFor(context.Background(), p, key)
	if err != nil || first != second || generation != again {
		t.Fatal("missing shared daemon churned session identities", err)
	}
	if err = os.Symlink(f.profile.SocketPath, p.SocketPath); err != nil {
		t.Fatal(err)
	}
	first.(*managedCodexCatalog).probeAfter = time.Time{}
	recovered, updated, err := f.s.codexCatalogFor(context.Background(), p, key)
	if err != nil || recovered == first || updated == generation || recovered.(*managedCodexCatalog).fallback {
		t.Fatal("recovered shared daemon did not refresh catalog incarnation", err)
	}
}
