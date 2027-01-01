package session

import (
	"errors"
	"testing"
	"time"
)

func TestInputTargetFenceRetainsLegacyAndNativeGenerationPolicy(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "owner")
	p := <-launched
	b.mu.Lock()
	e := b.entries[s.ID]
	generation := e.generation
	target := inputTarget(generation, e.run.inputEpoch.Load())
	b.mu.Unlock()

	for _, tc := range []struct {
		name string
		send func() error
	}{
		{"legacy", func() error { return b.InputIfConnected("owner", s.ID, "legacy") }},
		{"legacy-native", func() error { return b.InputAtGeneration("owner", s.ID, "legacy-native", generation) }},
		{"tagged", func() error { return b.InputAtTarget("owner", s.ID, "tagged", target, nil) }},
		{"tagged-native", func() error { return b.InputAtTarget("owner", s.ID, "tagged-native", target, &generation) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.send(); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-p.input:
				if got != tc.name {
					t.Fatalf("input = %q, want %q", got, tc.name)
				}
			case <-time.After(time.Second):
				t.Fatal("input was not delivered")
			}
		})
	}
	if err := b.InputAtTarget("owner", s.ID, "wrong-target", target+"-stale", nil); !errors.Is(err, ErrInputTargetChanged) {
		t.Fatalf("stale target: %v", err)
	}
	staleGeneration := generation + 1
	if err := b.InputAtTarget("owner", s.ID, "wrong-generation", target, &staleGeneration); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatalf("target bypassed native generation fence: %v", err)
	}
	if err := b.InputAtTarget("other", s.ID, "wrong-owner", target, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("target bypassed ownership: %v", err)
	}
	select {
	case got := <-p.input:
		t.Fatalf("refused input reached provider: %q", got)
	default:
	}
}
