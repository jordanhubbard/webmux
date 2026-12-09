// Package resourcestats provides bounded, host-wide operational telemetry.
// It has no dependency on agent coordination, an LLM, or terminal contents.
package resourcestats

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	netstats "github.com/shirou/gopsutil/v4/net"
)

const Interval = 15 * time.Second
const MaxDevices = 16

type Device struct {
	Name  string   `json:"name"`
	Read  *float64 `json:"read_bytes_per_second"`
	Write *float64 `json:"write_bytes_per_second"`
}
type Sample struct {
	At          time.Time `json:"at"`
	CPU         *float64  `json:"cpu_percent"`
	MemoryUsed  *float64  `json:"memory_used_bytes"`
	MemoryTotal *float64  `json:"memory_total_bytes"`
	Network     []Device  `json:"network"`
	IO          []Device  `json:"io"`
}
type History struct {
	Range           string       `json:"range"`
	Start           time.Time    `json:"start"`
	End             time.Time    `json:"end"`
	IntervalSeconds int          `json:"interval_seconds"`
	Capacity        int          `json:"capacity"`
	Samples         []Sample     `json:"samples"`
	Latest          *Sample      `json:"latest,omitempty"`
	Storage         StorageState `json:"storage"`
}
type pair struct{ read, write uint64 }
type observation struct {
	sample            Sample
	cpuTotal, cpuIdle float64
	cpuOK             bool
	network, io       map[string]pair
}
type Collector struct {
	mu         sync.RWMutex
	previous   observation
	latest     *Sample
	store      *resourceStore
	storeError string
	closeOnce  sync.Once
	closeError error
	cancel     context.CancelFunc
	done       chan struct{}
}

func New(home string, logger *slog.Logger) *Collector {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Collector{cancel: cancel, done: make(chan struct{})}
	c.store, c.closeError = openStore(home, logger)
	if c.closeError != nil {
		c.storeError = "storage_unavailable"
		if logger != nil {
			logger.Warn("Resource history unavailable; terminal services remain active", "error", c.closeError)
		}
		c.closeError = nil
	}
	go func() {
		defer close(c.done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			probe, stop := context.WithTimeout(ctx, 3*time.Second)
			next := observe(probe)
			stop()
			if ctx.Err() != nil {
				return
			}
			sample := calculate(c.previous, next)
			if c.store != nil {
				writeCtx, cancelWrite := context.WithTimeout(ctx, 3*time.Second)
				err := c.store.write(writeCtx, sample)
				cancelWrite()
				c.mu.Lock()
				if err != nil {
					c.storeError = "recording_failed"
				} else {
					c.storeError = ""
				}
				c.mu.Unlock()
			}
			c.mu.Lock()
			c.latest = &sample
			c.previous = next
			c.mu.Unlock()
			timer.Reset(Interval)
		}
	}()
	return c
}
func (c *Collector) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		c.cancel()
		<-c.done
		if c.store != nil {
			c.closeError = c.store.db.Close()
		}
	})
	return c.closeError
}
func (c *Collector) History(ctx context.Context, window Window) History {
	now := time.Now().UTC()
	history := newHistory(window, now)
	if c == nil {
		history.Storage.Error = "storage_unavailable"
		return history
	}
	c.mu.RLock()
	latest, problem := c.latest, c.storeError
	c.mu.RUnlock()
	if c.store != nil {
		queryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		value, err := c.store.query(queryCtx, window, now)
		cancel()
		if err == nil {
			history = value
		} else {
			problem = "query_failed"
		}
	}
	history.Latest = latest
	history.Storage.Error = problem
	return history
}
func number(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return nil
	}
	return &v
}
func observe(ctx context.Context) observation {
	o := observation{sample: Sample{At: time.Now().UTC()}, network: map[string]pair{}, io: map[string]pair{}}
	if v, e := cpu.TimesWithContext(ctx, false); e == nil && len(v) == 1 {
		t := v[0]
		o.cpuTotal = t.User + t.System + t.Idle + t.Nice + t.Iowait + t.Irq + t.Softirq + t.Steal
		o.cpuIdle = t.Idle + t.Iowait
		o.cpuOK = true
	}
	if v, e := mem.VirtualMemoryWithContext(ctx); e == nil {
		o.sample.MemoryTotal = number(float64(v.Total))
		o.sample.MemoryUsed = number(float64(v.Total - v.Available))
	}
	if values, e := netstats.IOCountersWithContext(ctx, true); e == nil {
		for _, v := range values {
			if v.Name != "lo" && v.Name != "lo0" && !strings.HasPrefix(v.Name, "Loopback") {
				o.network[v.Name] = pair{v.BytesRecv, v.BytesSent}
			}
		}
	}
	if values, e := disk.IOCountersWithContext(ctx); e == nil {
		for name, v := range values {
			if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
				continue
			}
			o.io[name] = pair{v.ReadBytes, v.WriteBytes}
		}
	}
	return o
}
func rates(previous, next map[string]pair, elapsed float64) []Device {
	names := make([]string, 0, len(next))
	for name := range next {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > MaxDevices {
		names = names[:MaxDevices]
	}
	out := make([]Device, 0, len(names))
	for _, name := range names {
		d := Device{Name: name}
		a, ok := previous[name]
		b := next[name]
		if ok && elapsed >= 1 && elapsed <= 2*Interval.Seconds()+10 {
			// Reset, wrap, or replacement is a gap, never a huge or negative rate.
			if b.read >= a.read {
				d.Read = number(float64(b.read-a.read) / elapsed)
			}
			if b.write >= a.write {
				d.Write = number(float64(b.write-a.write) / elapsed)
			}
		}
		out = append(out, d)
	}
	return out
}
func calculate(previous, next observation) Sample {
	s := next.sample
	elapsed := next.sample.At.Sub(previous.sample.At).Seconds()
	if previous.cpuOK && next.cpuOK && elapsed >= 1 && elapsed <= 2*Interval.Seconds()+10 {
		total, idle := next.cpuTotal-previous.cpuTotal, next.cpuIdle-previous.cpuIdle
		if total > 0 && idle >= 0 && idle <= total {
			s.CPU = number(100 * (1 - idle/total))
		}
	}
	s.Network = rates(previous.network, next.network, elapsed)
	s.IO = rates(previous.io, next.io, elapsed)
	return s
}

// Valid bounds untrusted peer history before exposing it to a browser.
func (h History) Valid(now time.Time) bool {
	window, ok := ParseWindow(h.Range)
	if !ok || window.Name != h.Range || h.Capacity != MaxPoints || h.IntervalSeconds != int(window.Step/time.Second) || len(h.Samples) > MaxPoints || h.Samples == nil || h.Start.IsZero() || h.End.Sub(h.Start) != window.Duration || h.End.After(now.Add(5*time.Second)) || h.Storage.Engine != "prometheus-tsdb" || h.Storage.RetentionDays != RetentionDays {
		return false
	}
	switch h.Storage.Error {
	case "", "storage_unavailable", "recording_failed", "query_failed":
	default:
		return false
	}
	if !h.Storage.Persistent && h.Storage.Error == "" {
		return false
	}
	var previous time.Time
	for _, sample := range h.Samples {
		if !validSample(sample, now) || sample.At.Before(h.Start) || sample.At.After(h.End) || !previous.IsZero() && !sample.At.After(previous) {
			return false
		}
		previous = sample.At
	}
	return h.Latest == nil || validSample(*h.Latest, now)
}
func validSample(s Sample, now time.Time) bool {
	valid := func(v *float64) bool { return v == nil || !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0 }
	if s.At.IsZero() || s.At.After(now.Add(5*time.Second)) || !valid(s.CPU) || s.CPU != nil && *s.CPU > 100 || !valid(s.MemoryUsed) || !valid(s.MemoryTotal) || s.MemoryUsed != nil && s.MemoryTotal != nil && *s.MemoryUsed > *s.MemoryTotal {
		return false
	}
	for _, devices := range [][]Device{s.Network, s.IO} {
		if devices == nil || len(devices) > MaxDevices {
			return false
		}
		seen := map[string]bool{}
		for _, d := range devices {
			if d.Name == "" || len(d.Name) > 128 || strings.ContainsAny(d.Name, "\r\n\x00") || seen[d.Name] || !valid(d.Read) || !valid(d.Write) {
				return false
			}
			seen[d.Name] = true
		}
	}
	return true
}
