//go:build linux

package recovery

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

// This is a bounded observation of the connect gate, not an admission basis.
// Stock shell actions need no connection, so automatic recovery refuses any
// active automation (see openCodeAutomaticStartup).
func TestOfficialOpenCodeAutomationWaitsForStartupGrant(t *testing.T) {
	owner, _ := officialOpenCodeOwner(t)
	for _, entry := range owner.Env {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	if err := os.WriteFile(filepath.Join(owner.Dir, "opencode.json"), []byte(`{"automations":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	binary := owner.Args[2]
	version, err := cliOutput(binary, "--version")
	if err != nil || version != openCodeV2Version {
		t.Fatalf("startup automation qualification requires %s, found %q: %v", openCodeV2Version, version, err)
	}
	source, _, err := newOpenCodeObserver(binary, openCodeV2Version, owner.Dir, nil, owner.Env, false, nil)
	if err != nil || source == nil {
		t.Fatalf("start original backend: %v", err)
	}
	defer source.close()

	var selected openCodeSessionState
	status, err := source.request(ctx, "POST", "/api/session", map[string]any{
		"title":       "Startup automation fixture",
		"permissions": []map[string]string{{"action": "shell", "resource": "*", "effect": "allow"}},
	}, &selected)
	if err != nil || selected.ID == "" {
		t.Fatalf("allocate original session: %d %v", status, err)
	}
	due := time.Now().Add(8 * time.Second)
	const markerName = "scheduled-local-marker"
	const markerContent = "fixture-marker"
	marker := filepath.Join(owner.Dir, markerName)
	var job struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		RunCount int    `json:"runCount"`
	}
	target := "/api/experimental/automation"
	status, err = source.request(ctx, "POST", target, map[string]any{
		"sessionID": selected.ID,
		"name":      "Private scheduled fixture",
		"trigger":   map[string]string{"type": "at", "at": due.UTC().Format(time.RFC3339Nano)},
		"action":    map[string]string{"type": "shell", "command": "printf %s " + markerContent + " >> " + markerName},
	}, &job)
	if err != nil || job.ID == "" || job.Status != "active" || job.RunCount != 0 {
		t.Fatalf("schedule original action: %d %v %+v", status, err, job)
	}
	target += "/" + job.ID
	source.close()
	if !time.Now().Before(due) {
		t.Fatal("original owner did not stop before the scheduled action")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("marker must be absent before the replacement starts: %v", err)
	}
	time.Sleep(time.Until(due.Add(300 * time.Millisecond)))

	config := captureNativeConfiguration("opencode")
	bindNativeExecutable(config, binary)
	executable, err := sealOpenCodeExecutable(ctx, config.Executable)
	if err != nil {
		t.Fatalf("seal native executable: %v", err)
	}
	defer executable.Close()
	launch := &openCodeBackendLaunch{executable: executable, snapshots: &openCodeSnapshotLaunch{
		Root: filepath.Dir(openCodeV2Store(config)), ModelCatalog: []byte(openCodeBundledCatalog), GateStartupConnect: true,
	}}
	replacement, _, err := newOpenCodeObserver(binary, openCodeV2Version, owner.Dir, []string{"--session", selected.ID}, owner.Env, true, launch)
	if err != nil || replacement == nil {
		t.Fatalf("start exact replacement: %v", err)
	}
	defer replacement.close()
	if replacement.session != selected.ID || replacement.startupGrant == nil {
		t.Fatal("replacement did not select the original session with an active startup gate")
	}
	waitForMarker := func(window time.Duration) string {
		t.Helper()
		until := time.Now().Add(window)
		for time.Now().Before(until) {
			data, err := os.ReadFile(marker)
			if err == nil && len(data) != 0 {
				return string(data)
			}
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			time.Sleep(100 * time.Millisecond)
		}
		return ""
	}
	if got := waitForMarker(10 * time.Second); got != "" {
		t.Fatalf("scheduled shell ran before startup authorization: %q", got)
	}
	if _, err := replacement.request(ctx, "GET", target, nil, &job); err != nil {
		t.Fatal(err)
	}
	if job.Status != "active" || job.RunCount != 0 {
		t.Fatalf("scheduled automation changed before startup authorization: %+v", job)
	}
	if err := replacement.grantStartupEffects(ctx); err != nil {
		t.Fatalf("grant startup connections: %v", err)
	}
	if got := waitForMarker(35 * time.Second); got != markerContent {
		t.Fatalf("scheduled shell did not run exactly once after startup authorization: %q", got)
	}
	if _, err := replacement.request(ctx, "GET", target, nil, &job); err != nil {
		t.Fatal(err)
	}
	if job.Status != "done" || job.RunCount != 1 {
		t.Fatalf("scheduled automation did not settle once: %+v", job)
	}
}
