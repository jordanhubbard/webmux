package resourcestats

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestResourceRatesResetAndObservationGaps(t *testing.T) {
	at := time.Now().UTC()
	previous := observation{sample: Sample{At: at}, cpuOK: true, cpuTotal: 100, cpuIdle: 50, network: map[string]pair{"eth0": {100, 200}}, io: map[string]pair{"disk0": {1000, 2000}}}
	next := observation{sample: Sample{At: at.Add(15 * time.Second)}, cpuOK: true, cpuTotal: 200, cpuIdle: 75, network: map[string]pair{"eth0": {250, 500}}, io: map[string]pair{"disk0": {4000, 8000}}}
	got := calculate(previous, next)
	if got.CPU == nil || *got.CPU != 75 || *got.Network[0].Read != 10 || *got.Network[0].Write != 20 || *got.IO[0].Read != 200 || *got.IO[0].Write != 400 {
		t.Fatalf("wrong deltas: %+v", got)
	}
	next.network["eth0"] = pair{1, 2}
	next.cpuTotal = 1
	got = calculate(previous, next)
	if got.CPU != nil || got.Network[0].Read != nil || got.Network[0].Write != nil {
		t.Fatal("reset counters presented as measured rates")
	}
	next.sample.At = at.Add(time.Hour)
	if got = calculate(previous, next); got.IO[0].Read != nil {
		t.Fatal("suspend gap presented as current rate")
	}
	if got = calculate(observation{}, previous); got.CPU != nil || got.Network[0].Read != nil {
		t.Fatal("first observation invented a rate")
	}
}
func TestResourceHistoryRejectsMalformedPeerData(t *testing.T) {
	now := time.Now().UTC()
	window, _ := ParseWindow("day")
	good := newHistory(window, now)
	good.Storage.Persistent = true
	good.Samples = []Sample{{At: now, CPU: number(50), Network: []Device{}, IO: []Device{}}}
	if !good.Valid(now) {
		t.Fatal("valid history rejected")
	}
	for _, value := range []float64{-1, 101, math.Inf(1), math.NaN()} {
		good.Samples[0].CPU = &value
		if good.Valid(now) {
			t.Fatal("invalid CPU accepted", value)
		}
	}
	good.Samples[0].CPU = nil
	good.Samples = append(good.Samples, good.Samples[0])
	if good.Valid(now) {
		t.Fatal("duplicate timestamps accepted")
	}
	good.Samples = good.Samples[:1]
	good.Samples[0].At = now.Add(time.Minute)
	if good.Valid(now) {
		t.Fatal("future measurement accepted")
	}
}
func TestResourceNativeProbeAndShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	sample := calculate(observation{}, observe(ctx))
	window, _ := ParseWindow("day")
	h := newHistory(window, time.Now().UTC())
	h.Storage.Persistent = true
	h.Samples = []Sample{sample}
	if !h.Valid(time.Now()) {
		t.Fatalf("native probe violated bounded contract: %+v", h)
	}
	collector := New(t.TempDir(), nil)
	collector.Close()
	if len(collector.History(context.Background(), window).Samples) > MaxPoints {
		t.Fatal("history unbounded")
	}
}
