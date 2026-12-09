//go:build darwin

package recovery

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func currentExecutionBoot() *ExecutionBoot {
	boot, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil || len(data) > 64<<10 {
		return nil
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), `"IOPlatformUUID" = "`); ok {
			machine := strings.ToLower(strings.TrimSuffix(value, `"`))
			if ValidNativeID("codex", machine) {
				return executionBoot(machine, boot)
			}
		}
	}
	return nil
}
