package hostmetrics

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

var swapPattern = regexp.MustCompile(`(total|used)\s*=\s*([0-9.]+)([KMGTP])`)
var pagePattern = regexp.MustCompile(`page size of ([0-9]+) bytes`)

func collect(ctx context.Context, home string, out *Snapshot) counters {
	next := counters{}
	disk(home, out)
	if raw, e := command(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg"); e == nil {
		f := strings.Fields(strings.Trim(string(raw), "{} \n"))
		if len(f) > 0 {
			if v, e := strconv.ParseFloat(f[0], 64); e == nil {
				out.CPU.Load1 = known(v, "sysctl vm.loadavg")
			}
		}
	}
	if raw, e := command(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize"); e == nil {
		if v, e := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64); e == nil {
			out.Memory.Total = known(v, "sysctl hw.memsize")
		}
	}
	if raw, e := command(ctx, "/usr/sbin/sysctl", "-n", "vm.swapusage"); e == nil {
		for _, m := range swapPattern.FindAllStringSubmatch(string(raw), -1) {
			v, _ := strconv.ParseFloat(m[2], 64)
			for i := 0; i <= strings.Index("KMGTP", m[3]); i++ {
				v *= 1024
			}
			if m[1] == "total" {
				out.Swap.Total = known(v, "sysctl vm.swapusage")
			} else {
				out.Swap.Used = known(v, "sysctl vm.swapusage")
			}
		}
	}
	if raw, e := command(ctx, "/usr/bin/vm_stat"); e == nil {
		m, page := parseVMStat(string(raw))
		if page > 0 {
			// Darwin has no exact Linux MemAvailable equivalent. Report conservative
			// immediately free pages, without promising reclaimable capacity.
			if v, ok := m["Pages free"]; ok {
				out.Memory.Available = known(v*page, "vm_stat free pages (conservative)")
			}
			a, aok := m["Swapins"]
			b, bok := m["Swapouts"]
			next.swap = aok && bok
			next.swapIn = a * page
			next.swapOut = b * page
		}
	}
	// The second iostat row measures a one-second interval. The first row is
	// cumulative since boot and must not masquerade as current utilization.
	if raw, e := command(ctx, "/usr/sbin/iostat", "-c", "2", "-w", "1"); e == nil {
		out.CPU.Utilization = parseIOStat(string(raw))
	}
	return next
}
func parseVMStat(raw string) (map[string]float64, float64) {
	m := map[string]float64{}
	page := float64(0)
	if match := pagePattern.FindStringSubmatch(raw); len(match) > 1 {
		page, _ = strconv.ParseFloat(match[1], 64)
	}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok {
			if n, e := strconv.ParseFloat(strings.TrimRight(strings.TrimSpace(v), "."), 64); e == nil && n >= 0 {
				m[k] = n
			}
		}
	}
	return m, page
}
func parseIOStat(raw string) Metric {
	index, columns, rows := -1, 0, 0
	result := unknown("CPU interval unavailable")
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		for i, field := range f {
			if field == "id" && i >= 2 && f[i-1] == "sy" && f[i-2] == "us" {
				index = i
				columns = len(f)
			}
		}
		if index >= 0 && len(f) == columns {
			if idle, e := strconv.ParseFloat(f[index], 64); e == nil && idle >= 0 && idle <= 100 {
				rows++
				result = known(100-idle, "iostat one-second interval")
			}
		}
	}
	if rows < 2 {
		return unknown("CPU interval unavailable")
	}
	return result
}
