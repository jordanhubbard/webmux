//go:build !windows

package gitobserve

import (
	"os"
	"time"
)

func windowsProcessTiming(*os.ProcessState, time.Time) *WindowsProcessTiming {
	return nil
}
