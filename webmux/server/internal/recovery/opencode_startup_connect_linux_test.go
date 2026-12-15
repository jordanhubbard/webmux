//go:build linux

package recovery

import (
	"bufio"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOpenCodeStartupConnectGate(t *testing.T) {
	bwrap := []string{"--unshare-user", "--disable-userns", "--unshare-pid", "--die-with-parent", "--bind", "/", "/", "--proc", "/proc", "--dev", "/dev", "--"}
	if err := exec.Command("/usr/bin/bwrap", append(bwrap, "/bin/true")...).Run(); err != nil {
		t.Skipf("requires a working private bubblewrap namespace: %v", err)
	}
	directory := t.TempDir()
	verification := filepath.Join(directory, "startup.json")
	if err := os.WriteFile(verification, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	advance := filepath.Join(directory, "advance")
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	supervisor := os.NewFile(uintptr(fds[0]), "gate-test-supervisor")
	defer supervisor.Close()
	sandbox := os.NewFile(uintptr(fds[1]), "gate-test-sandbox")
	defer sandbox.Close()
	gate := &openCodeConnectGate{done: make(chan struct{}), stop: make(chan struct{})}
	defer close(gate.stop)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const probe = `
		if printf premature >/dev/tcp/127.0.0.1/"$1"; then exit 13; fi
		printf 'blocked\n'
		while [ ! -f "$2" ]; do sleep 0.01; done
		printf released >/dev/tcp/127.0.0.1/"$1"`
	cmd := exec.Command("/usr/bin/bwrap", append(bwrap, self, "--recovery-opencode-snapshot-start",
		verification, "--gate-startup-connect", "/bin/bash", "bash", "-c", probe, "probe",
		strconv.Itoa(listener.Addr().(*net.TCPAddr).Port), advance)...)
	cmd.Stdin, cmd.Stderr = sandbox, os.Stderr
	report, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer report.Close()
	defer writer.Close()
	cmd.Stdout = writer
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	sandbox.Close()
	writer.Close()
	exited := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
		close(exited)
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-exited
	}()
	if !admitOpenCodeSnapshotStartup(&openCodeSnapshotAdmission{
		gate: supervisor, receiveReady: func() error { return gate.receive(supervisor) },
		prepare: func() error { return nil },
	}, nil, exited, nil, nil) {
		t.Fatal("private native launcher did not transfer its startup connection gate")
	}
	deadline := time.Now().Add(3 * time.Second)
	if err := report.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(report).ReadString('\n'); err != nil || line != "blocked\n" {
		t.Fatalf("connection before the grant: %q, %v", line, err)
	}
	if err := gate.release(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(advance, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(io.LimitReader(conn, 16)); err != nil || string(data) != "released" {
		t.Fatalf("connection after the grant: %q, %v", data, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
