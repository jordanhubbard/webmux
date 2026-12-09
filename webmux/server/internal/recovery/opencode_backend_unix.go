//go:build linux || darwin

package recovery

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func launchOpenCodeBackend(binary, cwd string, env []string, output io.Writer) (*os.File, <-chan struct{}, error) {
	helper, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	reader, owner, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()

	cmd := exec.Command(helper, "--recovery-opencode-backend", binary)
	// The installed launcher can also be entered through a provider alias.
	cmd.Args[0] = "webmux"
	cmd.Dir, cmd.Env = cwd, env
	cmd.Stdout, cmd.Stderr = output, output
	cmd.ExtraFiles = []*os.File{reader}
	cmd.WaitDelay = time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = owner.Close()
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return owner, done, nil
}

// RunOpenCodeBackend supervises one private official backend. The kernel closes
// the wrapper's end of the pipe even after SIGKILL. A viewer or controller does
// not own that pipe, so losing either of them leaves the running job alone.
func RunOpenCodeBackend(binary string) error {
	group := syscall.Getpgrp()
	session, err := unix.Getsid(0)
	if err != nil || group != os.Getpid() || session != group || !filepath.IsAbs(binary) {
		return errors.New("OpenCode backend requires a private process group and absolute executable")
	}
	owner := os.NewFile(3, "opencode-owner")
	if owner == nil {
		return errors.New("OpenCode backend requires an owner pipe")
	}
	defer owner.Close()
	info, err := owner.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return errors.New("OpenCode backend requires an owner pipe")
	}
	syscall.CloseOnExec(int(owner.Fd()))
	ownerExited := make(chan struct{})
	go func() {
		// The wrapper holds the write end open and never writes to it.
		var unexpected [1]byte
		_, _ = owner.Read(unexpected[:])
		close(ownerExited)
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, cliSignals()...)
	defer signal.Stop(signals)
	select {
	case <-ownerExited:
		return nil
	default:
	}
	cmd := exec.Command(binary, "serve", "--hostname", "127.0.0.1", "--port", "0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	backendExited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(backendExited)
	}()
	select {
	case <-ownerExited:
	case <-backendExited:
	case <-signals:
	}

	// Keep the group leader alive until cleanup. The group stays bound to
	// this invocation, including after the backend itself has exited.
	_ = syscall.Kill(-group, syscall.SIGINT)
	time.Sleep(time.Second)
	return syscall.Kill(-group, syscall.SIGKILL)
}
