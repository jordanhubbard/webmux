//go:build linux || darwin

package hostmetrics

import "golang.org/x/sys/unix"

func disk(home string, out *Snapshot) {
	var s unix.Statfs_t
	if unix.Statfs(home, &s) != nil {
		return
	}
	out.Disk.Total = known(float64(s.Blocks)*float64(s.Bsize), "statfs webmux-home")
	out.Disk.Available = known(float64(s.Bavail)*float64(s.Bsize), "statfs webmux-home")
}
