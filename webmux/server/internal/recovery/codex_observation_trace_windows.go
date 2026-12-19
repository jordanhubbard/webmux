//go:build windows

package recovery

import (
	"errors"
	"io"
	"syscall"

	"golang.org/x/sys/windows"
)

// traceCodexRefusal reports only a fixed operation label and the numeric
// Win32/NTSTATUS codes. Paths, users, PIDs and error text never leave the worker.
func traceCodexRefusal(w io.Writer, err error) {
	if w == nil || err == nil {
		return
	}
	operation := ""
	var failure *codexObservationError
	if errors.As(err, &failure) {
		operation = failure.operation
	}
	var win32 syscall.Errno
	var status windows.NTStatus
	errors.As(err, &win32)
	errors.As(err, &status)
	writeCodexRefusal(w, operation, uint32(win32), uint32(status))
}
