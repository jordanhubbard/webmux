package httpapi

import (
	"context"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

type managedCodexRetry struct {
	profile string
	after   time.Time
}

type managedCodexAttacher func(context.Context, plane.ManagedExecution, string, func() error) (*codexManagedBinding, error)

// restore performs bounded, serialized observation recovery before native
// catalog access. Repeated requests do not repeatedly probe dead workers. It
// neither starts native work nor changes persistent ownership/custody/policy.
func (r *managedCodexCatalog) restore(ctx context.Context, owner string, assert func() error, attach managedCodexAttacher, preferred ...string) {
	if assert == nil || assert() != nil || attach == nil {
		return
	}
	registry := &r.server.managedCodex
	registry.mu.Lock()
	if registry.closed {
		registry.mu.Unlock()
		return
	}
	if registry.restoreGate == nil {
		registry.restoreGate = make(chan struct{}, 1)
	}
	gate := registry.restoreGate
	registry.mu.Unlock()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	default:
		return // The request already performing recovery owns this attempt.
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	claims, err := r.claims(owner)
	if err != nil {
		return
	}
	if len(preferred) == 1 && preferred[0] != "" {
		for i, claim := range claims {
			if claim.Thread == preferred[0] {
				claims[0], claims[i] = claims[i], claims[0]
				break
			}
		}
	}
	attempts := 0
	for _, claim := range claims {
		if ctx.Err() != nil || assert() != nil {
			return
		}
		if _, err := r.binding(claim); err == nil {
			continue
		}
		key := managedCodexKey(owner, claim.Thread)
		registry.mu.RLock()
		retryAt := registry.retry[key]
		closed := registry.closed
		registry.mu.RUnlock()
		if closed {
			return
		}
		if retryAt.profile == r.profile && time.Now().Before(retryAt.after) {
			continue
		}
		if attempts >= 8 {
			return
		}
		attempts++
		// Callbacks and native I/O must never run under the registry mutex.
		binding, err := attach(ctx, claim, r.profile, assert)
		if err == nil && (binding == nil || binding.claim != claim || binding.profile != r.profile || binding.current == nil || binding.release == nil || binding.current() != nil || assert() != nil) {
			err = errCodexUnavailable
		}
		if err != nil {
			if binding != nil && binding.release != nil {
				binding.release()
			}
			registry.mu.Lock()
			if registry.retry == nil {
				registry.retry = map[string]managedCodexRetry{}
			}
			registry.retry[key] = managedCodexRetry{profile: r.profile, after: time.Now().Add(30 * time.Second)}
			registry.mu.Unlock()
			continue
		}
		id := managedCodexKey(owner, claim.Thread)
		registry.mu.Lock()
		if registry.closed {
			registry.mu.Unlock()
			binding.release()
			return
		}
		if registry.bindings == nil {
			registry.bindings = map[string]*codexManagedBinding{}
		}
		previous := registry.bindings[id]
		registry.bindings[id] = binding
		registry.notifyHintsLocked()
		delete(registry.retry, key)
		registry.mu.Unlock()
		if previous != nil && previous.release != nil {
			previous.release() // Observation only; never stop the original job.
		}
	}
}
