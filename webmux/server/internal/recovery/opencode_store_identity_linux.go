package recovery

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func openCodeFileIdentity(path string, info os.FileInfo) openCodeStoreIdentity {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return openCodeStoreIdentity{}
	}
	var extended unix.Statx_t
	const fields = unix.STATX_BTIME | unix.STATX_INO | unix.STATX_TYPE
	if unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW|unix.AT_NO_AUTOMOUNT, fields, &extended) != nil ||
		extended.Mask&fields != fields || extended.Mode&unix.S_IFMT != unix.S_IFREG || extended.Ino != st.Ino ||
		extended.Dev_major != unix.Major(uint64(st.Dev)) || extended.Dev_minor != unix.Minor(uint64(st.Dev)) {
		return openCodeStoreIdentity{}
	}
	return openCodeStoreIdentity{Inode: st.Ino, BirthSec: extended.Btime.Sec, BirthNsec: extended.Btime.Nsec}
}
