//go:build unix

package httpapi

import (
	"bytes"
	"go.yaml.in/yaml/v3"
	"testing"
)

func TestManagedCodexProfileRequiresRollbackBarrier(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	p := f.profile
	for _, tc := range []struct {
		version          int
		managed, allowed bool
	}{{1, false, true}, {1, true, false}, {2, false, false}, {2, true, true}, {3, true, true}, {4, true, false}} {
		p.Version, p.ManagedExecutions = tc.version, tc.managed
		if err := f.s.store.WriteConfig("codex-runtime.yaml", p); err != nil {
			t.Fatal(err)
		}
		_, _, err := f.s.codexRuntimeProfile("owner")
		if (err == nil) != tc.allowed {
			t.Fatal("managed profile contract", tc, err)
		}
	}
	p.Version, p.ManagedExecutions = 2, true
	raw, err := yaml.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	// Exact legacy profile fields: its KnownFields decoder and Version==1 guard
	// both reject a managed profile. No CLI fork or global endpoint rewrite.
	type legacyProfile struct {
		WorkInbox     string                    `yaml:"work_inbox,omitempty"`
		AllowCreate   bool                      `yaml:"allow_create"`
		AllowMessages bool                      `yaml:"allow_messages"`
		Version       int                       `yaml:"version"`
		WebMuxOwner   string                    `yaml:"webmux_owner"`
		NativeUID     *uint32                   `yaml:"native_uid"`
		SocketPath    string                    `yaml:"socket_path"`
		Reservations  []codexReservationProfile `yaml:"reservations"`
	}
	for _, version := range []int{2, 1} {
		p.Version = version
		raw, _ = yaml.Marshal(p)
		decoder := yaml.NewDecoder(bytes.NewReader(raw))
		decoder.KnownFields(true)
		var legacy legacyProfile
		if err = decoder.Decode(&legacy); err == nil {
			t.Fatal("legacy reader accepted managed profile", version)
		}
	}
	_, _, _, claim := managedRoutingFixture(t)
	if err = f.s.sessionCoord.service.RegisterManagedExecution(claim); err != nil {
		t.Fatal(err)
	}
	p.Version, p.ManagedExecutions = 1, false
	if err = f.s.store.WriteConfig("codex-runtime.yaml", p); err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.s.codexRuntimeProfile("owner"); err == nil {
		t.Fatal("profile downgrade ignored retained ownership")
	}
	p.Version, p.ManagedExecutions = 2, true
	if err = f.s.store.WriteConfig("codex-runtime.yaml", p); err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.s.codexRuntimeProfile("owner"); err != nil {
		t.Fatal("explicit managed profile unavailable", err)
	}
}

func TestManagedCodexDestinationRequiresVersionThreeBeforeAdmission(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	reserveRoutingDestination(t, f.s.sessionCoord.service, "reserved-thread")
	p := f.profile
	for _, version := range []int{1, 2, 3} {
		p.Version = version
		p.ManagedExecutions = version >= 2
		if err := f.s.store.WriteConfig("codex-runtime.yaml", p); err != nil {
			t.Fatal(err)
		}
		_, _, err := f.s.codexRuntimeProfile("owner")
		if (err == nil) != (version == 3) {
			t.Fatal("destination downgrade barrier", version, err)
		}
	}
}
