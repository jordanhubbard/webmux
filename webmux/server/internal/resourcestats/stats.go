// Package resourcestats provides bounded, host-wide operational telemetry.
// It has no dependency on agent coordination, an LLM, or terminal contents.
package resourcestats

import (
	"context"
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
const Capacity = 120 // Thirty minutes, in memory only; reset on server restart.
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
	IntervalSeconds int      `json:"interval_seconds"`
	Capacity        int      `json:"capacity"`
	Samples         []Sample `json:"samples"`
}
type pair struct{ read, write uint64 }
type observation struct {
	sample            Sample
	cpuTotal, cpuIdle float64
	cpuOK             bool
	network, io       map[string]pair
}
type Collector struct {
	mu       sync.RWMutex
	previous observation
	samples  []Sample
	cancel   context.CancelFunc
	done     chan struct{}
}

func New() *Collector {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Collector{cancel: cancel, done: make(chan struct{})}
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
			c.mu.Lock()
			c.samples = append(c.samples, calculate(c.previous, next))
			if len(c.samples) > Capacity {
				copy(c.samples, c.samples[len(c.samples)-Capacity:])
				c.samples = c.samples[:Capacity]
			}
			c.previous = next
			c.mu.Unlock()
			timer.Reset(Interval)
		}
	}()
	return c
}
func (c *Collector) Close() {
	if c != nil {
		c.cancel()
		<-c.done
	}
}
func (c *Collector) History() History {
	h := History{IntervalSeconds: int(Interval / time.Second), Capacity: Capacity, Samples: []Sample{}}
	if c == nil {
		return h
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	h.Samples = append(h.Samples, c.samples...)
	return h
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
	if h.Capacity != Capacity || h.IntervalSeconds != int(Interval/time.Second) || len(h.Samples) > Capacity {
		return false
	}
	var previous time.Time
	valid := func(v *float64) bool { return v == nil || !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v >= 0 }
	for _, s := range h.Samples {
		if s.At.IsZero() || s.At.After(now.Add(5*time.Second)) || !previous.IsZero() && !s.At.After(previous) || !valid(s.CPU) || s.CPU != nil && *s.CPU > 100 || !valid(s.MemoryUsed) || !valid(s.MemoryTotal) || s.MemoryUsed != nil && s.MemoryTotal != nil && *s.MemoryUsed > *s.MemoryTotal {
			return false
		}
		previous = s.At
		for _, devices := range [][]Device{s.Network, s.IO} {
			if len(devices) > MaxDevices {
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
	}
	return true
}
