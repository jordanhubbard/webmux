//go:build !windows

package recovery

import (
	"io"
	"net"
	"time"
)

func dialClaudeHook(endpoint string) (io.ReadWriteCloser, error) {
	conn, err := net.DialTimeout("unix", endpoint, 500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	return conn, nil
}
