package httpapi

import (
	"testing"
	"time"
)

func TestEvaluatorReceiptInitializationDoesNotReenterEffectGate(t *testing.T) {
	s, _ := fixture(t, "local")
	federationAccounts(t, s)
	s.operation.effects.RLock()
	unlocked := false
	defer func() {
		if !unlocked {
			s.operation.effects.RUnlock()
		}
	}()
	written := make(chan struct{})
	go func() { s.operation.effects.Lock(); s.operation.effects.Unlock(); close(written) }()
	// A failed TryRLock while our read lock is held proves the writer is queued.
	deadline := time.Now().Add(3 * time.Second)
	for s.operation.effects.TryRLock() {
		s.operation.effects.RUnlock()
		if time.Now().After(deadline) {
			t.Fatal("mode writer was not queued")
		}
		time.Sleep(time.Millisecond)
	}
	initialized := make(chan error, 1)
	go func() { _, err := s.evaluatorForUnderEffectGate("owner"); initialized <- err }()
	select {
	case err := <-initialized:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("receipt auditing deadlocked behind pending mode writer")
	}
	select {
	case <-written:
		t.Fatal("writer bypassed in-flight receipt")
	default:
	}
	s.operation.effects.RUnlock()
	unlocked = true
	select {
	case <-written:
	case <-time.After(3 * time.Second):
		t.Fatal("mode writer was stranded")
	}
}
