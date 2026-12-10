package gitobserve

import (
	"os"
	"syscall"
	"time"
)

func waitAfterProcessExit(state *os.ProcessState, started, returned time.Time) *time.Duration {
	usage, ok := state.SysUsage().(*syscall.Rusage)
	if !ok || usage == nil || usage.ExitTime == (syscall.Filetime{}) {
		return nil
	}
	// The exit time uses the wall clock, unlike the monotonic command timing.
	// Discard impossible values if the wall clock changed during the command.
	exit := time.Unix(0, usage.ExitTime.Nanoseconds())
	lag := returned.Sub(exit)
	if lag < 0 || lag > returned.Sub(started) {
		return nil
	}
	return &lag
}
