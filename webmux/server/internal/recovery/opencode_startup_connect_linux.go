//go:build linux

package recovery

import (
	"errors"
	"net"
	"os"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

var errOpenCodeStartupConnect = errors.New("OpenCode continuation needs manual review: the private backend's startup connection gate failed")

// These are the Linux seccomp notification ABI records. Check their sizes
// against the running kernel before installing the filter.
type openCodeConnectNotification struct {
	id   uint64
	pid  uint32
	flag uint32
	data [64]byte
}

type openCodeConnectResponse struct {
	id    uint64
	value int64
	err   int32
	flags uint32
}

type openCodeConnectGate struct {
	released atomic.Bool
	done     chan struct{}
	stop     chan struct{}
}

// The caller holds its OS thread until exec. The filter follows that thread
// into the stock executable without changing the other Go runtime threads.
func sendOpenCodeConnectGate(gate *os.File) error {
	var architecture uint32
	switch runtime.GOARCH {
	case "amd64":
		architecture = unix.AUDIT_ARCH_X86_64
	case "arm64":
		architecture = unix.AUDIT_ARCH_AARCH64
	default:
		return errOpenCodeStartupConnect
	}
	var sizes [3]uint16
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_GET_NOTIF_SIZES, 0, uintptr(unsafe.Pointer(&sizes)))
	if errno != 0 || sizes[0] != uint16(unsafe.Sizeof(openCodeConnectNotification{})) ||
		sizes[1] != uint16(unsafe.Sizeof(openCodeConnectResponse{})) || sizes[2] != 64 {
		return errOpenCodeStartupConnect
	}
	// Only mediate connect, the syscall used by the verified OpenCode TCP
	// startup path. The authenticated local API can still listen and accept.
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4}, // seccomp_data.arch
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 1, K: architecture},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // seccomp_data.nr
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: unix.SYS_CONNECT},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_USER_NOTIF},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	fd, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_NEW_LISTENER, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(filter)
	if errno != 0 {
		return errOpenCodeStartupConnect
	}
	defer unix.Close(int(fd))
	if n, err := unix.SendmsgN(int(gate.Fd()), []byte{openCodeSnapshotReady}, unix.UnixRights(int(fd)), nil, 0); err != nil || n != 1 {
		return errOpenCodeStartupConnect
	}
	return nil
}

func (g *openCodeConnectGate) receive(gate *os.File) error {
	conn, err := net.FileConn(gate)
	if err != nil {
		return err
	}
	defer conn.Close()
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return errOpenCodeStartupConnect
	}
	if err := socket.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
		return err
	}
	var ready [1]byte
	control := make([]byte, unix.CmsgSpace(4))
	n, size, flags, _, err := socket.ReadMsgUnix(ready[:], control)
	file := openCodeGuardFile(control[:size], "opencode-startup-connect")
	if err != nil || flags&unix.MSG_CTRUNC != 0 || n != 1 || ready[0] != openCodeSnapshotReady || file == nil {
		if file != nil {
			file.Close()
		}
		return errOpenCodeStartupConnect
	}
	go g.serve(file)
	return nil
}

func (g *openCodeConnectGate) serve(file *os.File) {
	defer close(g.done)
	defer file.Close()
	fd := int(file.Fd())
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for {
		select {
		case <-g.stop:
			return
		default:
		}
		n, err := unix.Poll(poll, 100)
		if err == unix.EINTR || err == nil && n == 0 {
			continue
		}
		if err != nil || poll[0].Revents&unix.POLLIN == 0 {
			return
		}
		var request openCodeConnectNotification
		_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.SECCOMP_IOCTL_NOTIF_RECV, uintptr(unsafe.Pointer(&request)))
		if errno == unix.EINTR || errno == unix.ENOENT {
			continue
		}
		if errno != 0 {
			return
		}
		reply := openCodeConnectResponse{id: request.id, err: -int32(unix.EACCES)}
		if g.released.Load() {
			reply.err, reply.flags = 0, unix.SECCOMP_USER_NOTIF_FLAG_CONTINUE
		}
		_, _, errno = unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.SECCOMP_IOCTL_NOTIF_SEND, uintptr(unsafe.Pointer(&reply)))
		if errno != 0 && errno != unix.ENOENT {
			return
		}
	}
}

func (g *openCodeConnectGate) release() error {
	select {
	case <-g.done:
		return errOpenCodeStartupConnect
	default:
		g.released.Store(true)
		return nil
	}
}
