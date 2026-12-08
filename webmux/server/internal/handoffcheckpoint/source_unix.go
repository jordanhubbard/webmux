//go:build unix

package handoffcheckpoint

import (
	"os"
	"path/filepath"
	"syscall"
)

const platformSupported = true

func openSource(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func supportedFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (info.IsDir() || stat.Nlink == 1)
}

func secureStore(dir string) bool {
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	first := true
	for {
		info, err := os.Lstat(actual)
		if err != nil || !info.IsDir() {
			return false
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || first && stat.Uid != uint32(os.Geteuid()) || stat.Uid != 0 && stat.Uid != uint32(os.Geteuid()) {
			return false
		}
		if info.Mode().Perm()&0022 != 0 && !(stat.Uid == 0 && info.Mode()&os.ModeSticky != 0) {
			return false
		}
		first = false
		parent := filepath.Dir(actual)
		if parent == actual {
			return true
		}
		actual = parent
	}
}
