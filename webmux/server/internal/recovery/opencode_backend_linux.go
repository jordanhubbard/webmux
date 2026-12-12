package recovery

import "syscall"

func openCodeBackendLifetime() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
