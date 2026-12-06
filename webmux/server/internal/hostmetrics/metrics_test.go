package hostmetrics

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func TestUnknownAndStaleNeverBecomeSpareCapacity(t *testing.T) {
	now := time.Now().UTC()
	s := blank(now)
	if !s.Valid() || !s.Fresh(now) || s.CPU.Utilization.Value != nil || s.Memory.Available.Value != nil || s.GPUStatus != "unknown" {
		t.Fatal("unknown sample lost its semantics", s)
	}
	if s.Fresh(now.Add(MaxAge)) || s.Fresh(now.Add(-6*time.Second)) {
		t.Fatal("expired or future sample admitted")
	}
	raw, _ := json.Marshal(s)
	if !strings.Contains(string(raw), `"value":null`) {
		t.Fatal("unknown values became zero")
	}
	s.CPU.Utilization = known(101, "test")
	if s.Valid() {
		t.Fatal("impossible utilization admitted")
	}
	s = blank(now)
	s.Memory.Total = known(10, "test")
	s.Memory.Available = known(11, "test")
	if s.Valid() {
		t.Fatal("impossible memory capacity admitted")
	}
	s = blank(now)
	s.ExpiresAt = now.Add(time.Hour)
	if s.Valid() {
		t.Fatal("unbounded freshness admitted")
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), -1} {
		if known(v, "test").Value != nil {
			t.Fatal("invalid kernel measurement admitted")
		}
	}
}
func TestNVIDIAInventoryPreservesUnknownAndRejectsMalformedCapacity(t *testing.T) {
	g, e := parseNVIDIA("GPU-a, NVIDIA Test, 0, 1024, 512\nGPU-b, NVIDIA Other, [N/A], 2048, [Not Supported]\n")
	if e != nil || len(g) != 2 || g[0].Utilization.Value == nil || *g[0].Utilization.Value != 0 || g[1].Utilization.Value != nil || *g[0].MemoryTotal.Value != 1073741824 {
		t.Fatal(g, e)
	}
	for _, bad := range []string{"GPU-a, Name, 101, 1, 0", "GPU-a, Name, 0, 1, 2", "GPU-a, Name, 0", "\"bad", "GPU-a, Name, 0, 1, 0\n" + strings.Repeat("GPU-a, Name, 0, 1, 0\n", 32)} {
		if _, e := parseNVIDIA(bad); e == nil {
			t.Fatal("bad inventory admitted", bad)
		}
	}
	empty, e := parseNVIDIA("")
	if e != nil || len(empty) != 0 {
		t.Fatal("empty successful inventory", empty, e)
	}
}
func TestTelemetryCacheAndCancellationAreBounded(t *testing.T) {
	var s Sampler
	if s.Latest() != nil {
		t.Fatal("unobserved hardware manufactured")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	observed := s.Sample(ctx, t.TempDir())
	if !observed.Valid() {
		t.Fatal("canceled sample malformed")
	}
	if s.Latest() != nil {
		t.Fatal("canceled probes overwrote cache")
	}
	expected := blank(time.Now().UTC())
	s.cached = expected
	// A fresh sample must be returned without attempting utilities, including
	// when the caller has no remaining probe budget.
	got := s.Sample(ctx, "/does-not-exist")
	if !got.ObservedAt.Equal(expected.ObservedAt) {
		t.Fatal("cache was not reused")
	}
}
func TestCommandOutputIsBounded(t *testing.T) {
	var out limitedOutput
	if _, e := out.Write(make([]byte, 65536)); e != nil {
		t.Fatal(e)
	}
	if _, e := out.Write([]byte("x")); e == nil || out.Len() != 65536 {
		t.Fatal("output budget bypassed")
	}
}

func TestLiveHardwareSnapshot(t *testing.T) {
	var sampler Sampler
	sample := sampler.Sample(context.Background(), t.TempDir())
	if !sample.Valid() || !sample.Fresh(time.Now()) {
		t.Fatal("live observation failed shape/freshness validation")
	}
	if sample.OS == "linux" || sample.OS == "darwin" {
		if sample.Memory.Total.Value == nil || *sample.Memory.Total.Value <= 0 || sample.Disk.Total.Value == nil || *sample.Disk.Total.Value <= 0 || sample.CPU.Load1.Value == nil {
			t.Fatal("supported native kernel measurements unavailable", sample)
		}
	}
}
