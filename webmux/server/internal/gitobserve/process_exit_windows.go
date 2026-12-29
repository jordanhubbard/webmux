package gitobserve

import (
	"os"
	"syscall"
	"time"
)

func observedProcessTimings(state *os.ProcessState, started, startReturned, waitReturned time.Time) (beforeCreation, afterExit *time.Duration) {
	usage, ok := state.SysUsage().(*syscall.Rusage)
	if !ok || usage == nil {
		return nil, nil
	}
	// Kernel timestamps use the wall clock. Discard values outside the
	// measured interval, for example after a wall clock adjustment.
	if usage.CreationTime != (syscall.Filetime{}) {
		elapsed := time.Unix(0, usage.CreationTime.Nanoseconds()).Sub(started)
		if elapsed >= 0 && elapsed <= startReturned.Sub(started) {
			beforeCreation = &elapsed
		}
	}
	if usage.ExitTime != (syscall.Filetime{}) {
		lag := waitReturned.Sub(time.Unix(0, usage.ExitTime.Nanoseconds()))
		if lag >= 0 && lag <= waitReturned.Sub(started) {
			afterExit = &lag
		}
	}
	return beforeCreation, afterExit
}
