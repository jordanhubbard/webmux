//go:build linux || darwin

package coordination

import (
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func sameWorkFilesystem(worktree, home string) bool {
	var a, b unix.Statfs_t
	work, err := os.Stat(worktree)
	if err != nil {
		return false
	}
	base, err := os.Stat(home)
	if err != nil {
		return false
	}
	wa, ok := work.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	ba, ok := base.Sys().(*syscall.Stat_t)
	if !ok || wa.Dev != ba.Dev {
		return false
	}
	return unix.Statfs(worktree, &a) == nil && unix.Statfs(home, &b) == nil && a.Fsid == b.Fsid
}
