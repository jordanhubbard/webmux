//go:build !windows

package gitobserve

import (
	"os"
	"time"
)

func observedProcessTimings(*os.ProcessState, time.Time, time.Time, time.Time) (*time.Duration, *time.Duration) {
	return nil, nil
}
