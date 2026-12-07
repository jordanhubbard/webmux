package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFailedReviewRemainsUnreviewedAfterAnotherWindowAndRestart(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	calls := 0
	cb := Callbacks{ObserveWindow: func(_ context.Context, position map[string]uint64) ([]Observation, error) {
		id := position["window"] % 2
		position["window"]++
		return []Observation{{ID: fmt.Sprint(id), Evidence: "unchanged"}}, nil
	}, Complete: func(context.Context, string, string, Settings) (string, error) {
		calls++
		if calls == 1 {
			return "", context.DeadlineExceeded
		}
		return `{"summary":"Checked.","actions":[]}`, nil
	}}
	e, err := New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	now = now.Add(6 * time.Minute)
	e.Tick(context.Background())
	e, err = New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Minute)
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	if calls != 3 || len(e.state.LastCalls) != 3 {
		t.Fatal("failed review suppressed coverage or lost its attempt", calls, e.state.LastCalls)
	}
}

func TestLegacyReviewCoverageAndRepairPreserveBudget(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	calls := 0
	cb := Callbacks{Observe: func(context.Context) ([]Observation, error) {
		return []Observation{{ID: "job", Evidence: "stable"}}, nil
	}, Complete: func(context.Context, string, string, Settings) (string, error) {
		calls++
		return `{"summary":"Checked.","actions":[]}`, nil
	}}
	e, err := New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	// An older writer retains only the last successful whole-window digest.
	e.state.ReviewedObservations = nil
	if err := e.saveLocked(); err != nil {
		t.Fatal(err)
	}
	e, err = New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Minute)
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	if calls != 1 || len(e.state.ReviewedObservations) != 1 || e.View().Calls != 1 {
		t.Fatal("legacy last review was forgotten or budget changed", calls, e.View().Calls)
	}
	e.state.View.Status = "blocked"
	e.state.View.Blocker = "Provider unavailable"
	if err := e.Recover(Settings{}); err != nil {
		t.Fatal(err)
	}
	if e.View().Calls != 1 {
		t.Fatal("repair reset model budget")
	}
	now = now.Add(6 * time.Minute)
	e.Tick(context.Background())
	if calls != 2 || e.View().Calls != 2 {
		t.Fatal("repair did not recheck unchanged evidence", calls, e.View().Calls)
	}
}

func TestReviewCacheYieldsToRestorableStateAndPreservesHistory(t *testing.T) {
	home := t.TempDir()
	e, err := New(home, "owner", Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.state.LastCalls = []time.Time{now}
	e.state.View.Entries = []Entry{{Kind: "review", Text: ""}}
	base, _ := json.Marshal(e.state)
	e.state.View.Entries[0].Text = strings.Repeat("x", maxEvaluatorStateBytes-len(base)-512)
	text := e.state.View.Entries[0].Text
	for i := 0; i < maxReviewedObservations+1; i++ {
		e.rememberReviewedLocked(observationDigests([]Observation{{ID: fmt.Sprint(i), Evidence: "stable"}}), now)
	}
	if len(e.state.ReviewedObservations) != maxReviewedObservations {
		t.Fatal("review history grew without a target bound")
	}
	if err := e.saveLocked(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(e.file)
	if err != nil || len(raw) > maxEvaluatorStateBytes {
		t.Fatal("review cache produced unrestorable state", len(raw), err)
	}
	e, err = New(home, "owner", Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if e.state.View.Entries[0].Text != text || len(e.state.LastCalls) != 1 {
		t.Fatal("discardable coverage changed the audit or attempt history")
	}
}
