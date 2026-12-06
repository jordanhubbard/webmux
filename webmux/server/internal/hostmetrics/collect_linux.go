package hostmetrics

import (
	"context"
	"os"
	"strconv"
	"strings"
)

func fields(raw string) map[string]float64 {
	out := map[string]float64{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, e := strconv.ParseFloat(f[1], 64)
		if e == nil && v >= 0 {
			out[strings.TrimSuffix(f[0], ":")] = v
		}
	}
	return out
}
func collect(_ context.Context, home string, out *Snapshot) counters {
	next := counters{}
	disk(home, out)
	if raw, e := os.ReadFile("/proc/loadavg"); e == nil {
		f := strings.Fields(string(raw))
		if len(f) > 0 {
			if v, e := strconv.ParseFloat(f[0], 64); e == nil {
				out.CPU.Load1 = known(v, "proc loadavg")
			}
		}
	}
	if raw, e := os.ReadFile("/proc/stat"); e == nil {
		next.cpuTotal, next.cpuIdle, next.cpu = parseCPU(string(raw))
	}
	if raw, e := os.ReadFile("/proc/meminfo"); e == nil {
		m := fields(string(raw))
		metric := func(k string) Metric {
			if v, ok := m[k]; ok {
				return known(v*1024, "proc meminfo")
			}
			return unknown("kernel field unavailable")
		}
		out.Memory.Total = metric("MemTotal")
		out.Memory.Available = metric("MemAvailable")
		out.Swap.Total = metric("SwapTotal")
		if total, ok := m["SwapTotal"]; ok {
			if free, ok := m["SwapFree"]; ok && free <= total {
				out.Swap.Used = known((total-free)*1024, "proc meminfo")
			}
		}
	}
	if raw, e := os.ReadFile("/proc/vmstat"); e == nil {
		m := fields(string(raw))
		a, aok := m["pswpin"]
		b, bok := m["pswpout"]
		next.swap = aok && bok
		next.swapIn = a * float64(os.Getpagesize())
		next.swapOut = b * float64(os.Getpagesize())
	}
	if raw, e := os.ReadFile("/proc/pressure/memory"); e == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) > 1 && f[0] == "some" {
				for _, token := range f[1:] {
					if v, ok := strings.CutPrefix(token, "avg10="); ok {
						if n, e := strconv.ParseFloat(v, 64); e == nil && n >= 0 && n <= 100 {
							out.Memory.Pressure = known(n, "proc pressure memory some avg10")
						}
					}
				}
			}
		}
	}
	return next
}

// Guest ticks are already included in user/nice; do not count them twice.
func parseCPU(raw string) (total, idle float64, ok bool) {
	f := strings.Fields(strings.SplitN(raw, "\n", 2)[0])
	if len(f) < 5 || f[0] != "cpu" {
		return
	}
	for i := 1; i < len(f) && i <= 8; i++ {
		v, e := strconv.ParseFloat(f[i], 64)
		if e != nil || v < 0 {
			return 0, 0, false
		}
		total += v
		if i == 4 || i == 5 {
			idle += v
		}
	}
	return total, idle, true
}
