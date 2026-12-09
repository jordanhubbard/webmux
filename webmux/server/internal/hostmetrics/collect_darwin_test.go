package hostmetrics

import "testing"

func TestDarwinUsesSecondCPUIntervalAndActualPageSize(t *testing.T) {
	m, size := parseVMStat("Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 123.\nSwapins: 2.\nSwapouts: 4.\n")
	if size != 16384 || m["Pages free"] != 123 || m["Swapouts"] != 4 {
		t.Fatal(m, size)
	}
	if parseIOStat("us sy id\n10 20 70\n").Value != nil {
		t.Fatal("boot average reported as current CPU")
	}
	got := parseIOStat("cpu\nus sy id\n10 20 70\n5 10 85\n")
	if got.Value == nil || *got.Value != 15 {
		t.Fatal(got)
	}
}
