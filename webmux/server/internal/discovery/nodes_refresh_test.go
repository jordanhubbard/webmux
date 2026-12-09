package discovery

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestNodeObservationSubscriptionDoesNotLoseReplacement(t *testing.T) {
	b := &NodeBrowser{candidates: map[string]Candidate{}}
	now := time.Now()
	event := nodeEvent()
	b.observe(event, "", now)
	before, changed := b.SnapshotWithChanges(now)
	if len(before) != 1 {
		t.Fatal("initial observation missing")
	}
	event.Instance.Port++
	b.observe(event, "", now.Add(time.Second))
	select {
	case <-changed:
	default:
		t.Fatal("replacement arrived between snapshot and wait but did not wake subscriber")
	}
	after, next := b.SnapshotWithChanges(now.Add(time.Second))
	if len(after) != 1 || after[0].Port != event.Instance.Port || before[0].Port == after[0].Port {
		t.Fatal("replacement snapshot missing or previous snapshot mutated")
	}
	select {
	case <-next:
		t.Fatal("new subscription was already signalled")
	default:
	}
	event.Instance.Port = 0
	b.observe(event, "", now.Add(2*time.Second))
	select {
	case <-next:
		t.Fatal("invalid observation woke subscriber")
	default:
	}
}

func TestNodeRefreshCoalescesAndRespectsPolicyAndCancellation(t *testing.T) {
	b := &NodeBrowser{refresh: make(chan struct{}, 1), done: make(chan struct{})}
	var workers sync.WaitGroup
	for range 32 {
		workers.Go(func() { b.RequestRefresh(context.Background()) })
	}
	workers.Wait()
	select {
	case <-b.refresh:
	default:
		t.Fatal("refresh request lost")
	}
	// Draining the queue must not defeat the global one-second rate limit.
	if !b.RequestRefresh(context.Background()) || len(b.refresh) != 0 {
		t.Fatal("concurrent/coalesced caller produced another query")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if b.RequestRefresh(ctx) {
		t.Fatal("cancelled caller requested network work")
	}
	close(b.done)
	if b.RequestRefresh(context.Background()) {
		t.Fatal("closed browser accepted refresh")
	}
	if (&NodeBrowser{}).RequestRefresh(context.Background()) {
		t.Fatal("disabled browser accepted refresh")
	}
}
