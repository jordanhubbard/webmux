package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestReviewCooldownSkipsWorkerProbesButAllowsNativeReceipts(t *testing.T) {
	now := time.Now()
	probes, calls := 0, 0
	e, err := New(t.TempDir(), "owner", Callbacks{ObserveWindow: func(_ context.Context, position map[string]uint64) ([]Observation, error) {
		probes++
		position["worker"]++
		return []Observation{{ID: "job", Evidence: fmt.Sprint(probes)}}, nil
	}, Complete: func(context.Context, string, string, Settings) (string, error) {
		calls++
		return `{"summary":"Checked.","actions":[]}`, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	e.now = func() time.Time { return now }
	first := now
	e.Tick(context.Background())
	for step := 1; step < 10; step++ {
		now = first.Add(time.Duration(step) * 30 * time.Second)
		e.Tick(context.Background())
	}
	if probes != 1 || calls != 1 {
		t.Fatal("cooldown still probed workers", probes, calls)
	}
	if err := e.RecordNativeReceipt("codex:job", "task", "dispatch", "turn", 1); err != nil {
		t.Fatal(err)
	}
	if last := e.View().Entries; last[len(last)-1].Kind != "native_receipt" {
		t.Fatal("cooldown hid native receipt")
	}
	now = first.Add(5 * time.Minute)
	e.Tick(context.Background())
	if probes != 2 || calls != 2 {
		t.Fatal("due review did not resume", probes, calls)
	}
}

func TestReviewQuotaAllowsBoundedObservationWithoutModelCalls(t *testing.T) {
	first := time.Now()
	now := first
	probes, calls := 0, 0
	e, err := New(t.TempDir(), "owner", Callbacks{Observe: func(context.Context) ([]Observation, error) {
		probes++
		return []Observation{{ID: "job", Evidence: fmt.Sprint(probes)}}, nil
	}, Complete: func(context.Context, string, string, Settings) (string, error) {
		calls++
		return `{"summary":"Checked.","actions":[]}`, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	e.now = func() time.Time { return now }
	for i := 0; i < 6; i++ {
		now = first.Add(time.Duration(i) * 5 * time.Minute)
		e.Tick(context.Background())
	}
	// Simulate the older implementation's persisted ninety-minute deadline.
	e.state.View.NextEvaluation = first.Add(90 * time.Minute).UTC().Format(time.RFC3339Nano)
	now = first.Add(30 * time.Minute)
	e.Tick(context.Background())
	next, err := time.Parse(time.RFC3339Nano, e.View().NextEvaluation)
	if err != nil || !next.Equal(first.Add(time.Hour)) || probes != 7 || calls != 6 {
		t.Fatal("quota stopped observation or added a needless extra hour", next, probes, calls, err)
	}
	now = first.Add(time.Hour - time.Second)
	e.Tick(context.Background())
	if probes != 8 || calls != 6 {
		t.Fatal("quota wait stopped bounded observation or spent a call")
	}
	now = first.Add(time.Hour + 5*time.Minute)
	e.Tick(context.Background())
	if probes != 9 || calls != 7 {
		t.Fatal("available quota slot was skipped", probes, calls)
	}
}

func TestObservationCursorRestoresCoverageWithoutPublicControlState(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	seen := map[uint64]bool{}
	calls := 0
	changed, steerable := false, false
	cb := Callbacks{ObserveWindow: func(_ context.Context, position map[string]uint64) ([]Observation, error) {
		out := []Observation{}
		for i := 0; i < 16; i++ {
			id := position["terminals"] % 18
			position["terminals"]++
			seen[id] = true
			evidence := "stable session evidence"
			if changed && id == 5 {
				evidence = "new failure evidence"
			}
			out = append(out, Observation{ID: fmt.Sprint(id), Evidence: evidence, CanSteer: steerable && id == 5})
		}
		return out, nil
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
	if len(seen) != 16 {
		t.Fatal("first bounded window invalid", len(seen))
	}
	e, err = New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Minute)
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	if len(seen) != 18 || e.state.ObservationCursor["terminals"] != 32 {
		t.Fatal("server restoration restarted the first window", len(seen), e.state.ObservationCursor)
	}
	// Another restored rotation contains only already-reviewed identities. A
	// different bounded subset/order is not new work and must not spend quota.
	e, err = New(home, "owner", cb)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Minute)
	e.now = func() time.Time { return now }
	e.Tick(context.Background())
	if calls != 2 || e.state.ObservationCursor["terminals"] != 48 {
		t.Fatal("unchanged rotation spent another model call or stopped observation", calls, e.state.ObservationCursor)
	}
	changed = true
	now = now.Add(6 * time.Minute)
	e.Tick(context.Background())
	if calls != 3 {
		t.Fatal("changed evidence was hidden by earlier review", calls)
	}
	steerable = true
	now = now.Add(6 * time.Minute)
	e.Tick(context.Background())
	if calls != 4 {
		t.Fatal("newly available steering was hidden by earlier review", calls)
	}
	raw, _ := json.Marshal(e.View())
	if strings.Contains(string(raw), "observation_cursor") || strings.Contains(string(raw), "reviewed_observations") {
		t.Fatal("private observation state escaped public view")
	}
}
