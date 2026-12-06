package hostmetrics

import "testing"

func TestLinuxCPUCountersExcludeDoubleCountedGuests(t *testing.T) {
	total, idle, ok := parseCPU("cpu 10 20 30 40 5 6 7 8 9 10\ncpu0 1 2 3 4\n")
	if !ok || total != 126 || idle != 45 {
		t.Fatal(total, idle, ok)
	}
	for _, raw := range []string{"cpu0 1 2 3 4", "cpu -1 2 3 4", "cpu a b c d", ""} {
		if _, _, ok := parseCPU(raw); ok {
			t.Fatal("invalid CPU observation", raw)
		}
	}
}
func TestLinuxMissingMemoryIsUnknown(t *testing.T) {
	m := fields("MemTotal: 123 kB\nMemAvailable: unavailable\nSwapFree: 0 kB\n")
	if _, ok := m["MemAvailable"]; ok {
		t.Fatal("missing memory became zero")
	}
	if m["MemTotal"] != 123 {
		t.Fatal(m)
	}
}
