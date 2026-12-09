package resourcestats

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestResourceHistoryPersistsAcrossDatabaseReopen(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()
	store, err := openStore(home, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(3 * time.Minute)
	for i, value := range []float64{10, 30} {
		sample := Sample{At: now.Add(-time.Minute + time.Duration(i)*15*time.Second), CPU: number(value), MemoryUsed: number(1024), MemoryTotal: number(2048), Network: []Device{{Name: "eth0", Read: number(value), Write: number(value * 2)}}, IO: []Device{{Name: "disk0", Read: number(value * 10), Write: number(value * 4)}}}
		if err := store.write(ctx, sample); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(home, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	for _, name := range []string{"day", "week", "month"} {
		window, _ := ParseWindow(name)
		history, err := reopened.query(ctx, window, now)
		if err != nil || !history.Valid(now) || len(history.Samples) != 1 || history.Samples[0].CPU == nil || *history.Samples[0].CPU != 20 || *history.Samples[0].Network[0].Read != 20 {
			t.Fatalf("%s: retained mean is invalid: %+v, %v", name, history, err)
		}
	}
	if _, ok := ParseWindow("year"); ok {
		t.Fatal("unbounded interval admitted")
	}
}
func TestResourceHistoryFailureDoesNotDisableLiveCollection(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "data"), []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	collector := New(home, nil)
	defer collector.Close()
	window, _ := ParseWindow("day")
	deadline := time.Now().Add(3 * time.Second)
	for {
		history := collector.History(context.Background(), window)
		if history.Latest != nil {
			if history.Storage.Persistent || history.Storage.Error != "storage_unavailable" || !history.Valid(time.Now()) {
				t.Fatalf("invalid storage failure: %+v", history)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("storage failure blocked live measurements")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestResourceHistoryHonorsRangeAndBounds(t *testing.T) {
	store, err := openStore(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	now := time.Now().UTC().Truncate(time.Hour)
	// Ordered samples cover the full month, including data outside shorter views.
	for offset := -30*24 + 1; offset <= 0; offset++ {
		sample := Sample{At: now.Add(time.Duration(offset) * time.Hour), CPU: number(25), MemoryUsed: number(1024), MemoryTotal: number(2048), Network: []Device{}, IO: []Device{}}
		if err := store.write(context.Background(), sample); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"day", "week", "month"} {
		window, _ := ParseWindow(name)
		history, err := store.query(context.Background(), window, now)
		if err != nil || !history.Valid(now) || len(history.Samples) > MaxPoints || len(history.Samples) == 0 {
			t.Fatalf("%s: invalid bounded query: %v, %d", name, err, len(history.Samples))
		}
		if history.Samples[0].At.Before(now.Add(-window.Duration)) {
			t.Fatal("query escaped selected range")
		}
	}
}
