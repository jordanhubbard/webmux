//go:build !windows

package terminal

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSSHFailurePhase(t *testing.T) {
	tests := []struct{ stderr, phase string }{
		{"ssh: Could not resolve hostname private.example: Name or service not known\r\n", "host name lookup failed"},
		{"ssh: connect to host 127.0.0.1 port 1: Connection refused\r\n", "TCP connection refused"},
		{"ssh: connect to host 10.0.0.1 port 22: Connection timed out\r\n", "TCP connection timed out"},
		{"ssh: connect to host 10.0.0.1 port 22: Operation timed out\r\n", "TCP connection timed out"},
		{"ssh: connect to host 10.0.0.1 port 22: No route to host\r\n", "network unreachable"},
		{"kex_exchange_identification: Connection closed by remote host\r\nConnection closed by 127.0.0.1 port 22\r\n", serverClosedBeforeAuthentication},
		{"kex_exchange_identification: read: Connection reset by peer\r\n", serverClosedBeforeAuthentication},
		{"No ED25519 host key is known for [127.0.0.1]:2222 and you have requested strict checking.\r\nHost key verification failed.\r\n", "host key verification failed"},
		{"alice@host: Permission denied (publickey).\r\n", "authentication refused"},
		{"Timeout, server host not responding.\r\n", "server stopped responding to keepalives"},
		{"Connection closed by 127.0.0.1 port 22\r\n", serverClosedBeforeAuthentication},
		{"Connection reset by 127.0.0.1 port 22\r\n", serverClosedBeforeAuthentication},
		{"Connection to host closed by remote host.\r\n", ""},
		{"private remote output\n", ""},
		{"", ""},
	}
	for _, test := range tests {
		if phase := sshFailurePhase([]byte(test.stderr)); phase != test.phase {
			t.Errorf("sshFailurePhase(%q) = %q, want %q", test.stderr, phase, test.phase)
		}
	}
}

// privateSSHD starts an unprivileged OpenSSH server on a free loopback port
// with private host/client keys, so the probe runs real SSH connection,
// admission, authentication and remote command phases.
type privateSSHD struct {
	dir  string
	port int
}

func startPrivateSSHD(t *testing.T, extra string) privateSSHD {
	t.Helper()
	sshd := "/usr/sbin/sshd"
	if _, err := os.Stat(sshd); err != nil {
		t.Skip("OpenSSH server is unavailable")
	}
	for _, tool := range []string{"ssh", "ssh-keygen"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("OpenSSH client tools are unavailable")
		}
	}
	dir, err := os.MkdirTemp("", "wm-sshd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for _, key := range []string{"host", "client", "stranger"} {
		if output, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, key)).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v %s", err, output)
		}
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "webmux"), []byte("#!/bin/sh\n[ \"$1\" = --recovery-capabilities ] && echo 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	public, err := os.ReadFile(filepath.Join(dir, "client.pub"))
	if err != nil {
		t.Fatal(err)
	}
	authorized := fmt.Sprintf("environment=\"PATH=%s:/usr/bin:/bin\" %s", bin, public)
	if err := os.WriteFile(filepath.Join(dir, "authorized_keys"), []byte(authorized), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	config := fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nAuthorizedKeysFile %s\nPidFile %s\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nUsePAM no\nStrictModes no\nPermitUserEnvironment yes\nLogLevel VERBOSE\n%s",
		port, filepath.Join(dir, "host"), filepath.Join(dir, "authorized_keys"), filepath.Join(dir, "sshd.pid"), extra)
	if err := os.WriteFile(filepath.Join(dir, "sshd_config"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(sshd, "-t", "-f", filepath.Join(dir, "sshd_config")).CombinedOutput(); err != nil {
		t.Skipf("this OpenSSH server cannot run the private configuration: %s", output)
	}
	server := exec.Command(sshd, "-D", "-f", filepath.Join(dir, "sshd_config"), "-E", filepath.Join(dir, "sshd.log"))
	if err := server.Start(); err != nil {
		t.Skipf("cannot start a private OpenSSH server: %v", err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	hostPublic, err := os.ReadFile(filepath.Join(dir, "host.pub"))
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(hostPublic))
	known := fmt.Sprintf("[127.0.0.1]:%d %s %s\n", port, fields[0], fields[1])
	if err := os.WriteFile(filepath.Join(dir, "known_hosts"), []byte(known), 0600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		// Watch the log rather than connecting: readiness connections would
		// themselves count as unauthenticated toward PerSourcePenalties.
		if data, _ := os.ReadFile(filepath.Join(dir, "sshd.log")); strings.Contains(string(data), "Server listening") {
			break
		}
		if time.Now().After(deadline) {
			t.Skip("private OpenSSH server did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return privateSSHD{dir: dir, port: port}
}

func (s privateSSHD) probeArgs(t *testing.T, key string) []string {
	t.Helper()
	args, err := recoverySSHArgs(LaunchRequest{Hostname: "127.0.0.1", Port: s.port, Transport: "ssh"}, "")
	if err != nil {
		t.Fatal(err)
	}
	args = append([]string{"-i", filepath.Join(s.dir, key), "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-F", "none", "-o", "UserKnownHostsFile=" + filepath.Join(s.dir, "known_hosts")}, args...)
	args[len(args)-1] = remoteHelperCommand("--recovery-capabilities")
	return args
}

func TestRecoveryCapabilityProbeAgainstPrivateSSHD(t *testing.T) {
	server := startPrivateSSHD(t, "")
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = probeRemoteRecovery(server.probeArgs(t, "client"))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent capability probe %d: %v", i, err)
		}
	}
	err := probeRemoteRecovery(server.probeArgs(t, "stranger"))
	if err == nil || err.Error() != "SSH connection or authentication failed (exit 255): authentication refused" {
		t.Fatalf("unexpected unauthorized probe result: %v", err)
	}
}

// OpenSSH 9.8+ refuses a source after enough connections close without
// authenticating (default noauth:1 with a 15-second threshold). Loopback is
// not exempt, so readiness checks or key scans can make the next capability
// probe fail before key exchange. The probe must name that phase.
func TestRecoveryCapabilityProbeNamesPerSourcePenaltyRefusal(t *testing.T) {
	server := startPrivateSSHD(t, "PerSourcePenalties noauth:20 min:15 max:30\n")
	if err := probeRemoteRecovery(server.probeArgs(t, "client")); err != nil {
		t.Fatalf("capability probe before penalty: %v", err)
	}
	connection, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", server.port))
	if err != nil {
		t.Fatal(err)
	}
	_ = connection.Close()
	var probeErr error
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if probeErr = probeRemoteRecovery(server.probeArgs(t, "client")); probeErr != nil {
			break
		}
	}
	want := "SSH connection or authentication failed (exit 255): " + serverClosedBeforeAuthentication
	if probeErr == nil || probeErr.Error() != want {
		log, _ := os.ReadFile(filepath.Join(server.dir, "sshd.log"))
		t.Fatalf("unexpected penalized probe result: %v\n%s", probeErr, log)
	}
}
