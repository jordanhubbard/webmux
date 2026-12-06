//go:build !windows

package storage

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

func privatePath(name string, mode fs.FileMode) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if mode != 0600 {
			return errors.New("directory symlink requires operator repair")
		}
		target, err := os.Stat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		stat, ok := target.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) || !target.Mode().IsRegular() || target.Mode().Perm()&0077 != 0 {
			return errors.New("config symlink target must already be private and service-owned")
		}
		return nil
	}
	fd, err := syscall.Open(name, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "private-webmux-state")
	defer f.Close()
	actual, err := f.Stat()
	if err != nil {
		return err
	}
	stat, ok := actual.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || !os.SameFile(info, actual) || (mode == 0700 && !actual.IsDir()) || (mode == 0600 && !actual.Mode().IsRegular()) {
		return errors.New("path must be service-owned and of the expected type")
	}
	return f.Chmod(mode)
}
