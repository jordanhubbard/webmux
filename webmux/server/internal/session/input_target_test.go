package session

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func TestInputTargetFenceRetainsLegacyAndNativeGenerationPolicy(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "owner")
	p := <-launched
	b.mu.Lock()
	e := b.entries[s.ID]
	generation := e.generation
	target := inputTarget(e.run.inputNonce, e.run.inputEpoch.Load())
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

func TestInputTargetCannotRepeatAcrossSessionsOrBrokerRestore(t *testing.T) {
	b, store, launched := fixture(t)
	s := create(t, b, "owner")
	<-launched
	other := create(t, b, "owner")
	otherProcess := <-launched
	b.mu.Lock()
	original := b.entries[s.ID].run
	otherRun := b.entries[other.ID].run
	target := inputTarget(original.inputNonce, original.inputEpoch.Load())
	otherTarget := inputTarget(otherRun.inputNonce, otherRun.inputEpoch.Load())
	b.mu.Unlock()
	if target == otherTarget || original.inputNonce == "" {
		t.Fatal("separate live runs reused an input target")
	}
	if err := b.InputAtTarget("owner", other.ID, "wrong-session", target, nil); !errors.Is(err, ErrInputTargetChanged) {
		t.Fatal("another session accepted the original target", err)
	}
	select {
	case got := <-otherProcess.input:
		t.Fatal("cross-session input reached the provider", got)
	default:
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(store.Home, "data", "sessions", "sessions.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), original.inputNonce) || strings.Contains(string(raw), "input_nonce") || strings.Contains(string(raw), "input_target") {
		t.Fatal("ephemeral input identity was persisted")
	}
	processes := map[string]*fakeProcess{}
	restored, err := newBroker(store, nil, func(request terminal.LaunchRequest, _ string) (process, error) {
		p := fake()
		processes[request.SessionID] = p
		return p, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if err := restored.Restore(); err != nil {
		t.Fatal(err)
	}
	restored.mu.Lock()
	next := restored.entries[s.ID].run
	nextTarget := inputTarget(next.inputNonce, next.inputEpoch.Load())
	restored.mu.Unlock()
	if original.generation != next.generation || original.inputEpoch.Load() != next.inputEpoch.Load() {
		t.Fatal("fixture did not reproduce counter reuse after restore")
	}
	if target == nextTarget {
		t.Fatal("restoring the same session reused an input target")
	}
	if err := restored.InputAtTarget("owner", s.ID, "old-upload", target, nil); !errors.Is(err, ErrInputTargetChanged) {
		t.Fatal("restored session accepted input from before controller restart", err)
	}
	if err := restored.InputAtTarget("owner", s.ID, "fresh", nextTarget, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-processes[s.ID].input:
		if got != "fresh" {
			t.Fatal("stale input reached restored provider", got)
		}
	case <-time.After(time.Second):
		t.Fatal("fresh restored input was not delivered")
	}
}

func TestInputTargetInvalidatesAtWaitingAndNormalRecovery(t *testing.T) {
	for _, source := range []string{"host-snapshot", "terminal-hint"} {
		t.Run(source, func(t *testing.T) {
			b, p, s := controlFixture(t, false)
			b.mu.Lock()
			e := b.entries[s.ID]
			r := e.run
			b.mu.Unlock()
			p.mu.Lock()
			p.mode = "active"
			p.revision++
			p.mu.Unlock()
			b.syncRecovery(e, r)
			viewer, err := b.Join("owner", s.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Leave("owner", s.ID, viewer.ID)
			b.mu.Lock()
			originalTarget := inputTarget(r.inputNonce, r.inputEpoch.Load())
			b.mu.Unlock()
			r.inputGate <- struct{}{}
			gateHeld := true
			defer func() {
				if gateHeld {
					<-r.inputGate
				}
			}()
			if err := b.InputAtTarget("owner", s.ID, "queued-old-path", originalTarget, nil); err != nil {
				t.Fatal(err)
			}
			p.mu.Lock()
			p.mode, p.controlInstance = "waiting", "next-waiting-worker"
			p.revision++
			p.mu.Unlock()
			if source == "terminal-hint" {
				sendRecovery(t, b, s.ID, p.fakeProcess, recovery.Event{Kind: "control", Mode: "waiting", Instance: "next-waiting-worker"})
				eventually(t, func() bool {
					b.mu.Lock()
					defer b.mu.Unlock()
					return r.recoveryControl != nil && r.recoveryControl.Mode == "waiting"
				})
			}
			b.syncRecovery(e, r)
			b.mu.Lock()
			waitingEpoch := r.inputEpoch.Load()
			waitingTarget := inputTarget(r.inputNonce, waitingEpoch)
			b.mu.Unlock()
			if waitingTarget == originalTarget {
				t.Fatal("waiting provider retained the active input target")
			}
			b.syncRecovery(e, r)
			if r.inputEpoch.Load() != waitingEpoch {
				t.Fatal("repeated waiting snapshot invalidated the same boundary again")
			}
			if target := nextInputTarget(t, viewer); target != "" {
				t.Fatal("waiting boundary did not revoke the browser input target", target)
			}
			request := previewAction(t, b, s.ID, "shell")
			if _, err := b.Recover("owner", s.ID, request); err != nil {
				t.Fatal(err)
			}
			b.mu.Lock()
			freshTarget := inputTarget(r.inputNonce, r.inputEpoch.Load())
			b.mu.Unlock()
			if freshTarget == waitingTarget {
				t.Fatal("normal recovery retained a token from its waiting pane")
			}
			for _, stale := range []string{originalTarget, waitingTarget} {
				if err := b.InputAtTarget("owner", s.ID, "delayed-path", stale, nil); !errors.Is(err, ErrInputTargetChanged) {
					t.Fatal("normal recovery accepted an old input target", err)
				}
			}
			<-r.inputGate
			gateHeld = false
			if err := b.InputAtTarget("owner", s.ID, "fresh", freshTarget, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-p.input:
				if got != "fresh" {
					t.Fatal("queued input reached the replacement", got)
				}
			case <-time.After(time.Second):
				t.Fatal("normal recovery did not admit fresh input")
			}
			if target := nextInputTarget(t, viewer); target != "" {
				t.Fatal("normal recovery did not revoke waiting-pane input on admission", target)
			}
			if target := nextInputTarget(t, viewer); target != freshTarget {
				t.Fatal("normal recovery did not publish its new input target", target)
			}
		})
	}
}

func nextInputTarget(t *testing.T, viewer *Viewer) string {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-viewer.Ready():
			event := viewer.Take()
			if event["type"] == "input_target" {
				target, ok := event["input_target"].(string)
				if !ok {
					t.Fatal("input target event has no string target", event)
				}
				return target
			}
		case <-timer.C:
			t.Fatal("input target was not published")
			return ""
		}
	}
}

func TestInputTargetRevokesTokensIssuedDuringPendingRecovery(t *testing.T) {
	for _, mode := range []string{"consumed", "active", "absent"} {
		t.Run(mode, func(t *testing.T) {
			b, _, launched := fixture(t)
			s := create(t, b, "owner")
			p := <-launched
			b.mu.Lock()
			e := b.entries[s.ID]
			r := e.run
			b.setRecoveryControlLocked(e, r, &recovery.Event{Kind: "control", Mode: "waiting", Instance: "waiter"})
			// New recovery admission revokes the previous target before its RPC.
			// A viewer joining while that RPC is pending still sees this new epoch.
			b.invalidateInputTargetLocked(e, r)
			b.mu.Unlock()
			viewer, err := b.Join("owner", s.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Leave("owner", s.ID, viewer.ID)
			event(t, viewer, "viewer_join")
			status := event(t, viewer, "status")
			waitingTarget, ok := status["input_target"].(string)
			if !ok || waitingTarget == "" {
				t.Fatal("fixture did not observe a target while recovery was pending", status)
			}
			var next *recovery.Event
			if mode != "absent" {
				next = &recovery.Event{Kind: "control", Mode: mode, Instance: "waiter"}
			}
			b.mu.Lock()
			b.setRecoveryControlLocked(e, r, next)
			freshTarget := inputTarget(r.inputNonce, r.inputEpoch.Load())
			b.mu.Unlock()
			if freshTarget == waitingTarget {
				t.Fatal("leaving recovery reused a waiting-pane token")
			}
			if got := nextInputTarget(t, viewer); got != freshTarget {
				t.Fatal("fresh target was not published", got)
			}
			if err := b.InputAtTarget("owner", s.ID, "old-path", waitingTarget, nil); !errors.Is(err, ErrInputTargetChanged) {
				t.Fatal("waiting token reached the replacement", err)
			}
			if err := b.InputAtTarget("owner", s.ID, "fresh", freshTarget, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-p.input:
				if got != "fresh" {
					t.Fatal("waiting input reached the successor", got)
				}
			case <-time.After(time.Second):
				t.Fatal("successor did not accept fresh input")
			}
		})
	}
}
