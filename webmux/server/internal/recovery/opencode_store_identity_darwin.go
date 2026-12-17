package recovery

import (
	"os"
	"syscall"
)

func openCodeFileIdentity(_ string, info os.FileInfo) openCodeStoreIdentity {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return openCodeStoreIdentity{}
	}
	return openCodeStoreIdentity{Inode: st.Ino, BirthSec: st.Birthtimespec.Sec, BirthNsec: uint32(st.Birthtimespec.Nsec)}
}
