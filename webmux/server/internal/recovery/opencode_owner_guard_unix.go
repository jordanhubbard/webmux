//go:build linux || darwin

package recovery

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const openCodeGuardReady byte = 1

// The watchdog lives in its own process group within the supervisor's session.
// The session pins the original group's identifier until cleanup completes.
func startOpenCodeSnapshotGuard(drained *os.File) (*net.UnixConn, <-chan struct{}, error) {
	syscall.ForkLock.RLock()
	sockets, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(sockets[0])
		unix.CloseOnExec(sockets[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	local, remote := os.NewFile(uintptr(sockets[0]), "opencode-guard"), os.NewFile(uintptr(sockets[1]), "opencode-supervisor")
	defer local.Close()
	defer remote.Close()
	conn, err := openCodeGuardConnection(local)
	if err != nil {
		return nil, nil, err
	}
	helper := "/proc/self/exe"
	if runtime.GOOS == "darwin" {
		helper, err = os.Executable()
		if err != nil {
			conn.Close()
			return nil, nil, err
		}
	}
	guard := exec.Command(helper, "--recovery-opencode-snapshot-guard")
	guard.Args[0], guard.Env = "webmux", []string{}
	guard.ExtraFiles = []*os.File{remote, drained}
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := guard.Start(); err != nil {
		conn.Close()
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = guard.Wait()
		close(exited)
	}()
	_ = remote.Close()
	var ack [1]byte
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(conn, ack[:]); err != nil || ack[0] != openCodeGuardReady {
		conn.Close()
		return nil, nil, errors.New("OpenCode process watchdog did not become ready")
	}
	_ = conn.SetReadDeadline(time.Time{})
	return conn, exited, nil
}

func openCodeGuardConnection(file *os.File) (*net.UnixConn, error) {
	conn, err := net.FileConn(file)
	if err != nil {
		return nil, err
	}
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		conn.Close()
		return nil, errors.New("OpenCode process watchdog requires a Unix socket")
	}
	return socket, nil
}

// Keep a duplicate of the same locked file description in both supervisors.
// Either supervisor can then die without giving a competitor an early lease.
func shareOpenCodeLease(guard *net.UnixConn, lock *os.File) error {
	if err := guard.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	defer guard.SetDeadline(time.Time{})
	if _, _, err := guard.WriteMsgUnix([]byte{openCodeGuardReady}, unix.UnixRights(int(lock.Fd())), nil); err != nil {
		return err
	}
	var ack [1]byte
	if _, err := io.ReadFull(guard, ack[:]); err != nil || ack[0] != openCodeGuardReady {
		return errors.New("OpenCode process watchdog did not retain the conversation lease")
	}
	return nil
}

// RunOpenCodeSnapshotGuard backs up the private OpenCode backend supervisor.
// It holds the same conversation lock until the original process group ends.
func RunOpenCodeSnapshotGuard() error {
	session, err := unix.Getsid(0)
	if err != nil || session <= 1 || session != os.Getppid() || syscall.Getpgrp() != os.Getpid() || session == os.Getpid() {
		return errors.New("OpenCode process watchdog requires its original private backend supervisor")
	}
	file := os.NewFile(3, "opencode-watchdog-socket")
	if file == nil {
		return errors.New("OpenCode process watchdog requires a supervisor socket")
	}
	defer file.Close()
	guard, err := openCodeGuardConnection(file)
	if err != nil {
		return err
	}
	defer guard.Close()
	_ = file.Close()
	drained := os.NewFile(4, "opencode-backend-drained")
	if drained == nil {
		return errors.New("OpenCode process watchdog requires a completion pipe")
	}
	defer drained.Close()
	if info, err := drained.Stat(); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return errors.New("OpenCode process watchdog requires a completion pipe")
	}
	if _, err := guard.Write([]byte{openCodeGuardReady}); err != nil {
		return err
	}

	var signal [1]byte
	control := make([]byte, unix.CmsgSpace(4))
	n, controlSize, _, _, err := guard.ReadMsgUnix(signal[:], control)
	if n == 1 && signal[0] == 0 && controlSize == 0 {
		return nil // The supervisor returned before starting the backend.
	}
	var lease *os.File
	if err == nil && n == 1 && signal[0] == openCodeGuardReady {
		lease = openCodeGuardLease(control[:controlSize])
	}
	if lease != nil {
		defer lease.Close()
		if _, err := guard.Write([]byte{openCodeGuardReady}); err == nil {
			// A supervisor that has already shared the lease may still abandon
			// startup before executing the native backend.
			if n, err := guard.Read(signal[:]); err == nil && n == 1 && signal[0] == 0 {
				return nil
			}
		}
	}
	killErr := unix.Kill(-session, unix.SIGKILL)
	for !errors.Is(unix.Kill(-session, 0), unix.ESRCH) {
		time.Sleep(10 * time.Millisecond)
	}
	if errors.Is(killErr, unix.ESRCH) {
		return nil
	}
	return killErr
}

func openCodeGuardLease(control []byte) *os.File {
	return openCodeGuardFile(control, "opencode-conversation-lease")
}

func openCodeGuardFile(control []byte, name string) *os.File {
	messages, err := unix.ParseSocketControlMessage(control)
	if err != nil || len(messages) != 1 {
		return nil
	}
	descriptors, err := unix.ParseUnixRights(&messages[0])
	if err != nil || len(descriptors) != 1 {
		for _, descriptor := range descriptors {
			_ = unix.Close(descriptor)
		}
		return nil
	}
	unix.CloseOnExec(descriptors[0])
	return os.NewFile(uintptr(descriptors[0]), name)
}
