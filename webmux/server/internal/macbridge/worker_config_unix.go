//go:build linux || darwin

package macbridge

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Read through one descriptor, refusing symlinks, hard links, foreign ownership,
// public permissions and nonregular files (including a FIFO swapped during open).
func readWorkerConfig(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("private absolute path required")
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != uint32(os.Geteuid()) || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Mode&0077 != 0 || stat.Nlink != 1 || stat.Size > 16<<10 {
		return nil, errors.New("private regular file required")
	}
	return io.ReadAll(io.LimitReader(file, 16<<10+1))
}
