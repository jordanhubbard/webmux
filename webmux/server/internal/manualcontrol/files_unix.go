//go:build unix

package manualcontrol

import (
	"io"
	"os"
	"syscall"
)

func owned(info os.FileInfo, directory bool) bool {
	if info == nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return false
	}
	if directory {
		return info.IsDir() && info.Mode().Perm()&0022 == 0
	}
	return info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && info.Size() <= maxFrame
}

func readOwned(root *os.Root, name string) ([]byte, os.FileInfo, error) {
	return readRegular(root, name, maxFrame, 0077)
}

func readPID(root *os.Root) ([]byte, os.FileInfo, error) {
	return readRegular(root, ".webmux.pid", 32, 0022)
}

func readRegular(root *os.Root, name string, limit int64, forbidden os.FileMode) ([]byte, os.FileInfo, error) {
	valid := func(info os.FileInfo) bool {
		if info == nil {
			return false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		return ok && stat.Uid == uint32(os.Geteuid()) && info.Mode().IsRegular() && info.Mode().Perm()&forbidden == 0 && info.Size() <= limit
	}
	before, err := root.Lstat(name)
	if err != nil || !valid(before) {
		return nil, nil, ErrOwner
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, ErrOwner
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !valid(opened) || !os.SameFile(before, opened) {
		return nil, nil, ErrOwner
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	after, last := root.Lstat(name)
	if err != nil || last != nil || int64(len(raw)) > limit || !valid(after) || !os.SameFile(opened, after) {
		return nil, nil, ErrOwner
	}
	return raw, after, nil
}
