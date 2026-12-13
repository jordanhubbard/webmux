//go:build linux || darwin

package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func digestClaudeSettingsFile(path string, limit int64) (string, int64, bool) {
	observed, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", 0, true
	}
	if err != nil || !observed.Mode().IsRegular() || observed.Size() > limit {
		return "", 0, false
	}
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return "", 0, false
	}
	defer parent.Close()
	fd, err := unix.Openat(int(parent.Fd()), filepath.Base(path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", 0, false
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(observed, opened) || !opened.Mode().IsRegular() || opened.Size() > limit {
		return "", 0, false
	}
	digest := sha256.New()
	size, err := io.Copy(digest, io.LimitReader(file, opened.Size()+1))
	if err != nil || size != opened.Size() {
		return "", 0, false
	}
	after, err := file.Stat()
	if err != nil || after.Size() != size || after.Mode() != opened.Mode() || !after.ModTime().Equal(opened.ModTime()) {
		return "", 0, false
	}
	named, err := os.Lstat(path)
	if err != nil || !os.SameFile(after, named) || named.Size() != size ||
		named.Mode() != after.Mode() || !after.ModTime().Equal(named.ModTime()) {
		return "", 0, false
	}
	return hex.EncodeToString(digest.Sum(nil)), size, true
}
