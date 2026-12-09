//go:build darwin || linux

package httpapi

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/operatingmode"
)

func templateMaintenanceFixture(t *testing.T) *nativeCodexHTTPFixture {
	t.Helper()
	f := newNativeCodexHTTPFixture(t)
	f.profile.AllowMessages = true
	f.profile.SocketPath = filepath.Join(t.TempDir(), "app-server-control", "app-server-control.sock")
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestManagedTemplateMaintenanceHonorsModesBackoffAndEnrollment(t *testing.T) {
	f := templateMaintenanceFixture(t)
	now := time.Unix(100, 0)
	calls, exists := 0, false
	refresh := func(ctx context.Context, socket, home, directory, helper string, permit func() error) (bool, error) {
		calls++
		if err := permit(); err != nil {
			t.Fatal(err)
		}
		if socket != f.profile.SocketPath || filepath.Dir(filepath.Dir(socket)) != home || home != directory || helper != "/fixture/helper" {
			t.Fatal("wrong refresh scope")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded refresh")
		}
		return exists, nil
	}
	maintain := f.s.newManagedTemplateMaintenance("/fixture/helper", refresh, func() time.Time { return now })
	node, _ := f.s.coordinationNode()
	if _, err := operatingmode.Save(f.s.store, operatingmode.Terminal, nil); err != nil {
		t.Fatal(err)
	}
	if err := maintain(context.Background()); err != nil || calls != 0 {
		t.Fatal("Terminal mode refreshed a helper", calls, err)
	}
	if _, err := operatingmode.Save(f.s.store, operatingmode.Coordinator, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.s.sessionCoord.service.SetEnabled(node, false); err != nil {
		t.Fatal(err)
	}
	if err := maintain(context.Background()); err != nil || calls != 0 {
		t.Fatal("disabled service refreshed a helper", calls, err)
	}
	if err := f.s.sessionCoord.service.SetEnabled(node, true); err != nil {
		t.Fatal(err)
	}
	if err := maintain(context.Background()); err != nil || calls != 1 {
		t.Fatal(calls, err)
	}
	if err := maintain(context.Background()); err != nil || calls != 1 {
		t.Fatal("missing template polled without backoff", calls, err)
	}
	now = now.Add(time.Minute)
	exists = true
	if err := maintain(context.Background()); err != nil || calls != 2 {
		t.Fatal(calls, err)
	}
	now = now.Add(time.Hour)
	if err := maintain(context.Background()); err != nil || calls != 2 {
		t.Fatal("successful revision refreshed repeatedly", calls, err)
	}
	f.profile.AllowMessages = false
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	if err := maintain(context.Background()); err != nil || calls != 2 {
		t.Fatal("read-only enrollment refreshed", calls, err)
	}
	f.profile.AllowMessages = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	if err := maintain(context.Background()); err != nil || calls != 3 {
		t.Fatal("renewed enrollment not considered", calls, err)
	}
}

func TestManagedTemplateMaintenanceRevalidatesAtDispatchAndRetriesFailure(t *testing.T) {
	f := templateMaintenanceFixture(t)
	now := time.Unix(100, 0)
	calls := 0
	refresh := func(ctx context.Context, socket, home, directory, helper string, permit func() error) (bool, error) {
		calls++
		if calls == 1 {
			f.profile.AllowMessages = false
			if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
				t.Fatal(err)
			}
			if permit() == nil {
				t.Fatal("revoked profile accepted at dispatch")
			}
			return true, errors.New("private native failure must not be logged")
		}
		return true, permit()
	}
	maintain := f.s.newManagedTemplateMaintenance("/fixture/helper", refresh, func() time.Time { return now })
	if err := maintain(context.Background()); err == nil || err.Error() != "managed_coordination_template_refresh_unavailable" {
		t.Fatal("unbounded private error returned", err)
	}
	f.profile.AllowMessages = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	if err := maintain(context.Background()); err != nil || calls != 1 {
		t.Fatal("failure retried without backoff", calls, err)
	}
	now = now.Add(time.Minute)
	if err := maintain(context.Background()); err != nil || calls != 2 {
		t.Fatal("failed refresh not retried", calls, err)
	}
	if err := maintain(context.Background()); err != nil || calls != 2 {
		t.Fatal("successful refresh repeated", calls, err)
	}
}
