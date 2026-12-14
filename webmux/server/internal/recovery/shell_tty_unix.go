//go:build unix

package recovery

import (
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func sendRecoveryTTY(path, packet string, deadline time.Time) {
	file, err := os.OpenFile(path, os.O_WRONLY|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return
	}
	defer file.Close()
	// Host state is already recorded. A paused viewer cannot hold up the
	// shell or compete with another viewer for this delivery deadline.
	if file.SetWriteDeadline(deadline) == nil {
		_, _ = io.WriteString(file, packet)
	}
}
