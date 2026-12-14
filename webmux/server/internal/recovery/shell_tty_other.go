//go:build !unix

package recovery

import (
	"io"
	"os"
	"time"
)

func sendRecoveryTTY(path, packet string, _ time.Time) {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err == nil {
		defer file.Close()
		_, _ = io.WriteString(file, packet)
	}
}
