//go:build linux

package recovery

import (
	"encoding/hex"
	"os"
	"strings"
)

func currentExecutionBoot() *ExecutionBoot {
	machine, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return nil
	}
	id := strings.TrimSpace(string(machine))
	decoded, err := hex.DecodeString(id)
	if err != nil || len(decoded) != 16 || id == strings.Repeat("0", 32) {
		return nil
	}
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return nil
	}
	return executionBoot(id, string(boot))
}
