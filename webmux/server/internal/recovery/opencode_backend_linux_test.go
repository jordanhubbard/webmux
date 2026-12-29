package recovery

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOpenCodeBackendDiesWithLinuxSupervisor(t *testing.T) {
	testLinuxOpenCodeSupervisorExit(t, "--recovery-opencode-backend", "/bin/sh")
}

func TestOpenCodeSnapshotGuardStopsGroupOnSupervisorExit(t *testing.T) {
	testLinuxOpenCodeSupervisorExit(t, "--test-opencode-snapshot-guard")
}

func testLinuxOpenCodeSupervisorExit(t *testing.T, args ...string) {
	t.Helper()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "serve"), []byte("echo \"$$\"\nexec /bin/sleep 60\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pipe := func() (*os.File, *os.File) {
		t.Helper()
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })
		return reader, writer
	}
	ownerReader, _ := pipe()
	_, readyWriter := pipe()
	_, drainWriter := pipe()
	report, reportWriter := pipe()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	supervisor := exec.Command(executable, args...)
	supervisor.Dir = directory
	supervisor.ExtraFiles = []*os.File{ownerReader, readyWriter, drainWriter}
	supervisor.Stdout, supervisor.Stderr = reportWriter, os.Stderr
	supervisor.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := supervisor.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = syscall.Kill(-supervisor.Process.Pid, syscall.SIGKILL)
		_ = supervisor.Wait()
	}()
	_ = reportWriter.Close()
	if err := report.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var pid int
	if _, err := fmt.Fscan(report, &pid); err != nil {
		t.Fatalf("native backend did not report its PID: %v", err)
	}
	pidfd, err := unix.PidfdOpen(pid, 0)
	if err == unix.ENOSYS {
		t.Skip("Linux kernel does not expose pidfd")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(pidfd)
	if err := supervisor.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	readable := []unix.PollFd{{Fd: int32(pidfd), Events: unix.POLLIN}}
	deadline := time.Now().Add(3 * time.Second)
	for {
		count, err := unix.Poll(readable, max(0, int(time.Until(deadline).Milliseconds())))
		if err == unix.EINTR && time.Now().Before(deadline) {
			continue
		}
		if err != nil || count != 1 || readable[0].Revents&unix.POLLIN == 0 {
			t.Fatalf("native backend survived supervisor death: events=%v, error=%v", readable, err)
		}
		break
	}
}
