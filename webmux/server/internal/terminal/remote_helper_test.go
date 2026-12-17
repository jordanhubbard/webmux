//go:build !windows

package terminal

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConnectBrowserFallbackChild(t *testing.T) {
	if os.Getenv("WEBMUX_TEST_CONNECT_FALLBACK") != "1" {
		return
	}
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(browserConnect{Request: testRequest(), Path: ssh, Args: []string{"fixture-login"}})
	if err == nil {
		err = ConnectBrowser(string(data))
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestFailedRecoveryCapabilityWarnsBeforeOrdinarySSHLogin(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, probe, diagnostic string }{
		{"missing helper", "exit 127", "remote helper command unavailable (exit 127)"},
		{"ssh failure", "exit 255", "SSH connection or authentication failed (exit 255)"},
		{"admission refusal", "echo 'Connection closed by private-host port 22' >&2; exit 255", "SSH connection or authentication failed (exit 255): " + serverClosedBeforeAuthentication},
		{"authentication refusal", "echo 'private-user@private-host: Permission denied (publickey).' >&2; exit 255", "SSH connection or authentication failed (exit 255): authentication refused"},
		{"wrong reply", "echo private-stdout", "unexpected capability reply from the remote helper"},
		{"oversized reply", "awk 'BEGIN { for (i = 0; i < 8192; i++) printf \" \"; print 1 }'", "unexpected capability reply from the remote helper"},
		{"deadline", "exec sleep 10", "probe exceeded the three-second deadline"},
		{"inherited output", "printf '1\\n'; sleep 7 </dev/null & exit 0", "probe exceeded the three-second deadline"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			ssh := `#!/bin/sh
if [ "$1" = fixture-login ]; then printf 'ORDINARY_LOGIN\n'; exit 0; fi
case "$*" in
  *--recovery-capabilities*) echo private-stderr >&2; ` + test.probe + ` ;;
  *) exit 127 ;;
esac
`
			if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(ssh), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(self, "-test.run=^TestConnectBrowserFallbackChild$")
			cmd.Env = append(os.Environ(), "WEBMUX_TEST_CONNECT_FALLBACK=1", "WEBMUX_RECOVERY_KEY=fixture-key", "PATH="+dir+":/usr/bin:/bin")
			started := time.Now()
			output, err := cmd.CombinedOutput()
			if elapsed := time.Since(started); test.name == "inherited output" && elapsed >= 6*time.Second {
				t.Fatalf("inherited output delayed the fallback for %s", elapsed)
			}
			diagnostic := "[WebMux] SSH recovery capability check: " + test.diagnostic + "\n"
			warning := "[WebMux] WARNING: This SSH terminal is not protected against disconnects or WebMux restarts."
			if err != nil || !strings.HasPrefix(string(output), diagnostic+warning) || !strings.HasSuffix(string(output), "ORDINARY_LOGIN\n") || strings.Contains(string(output), "private-") {
				t.Fatalf("unexpected diagnostic or fallback: %q, %v", output, err)
			}
		})
	}
}

func TestRemoteHelperFindsInstalledRuntimeWithoutLoginProfile(t *testing.T) {
	for _, location := range []string{".local/bin/webmux", "Applications/WebMux.app/Contents/MacOS/webmux"} {
		t.Run(location, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "account with spaces")
			helper := filepath.Join(home, location)
			if err := os.MkdirAll(filepath.Dir(helper), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(helper, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\ncat\n"), 0700); err != nil {
				t.Fatal(err)
			}
			// A login profile must never run or contaminate authenticated RPC.
			if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("echo PROFILE_RAN; cat\n"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", "-c", remoteHelperCommand("--recovery-rpc", "literal ' ; $(echo INJECTED)"))
			cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
			cmd.Stdin = strings.NewReader("private stdin payload\n")
			output, err := cmd.CombinedOutput()
			if err != nil || string(output) != "--recovery-rpc\nliteral ' ; $(echo INJECTED)\nprivate stdin payload\n" {
				t.Fatalf("helper invocation corrupted args or stdin: %q, %v", output, err)
			}
		})
	}
}

func TestRemoteHelperRetainsConfiguredPathPrecedence(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "webmux"), []byte("#!/bin/sh\nprintf 'configured-helper'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", remoteHelperCommand("--recovery-capabilities"))
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + dir + ":/usr/bin:/bin"}
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "configured-helper" {
		t.Fatalf("configured helper lost precedence: %q, %v", output, err)
	}
}
