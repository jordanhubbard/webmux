package coordination

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// A waiter must never occupy the writer: under the previous probing wait a
// blocked waiter received the slot on release, so the next nonblocking view saw
// a phantom busy writer and concurrent scoped views could livelock (#722).
func TestLedgerWriterWaitDoesNotReserveWriter(t *testing.T) {
	service := New(t.TempDir())
	t.Cleanup(func() { _ = service.Close() })
	db, err := service.database()
	if err != nil {
		t.Fatal(err)
	}
	holding, release := make(chan struct{}), make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- db.Update(func(*bolt.Tx) error {
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	const waiters = 4
	var wg sync.WaitGroup
	waited := make(chan error, waiters)
	for range waiters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			waited <- service.WaitForLedgerWriter(context.Background())
		}()
	}
	// Give the waiters time to block on the active transaction.
	time.Sleep(50 * time.Millisecond)
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
	if err := db.tryUpdate(func(*bolt.Tx) error { return nil }); err != nil {
		t.Fatalf("nonblocking update after release reported %v while only waiters remained", err)
	}
	wg.Wait()
	close(waited)
	for err := range waited {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestLedgerWriterWaitHonorsContextAndIdleWriter(t *testing.T) {
	service := New(t.TempDir())
	t.Cleanup(func() { _ = service.Close() })
	if err := service.WaitForLedgerWriter(context.Background()); err != nil {
		t.Fatalf("idle writer wait: %v", err)
	}
	db, err := service.database()
	if err != nil {
		t.Fatal(err)
	}
	holding, release := make(chan struct{}), make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- db.Update(func(*bolt.Tx) error {
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	if err := db.tryUpdate(func(*bolt.Tx) error { return nil }); !errors.Is(err, ErrLedgerWriterBusy) {
		t.Fatalf("active writer: got %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := service.WaitForLedgerWriter(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled wait: got %v", err)
	}
	close(release)
	if err := <-held; err != nil {
		t.Fatal(err)
	}
}

// Concurrent nonblocking writers that wait between attempts must all finish.
func TestLedgerWriterConcurrentRetriesMakeProgress(t *testing.T) {
	service := New(t.TempDir())
	t.Cleanup(func() { _ = service.Close() })
	db, err := service.database()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const workers, rounds = 4, 25
	errs := make(chan error, workers)
	for range workers {
		go func() {
			for done := 0; done < rounds; {
				err := db.tryUpdate(func(*bolt.Tx) error { return nil })
				if err == nil {
					done++
					continue
				}
				if !errors.Is(err, ErrLedgerWriterBusy) {
					errs <- err
					return
				}
				if err = service.WaitForLedgerWriter(ctx); err != nil {
					errs <- err
					return
				}
			}
			errs <- nil
		}()
	}
	for range workers {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}
