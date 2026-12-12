package gitobserve

import (
	"os"
	"syscall"
	"time"
)

func windowsProcessTiming(state *os.ProcessState, finished time.Time) *WindowsProcessTiming {
	if state == nil {
		return nil
	}
	usage, ok := state.SysUsage().(*syscall.Rusage)
	if !ok || usage == nil {
		return nil
	}
	created, exited := usage.CreationTime.Nanoseconds(), usage.ExitTime.Nanoseconds()
	if created <= 0 || exited < created {
		return nil
	}
	return &WindowsProcessTiming{
		PID:               state.Pid(),
		CreatedUnixMillis: time.Unix(0, created).UnixMilli(),
		Elapsed:           time.Duration(exited - created),
		CPU:               state.UserTime() + state.SystemTime(),
		AfterExit:         max(0, finished.Sub(time.Unix(0, exited))),
	}
}
