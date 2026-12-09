//go:build linux || darwin

package recovery

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestMain(m *testing.M) {
	if len(os.Args) < 2 {
		os.Exit(m.Run())
	}

	switch os.Args[1] {
	case "--recovery-opencode-backend":
		if err := RunOpenCodeBackend(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	case "--test-opencode-owner":
		binary, err := os.Executable()
		if err != nil {
			panic(err)
		}
		if len(os.Args) == 3 {
			binary = os.Args[2]
		}
		owner, done, err := launchOpenCodeBackend(binary, "", os.Environ(), os.Stdout)
		if err != nil {
			panic(err)
		}
		_, _ = io.Copy(io.Discard, os.Stdin)
		_ = owner.Close()
		<-done
		os.Exit(0)
	case "serve":
		if os.Getenv("WEBMUX_TEST_OPENCODE_BACKEND") == "1" {
			binary, err := os.Executable()
			if err != nil {
				panic(err)
			}
			child := exec.Command(binary, "--test-opencode-descendant")
			child.Stdout, child.Stderr = os.Stdout, os.Stderr
			if err := child.Run(); err != nil {
				os.Exit(1)
			}
			os.Exit(0)
		}
	case "--test-opencode-descendant":
		// Keep the backend's stdout open even after its original child exits.
		// The guardian must end this remaining member of the private group.
		signal.Ignore(os.Interrupt)
		fmt.Println("owned descendant ready")
		for {
			time.Sleep(time.Hour)
		}
	}

	os.Exit(m.Run())
}

func TestOpenCodeBackendEndsWithOwnedWrapper(t *testing.T) {
	for _, abrupt := range []bool{false, true} {
		label := "pipe closed"
		if abrupt {
			label = "wrapper killed"
		}
		t.Run(label, func(t *testing.T) {
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binary, "--test-opencode-owner")
			cmd.Env = append(os.Environ(), "WEBMUX_TEST_OPENCODE_BACKEND=1")
			cmd.Stderr = os.Stderr
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = input.Close()
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}()

			ready := make(chan string, 1)
			ended := make(chan error, 1)
			go func() {
				reader := bufio.NewReader(output)
				line, _ := reader.ReadString('\n')
				ready <- line
				_, err := io.Copy(io.Discard, reader)
				ended <- err
			}()
			select {
			case line := <-ready:
				if strings.TrimSpace(line) != "owned descendant ready" {
					t.Fatalf("OpenCode descendant did not start: %q", line)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("OpenCode fixture did not start")
			}

			if abrupt {
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			} else if err := input.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-ended:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the backend group still holds the output pipe after wrapper termination")
			}
			if err := cmd.Wait(); (err != nil) != abrupt {
				t.Fatalf("wrapper exit: %v", err)
			}
		})
	}
}

func officialOpenCodeOwner(t *testing.T) (*exec.Cmd, string) {
	t.Helper()
	if os.Getenv("WEBMUX_QUALIFY_OPENCODE") != "1" {
		t.Skip("set WEBMUX_QUALIFY_OPENCODE=1 to qualify the installed runtime")
	}
	official, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	password, err := NewInstance()
	if err != nil {
		t.Fatal(err)
	}
	home, cwd := t.TempDir(), t.TempDir()
	cmd := exec.Command(binary, "--test-opencode-owner", official)
	cmd.Dir = cwd
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
		"XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"),
		"OPENCODE_DISABLE_MODELS_FETCH=true", "OPENCODE_SERVER_PASSWORD=" + password}
	return cmd, password
}

func probeOpenCodeBackend(address, password string) (int, error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Second}
	request, err := http.NewRequest(http.MethodGet, address+"/api/session", nil)
	if err != nil {
		return 0, err
	}
	request.SetBasicAuth("opencode", password)
	response, err := client.Do(request)
	if err != nil {
		return 0, err
	}
	_ = response.Body.Close()
	return response.StatusCode, nil
}

func TestOfficialOpenCodeBackendEndsAfterWrapperKill(t *testing.T) {
	cmd, password := officialOpenCodeOwner(t)
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output := &openCodeStartup{url: make(chan string, 1)}
	cmd.Stdout = output
	cmd.WaitDelay = 3 * time.Second
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = input.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	var address string
	select {
	case address = <-output.url:
	case <-time.After(10 * time.Second):
		t.Fatal("owned official backend did not listen")
	}
	status, err := probeOpenCodeBackend(address, password)
	if err != nil || status != http.StatusOK {
		t.Fatalf("official backend response: %d %v", status, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if status, err = probeOpenCodeBackend(address, password); err == nil {
		t.Fatalf("the private official listener survived wrapper termination: HTTP %d", status)
	}
}

func TestOfficialOpenCodeBackendFollowsDurableTerminal(t *testing.T) {
	owner, password := officialOpenCodeOwner(t)
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	// Keep the socket short enough for native Unix-domain addressing.
	root, err := os.MkdirTemp("/tmp", "wmoc-life-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	socket := filepath.Join(root, "tmux.sock")
	command := func(args ...string) *exec.Cmd {
		process := exec.Command(tmux, append([]string{"-S", socket, "-f", "/dev/null"}, args...)...)
		process.Dir, process.Env = owner.Dir, owner.Env
		return process
	}
	checked := func(args ...string) []byte {
		t.Helper()
		out, err := command(args...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %s: %v: %s", args[0], err, out)
		}
		return out
	}
	const session = "webmux-opencode-fixture"
	defer func() { _ = command("kill-server").Run() }()
	checked(append([]string{"new-session", "-d", "-s", session, "-x", "120", "--"}, owner.Args...)...)

	wait := func(label string, check func() bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		tick := time.NewTicker(40 * time.Millisecond)
		defer tick.Stop()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatalf("%s: %v", label, ctx.Err())
			case <-tick.C:
			}
		}
	}
	var address string
	wait("owned official backend listening", func() bool {
		pane := checked("capture-pane", "-p", "-t", session)
		match := openCodeListening.FindSubmatch(pane)
		if len(match) != 3 {
			return false
		}
		address = string(match[1])
		status, err := probeOpenCodeBackend(address, password)
		return err == nil && status == http.StatusOK
	})

	viewer := command("attach-session", "-t", session)
	viewer.Env = append(viewer.Env, "TERM=xterm")
	tty, err := pty.Start(viewer)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	viewerExited := make(chan error, 1)
	go func() { _, _ = io.Copy(io.Discard, tty) }()
	go func() { viewerExited <- viewer.Wait() }()
	wait("durable terminal viewer attached", func() bool {
		return len(checked("list-clients", "-t", session)) != 0
	})
	checked("detach-client", "-s", session)
	select {
	case err := <-viewerExited:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tmux viewer did not detach")
	}
	if status, err := probeOpenCodeBackend(address, password); err != nil || status != http.StatusOK {
		t.Fatalf("detaching ended the live backend: HTTP %d %v", status, err)
	}

	checked("kill-session", "-t", session)
	wait("terminal teardown stopped the native listener", func() bool {
		_, err := probeOpenCodeBackend(address, password)
		return err != nil
	})
}
