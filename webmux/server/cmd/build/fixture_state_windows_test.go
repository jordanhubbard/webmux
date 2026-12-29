//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

// nativeProcessState reports whether pid is running, exited (with its exit
// code) or absent. Only numeric codes are reported.
func nativeProcessState(pid int) string {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		var code windows.Errno
		if errors.As(err, &code) && code == windows.ERROR_INVALID_PARAMETER {
			return "absent"
		}
		return fmt.Sprintf("probe-error(open win32=%d)", uint32(code))
	}
	defer windows.CloseHandle(handle)
	event, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return "probe-error(wait)"
	}
	if event == uint32(windows.WAIT_TIMEOUT) {
		return "running"
	}
	var exit uint32
	if err := windows.GetExitCodeProcess(handle, &exit); err != nil {
		return "exited(code=unknown)"
	}
	return fmt.Sprintf("exited(code=%d)", exit)
}
