//go:build !windows

package gitobserve

import (
	"os"
	"time"
)

func waitAfterProcessExit(*os.ProcessState, time.Time, time.Time) *time.Duration { return nil }
