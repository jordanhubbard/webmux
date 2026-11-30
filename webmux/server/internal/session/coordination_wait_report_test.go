package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

type coordinationWaitingContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *coordinationWaitingContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestCoordinationLaunchReportSeparatesCallerPublicationFromOtherLaunch(t *testing.T) {
	b, _, launched := fixture(t)
	existing := create(t, b, "owner")
	<-launched
	entered, release, created := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	b.mu.Lock()
	b.launch = func(terminal.LaunchRequest, string) (process, error) {
		close(entered)
		<-release
		return fake(), nil
	}
	b.mu.Unlock()
	var releasing sync.Once
	defer func() { releasing.Do(func() { close(release) }); <-created }()
	go func() {
		_, err := b.Create("owner", CreateRequest{Hostname: "localhost", Username: "alice", Transport: "exec", ExecCommand: "blocked"})
		created <- err
	}()
	<-entered
	var pending Session
	if err := b.WithCoordinationSnapshot(func(all []Session) error { pending = all[len(all)-1]; return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &coordinationWaitingContext{Context: ctx, waiting: make(chan struct{})}
	type result struct {
		report CoordinationLaunchWait
		err    error
	}
	finished := make(chan result, 1)
	go func() {
		report, err := b.WaitCoordinationLaunchReport(observed, pending.Owner, pending.ID)
		finished <- result{report, err}
	}()
	select {
	case <-observed.waiting:
	case <-time.After(time.Second):
		t.Fatal("caller never reached its unpublished-provider wait")
	}
	// Another pending provider must not be counted as this live caller's wait.
	report, err := b.WaitCoordinationLaunchReport(ctx, existing.Owner, existing.ID)
	if err != nil || report.LockAcquisitions != 1 || report.PublicationWaits != 0 || report.Publication != 0 {
		t.Fatal("other provider contaminated live caller's wait report", report, err)
	}
	cancel()
	select {
	case got := <-finished:
		// The Done barrier proves the select was reached; counts prove which
		// wait occurred. Native Windows can measure zero within one clock tick.
		if !errors.Is(got.err, context.Canceled) || got.report.LockAcquisitions != 1 || got.report.PublicationWaits != 1 || got.report.Publication < 0 {
			t.Fatalf("lost caller publication wait or cancellation: report=%+v err=%v", got.report, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("publication diagnostics changed caller cancellation")
	}
	// Missing/foreign callers keep their original refusal; diagnostics grant no access.
	for _, caller := range []struct{ owner, id string }{{"foreign", existing.ID}, {"owner", "missing"}} {
		report, err := b.WaitCoordinationLaunchReport(context.Background(), caller.owner, caller.id)
		if !errors.Is(err, ErrNotFound) || report.PublicationWaits != 0 {
			t.Fatal("wait report changed ownership refusal", report, err)
		}
	}
}
