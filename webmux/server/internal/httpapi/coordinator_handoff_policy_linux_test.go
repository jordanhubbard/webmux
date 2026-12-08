//go:build linux

package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

func TestReceiverFactoryRequiresOwnerPermissionAndRejectsPolicyChanges(t *testing.T) {
	s, _ := fixture(t, "local")
	uid := uint32(os.Geteuid())
	p := codexRuntimeProfile{Version: 3, ManagedExecutions: true, WebMuxOwner: "owner", NativeUID: &uid, SocketPath: filepath.Join(t.TempDir(), "unrelated.sock"), Reservations: []codexReservationProfile{{Path: filepath.Join(t.TempDir(), "privacy.json"), ApplicationID: "migration-policy-fixture"}}}
	if err := s.store.WriteConfig("codex-runtime.yaml", p); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	allow := func() error { return nil }
	if _, err := s.destinationController(ctx, "owner", allow); !errors.Is(err, handoffpolicy.ErrDenied) {
		t.Fatal("factory ignored default receive denial", err)
	}
	v, err := handoffpolicy.Load(s.store, "owner")
	if err != nil {
		t.Fatal(err)
	}
	v, err = handoffpolicy.Update(s.store, "owner", v.Revision, handoffpolicy.Policy{Receive: true, Peers: []string{"permitted-source"}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.destinationController(ctx, "owner", allow)
	if err != nil {
		t.Fatal(err)
	}
	r := plane.DestinationHandoff{Launch: plane.DestinationLaunch{SourceRoute: plane.HandoffSourceRoute{Peer: "unapproved"}}}
	if err = c.Authorize(r); !errors.Is(err, handoffpolicy.ErrDenied) {
		t.Fatal("factory admitted an unapproved source", err)
	}
	r.Launch.SourceRoute.Peer = "permitted-source"
	if err = c.Authorize(r); err != nil {
		t.Fatal("approved source denied", err)
	}
	if err = c.Assert(); err != nil {
		t.Fatal(err)
	}
	if _, err = handoffpolicy.Update(s.store, "owner", v.Revision, handoffpolicy.Policy{}); err != nil {
		t.Fatal(err)
	}
	if err = c.Assert(); !errors.Is(err, handoffpolicy.ErrDenied) {
		t.Fatal("in-flight controller retained revoked policy", err)
	}
	if _, err = s.destinationController(ctx, "owner", allow); !errors.Is(err, handoffpolicy.ErrDenied) {
		t.Fatal("fresh controller ignored revocation", err)
	}
}
