//go:build linux || darwin

package recovery

import (
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func readClaudeSettingsFile(path string, limit int64) ([]byte, bool) {
	observed, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, true
	}
	if err != nil || !observed.Mode().IsRegular() || observed.Size() > limit {
		return nil, false
	}
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, false
	}
	defer parent.Close()
	fd, err := unix.Openat(int(parent.Fd()), filepath.Base(path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(observed, opened) || !opened.Mode().IsRegular() || opened.Size() > limit {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, opened.Size()+1))
	size := int64(len(data))
	if err != nil || size != opened.Size() {
		return nil, false
	}
	after, err := file.Stat()
	if err != nil || after.Size() != size || after.Mode() != opened.Mode() || !after.ModTime().Equal(opened.ModTime()) {
		return nil, false
	}
	named, err := os.Lstat(path)
	if err != nil || !os.SameFile(after, named) || named.Size() != size ||
		named.Mode() != after.Mode() || !after.ModTime().Equal(named.ModTime()) {
		return nil, false
	}
	return data, true
}
