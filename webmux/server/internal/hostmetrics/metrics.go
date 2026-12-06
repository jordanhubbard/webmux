// Package hostmetrics collects bounded observations, not placement authority.
// No caller may choose a command, filesystem path or GPU query through the API.
package hostmetrics

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const Contract = "webmux-host-metrics/v1"
const MaxAge = 45 * time.Second

// A nil value always means unknown. Zero is a measured value, never a fallback.
type Metric struct {
	Value  *float64 `json:"value"`
	Source string   `json:"source"`
	Reason string   `json:"reason,omitempty"`
}
type CPU struct {
	Logical     int    `json:"logical_cpus"`
	Utilization Metric `json:"utilization_percent"`
	Load1       Metric `json:"load_1m"`
}
type Memory struct {
	Total     Metric `json:"total_bytes"`
	Available Metric `json:"available_bytes"`
	Pressure  Metric `json:"pressure_stall_percent_10s"`
}
type Swap struct {
	Total Metric `json:"total_bytes"`
	Used  Metric `json:"used_bytes"`
	In    Metric `json:"in_bytes_per_second"`
	Out   Metric `json:"out_bytes_per_second"`
}
type Disk struct {
	Scope     string `json:"scope"`
	Total     Metric `json:"total_bytes"`
	Available Metric `json:"available_bytes"`
}
type GPU struct {
	ID          string `json:"id"`
	Vendor      string `json:"vendor"`
	Model       string `json:"model"`
	Utilization Metric `json:"utilization_percent"`
	MemoryTotal Metric `json:"vram_total_bytes"`
	MemoryUsed  Metric `json:"vram_used_bytes"`
}
type Snapshot struct {
	Contract   string    `json:"contract"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	ObservedAt time.Time `json:"observed_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	CPU        CPU       `json:"cpu"`
	Memory     Memory    `json:"memory"`
	Swap       Swap      `json:"swap"`
	Disk       Disk      `json:"disk"`
	GPUs       []GPU     `json:"gpus"`
	GPUStatus  string    `json:"gpu_status"`
}

func unknown(reason string) Metric { return Metric{Source: "unavailable", Reason: reason} }
func known(v float64, source string) Metric {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return unknown("invalid measurement")
	}
	return Metric{Value: &v, Source: source}
}
func blank(now time.Time) Snapshot {
	u := unknown("unsupported or unavailable")
	return Snapshot{Contract: Contract, OS: runtime.GOOS, Arch: runtime.GOARCH, ObservedAt: now, ExpiresAt: now.Add(MaxAge), CPU: CPU{Logical: runtime.NumCPU(), Utilization: u, Load1: u}, Memory: Memory{u, u, u}, Swap: Swap{u, u, u, u}, Disk: Disk{"webmux-home", u, u}, GPUs: []GPU{}, GPUStatus: "unknown"}
}

// Fresh validates time separately from shape. Consumers must check both before
// considering a host for placement; an old but valid sample has no spare capacity.
func (s Snapshot) Fresh(now time.Time) bool {
	return s.Valid() && !s.ObservedAt.After(now.Add(5*time.Second)) && now.Before(s.ExpiresAt)
}
func (s Snapshot) Valid() bool {
	if s.Contract != Contract || s.ObservedAt.IsZero() || !s.ExpiresAt.After(s.ObservedAt) || s.ExpiresAt.Sub(s.ObservedAt) > MaxAge || len(s.OS) > 32 || len(s.Arch) > 32 || s.CPU.Logical < 1 || s.CPU.Logical > 1<<20 || s.Disk.Scope != "webmux-home" || len(s.GPUs) > 32 || (s.GPUStatus != "unknown" && s.GPUStatus != "observed") {
		return false
	}
	metrics := []Metric{s.CPU.Utilization, s.CPU.Load1, s.Memory.Total, s.Memory.Available, s.Memory.Pressure, s.Swap.Total, s.Swap.Used, s.Swap.In, s.Swap.Out, s.Disk.Total, s.Disk.Available}
	for _, g := range s.GPUs {
		if !safeText(g.ID, 128) || !safeText(g.Model, 128) || g.Vendor != "nvidia" {
			return false
		}
		metrics = append(metrics, g.Utilization, g.MemoryTotal, g.MemoryUsed)
	}
	for _, m := range metrics {
		if !safeText(m.Source, 128) || len(m.Reason) > 128 || strings.ContainsFunc(m.Reason, unicode.IsControl) {
			return false
		}
		if m.Value == nil {
			if m.Reason == "" {
				return false
			}
		} else if math.IsNaN(*m.Value) || math.IsInf(*m.Value, 0) || *m.Value < 0 || m.Reason != "" {
			return false
		}
	}
	if !percent(s.CPU.Utilization) || !percent(s.Memory.Pressure) {
		return false
	}
	for _, g := range s.GPUs {
		if !percent(g.Utilization) || !within(g.MemoryUsed, g.MemoryTotal) {
			return false
		}
	}
	return within(s.Memory.Available, s.Memory.Total) && within(s.Swap.Used, s.Swap.Total) && within(s.Disk.Available, s.Disk.Total)
}
func safeText(s string, n int) bool {
	return s != "" && len(s) <= n && !strings.ContainsFunc(s, unicode.IsControl)
}
func percent(m Metric) bool   { return m.Value == nil || *m.Value <= 100 }
func within(a, b Metric) bool { return a.Value == nil || b.Value == nil || *a.Value <= *b.Value }

type counters struct {
	cpuTotal, cpuIdle, swapIn, swapOut float64
	at                                 time.Time
	cpu, swap                          bool
}
type Sampler struct {
	mu       sync.RWMutex
	sampleMu sync.Mutex
	cached   Snapshot
	previous counters
}

// Sample coalesces callers for ten seconds. Commands have a shared three-second
// deadline and 64KiB output cap. There is no terminal-mode ticker or subprocess.
func (s *Sampler) Sample(ctx context.Context, home string) Snapshot {
	s.sampleMu.Lock()
	defer s.sampleMu.Unlock()
	now := time.Now().UTC()
	s.mu.RLock()
	cached := s.cached
	s.mu.RUnlock()
	if cached.Contract != "" && now.Sub(cached.ObservedAt) < 10*time.Second {
		return cached
	}
	if ctx.Err() != nil {
		return blank(now)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out := blank(now)
	next := collect(ctx, home, &out)
	next.at = now
	elapsed := now.Sub(s.previous.at).Seconds()
	if next.cpu && s.previous.cpu && elapsed >= 1 && next.cpuTotal > s.previous.cpuTotal && next.cpuIdle >= s.previous.cpuIdle {
		out.CPU.Utilization = known(100*(1-(next.cpuIdle-s.previous.cpuIdle)/(next.cpuTotal-s.previous.cpuTotal)), "kernel counter interval")
	}
	if next.swap && s.previous.swap && elapsed >= 1 && next.swapIn >= s.previous.swapIn && next.swapOut >= s.previous.swapOut {
		out.Swap.In = known((next.swapIn-s.previous.swapIn)/elapsed, "kernel counter interval")
		out.Swap.Out = known((next.swapOut-s.previous.swapOut)/elapsed, "kernel counter interval")
	}
	s.previous = next
	gpuOutput, err := command(ctx, "nvidia-smi", "--query-gpu=uuid,name,utilization.gpu,memory.total,memory.used", "--format=csv,noheader,nounits")
	if err == nil {
		if g, e := parseNVIDIA(string(gpuOutput)); e == nil {
			out.GPUs = g
			out.GPUStatus = "observed"
		}
	}
	if ctx.Err() != nil {
		return out
	}
	s.mu.Lock()
	s.cached = out
	s.mu.Unlock()
	return out
}

var errLimit = errors.New("measurement output exceeded limit")

type limitedOutput struct{ bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 65536 {
		return 0, errLimit
	}
	return b.Buffer.Write(p)
}
func command(ctx context.Context, name string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, name, args...)
	var out limitedOutput
	c.Stdout = &out
	c.Stderr = io.Discard
	c.WaitDelay = 250 * time.Millisecond
	err := c.Run()
	return out.Bytes(), err
}
func parseNVIDIA(raw string) ([]GPU, error) {
	rows, err := csv.NewReader(strings.NewReader(raw)).ReadAll()
	if err != nil || len(rows) > 32 {
		return nil, errors.New("invalid GPU inventory")
	}
	out := []GPU{}
	for _, row := range rows {
		if len(row) != 5 {
			return nil, errors.New("invalid GPU row")
		}
		for i := range row {
			row[i] = strings.TrimSpace(row[i])
		}
		if !safeText(row[0], 128) || !safeText(row[1], 128) {
			return nil, errors.New("invalid GPU identity")
		}
		metric := func(raw string, mult float64) Metric {
			v, e := strconv.ParseFloat(raw, 64)
			if e != nil {
				return unknown("driver reports unavailable")
			}
			return known(v*mult, "nvidia-smi")
		}
		g := GPU{ID: row[0], Vendor: "nvidia", Model: row[1], Utilization: metric(row[2], 1), MemoryTotal: metric(row[3], 1048576), MemoryUsed: metric(row[4], 1048576)}
		if !percent(g.Utilization) || !within(g.MemoryUsed, g.MemoryTotal) {
			return nil, errors.New("invalid GPU capacity")
		}
		out = append(out, g)
	}
	return out, nil
}

// Latest never launches a probe. Callers can include it in terminal/peer views
// without tying their latency to hardware utilities. Expiry remains explicit.
func (s *Sampler) Latest() *Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cached.Contract == "" {
		return nil
	}
	out := s.cached
	return &out
}
