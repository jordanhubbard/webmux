//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// nativeProcessState reports whether pid still has a process-table entry.
// A killed but unreaped child is still "present" on Unix.
func nativeProcessState(pid int) string {
	switch err := syscall.Kill(pid, 0); {
	case err == nil:
		return "present"
	case errors.Is(err, syscall.ESRCH):
		return "absent"
	default:
		return "probe-error(" + err.Error() + ")"
	}
}
