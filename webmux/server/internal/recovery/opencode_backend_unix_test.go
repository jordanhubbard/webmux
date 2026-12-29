//go:build linux || darwin

package recovery

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// runIsolatedTests clears host loader variables that automatic OpenCode continuation refuses,
// so the suite does not depend on the developer's shell. Tests that need them set them explicitly.
func runIsolatedTests(m *testing.M) int {
	for _, name := range []string{
		"LD_PRELOAD", "LD_AUDIT", "LD_LIBRARY_PATH",
		"DYLD_INSERT_LIBRARIES", "DYLD_ROOT_PATH", "DYLD_LIBRARY_PATH", "DYLD_FALLBACK_LIBRARY_PATH",
		"DYLD_VERSIONED_LIBRARY_PATH", "DYLD_FRAMEWORK_PATH", "DYLD_FALLBACK_FRAMEWORK_PATH",
		"DYLD_VERSIONED_FRAMEWORK_PATH",
	} {
		_ = os.Unsetenv(name)
	}
	return m.Run()
}

func TestMain(m *testing.M) {
	if len(os.Args) < 2 {
		os.Exit(runIsolatedTests(m))
	}

	switch os.Args[1] {
	case "--test-opencode-snapshot-git":
		if err := RunOpenCodeSnapshotGit(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "--test-opencode-sealed-image":
		fmt.Fprintln(os.Stdout, "original-executable")
		os.Exit(0)
	case "--recovery-opencode-backend":
		if err := RunOpenCodeBackend(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	case "--recovery-opencode-git-view":
		if err := RunOpenCodeGitView(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "--recovery-opencode-snapshot-start":
		if err := RunOpenCodeSnapshotStart(os.Args[2], os.Args[3:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "--recovery-opencode-snapshot-guard":
		if err := RunOpenCodeSnapshotGuard(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "--recovery-opencode-mounted":
		if err := RunMountedOpenCodeCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "--recovery-opencode-catalog-guard":
		if err := RunOpenCodeCatalogGuard(os.Args[2:]...); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "--test-opencode-snapshot-guard":
		drained, writer, err := os.Pipe()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		_ = drained.Close()
		owner, _, err := startOpenCodeSnapshotGuard(writer)
		_ = writer.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		child := exec.Command("/bin/sleep", "60")
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stdout, child.Process.Pid)
		_ = child.Wait()
		_ = owner.Close()
		os.Exit(0)
	case "--test-opencode-exact-restore":
		raw, err := os.ReadFile(os.Args[2])
		if err != nil {
			panic(err)
		}
		var activity Activity
		if err := json.Unmarshal(raw, &activity); err != nil {
			panic(err)
		}
		args, err := prepareNativeResumeCurrent(NativeResume{Activity: activity})
		if err == nil {
			err = RunConfiguredCLI(args, "opencode", activity.Configuration)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	case "--test-opencode-owner":
		binary, err := os.Executable()
		if err != nil {
			panic(err)
		}
		if len(os.Args) == 3 {
			binary = os.Args[2]
		}
		owner, ready, done, err := launchOpenCodeBackend(binary, "", os.Environ(), os.Stdout, nil, false)
		if err != nil {
			panic(err)
		}
		if id := os.Getenv("WEBMUX_TEST_OPENCODE_CLAIM"); id != "" {
			if err := assignOpenCodeConversation(owner, ready, id, false); err != nil {
				panic(err)
			}
			fmt.Println("owned OpenCode conversation ready")
		}
		_ = ready.Close()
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

	os.Exit(runIsolatedTests(m))
}

func TestOpenCodeSelectedConversationClaimsBeforeStart(t *testing.T) {
	root := t.TempDir()
	data, marker := filepath.Join(root, "data"), filepath.Join(root, "backend-started")
	t.Setenv("XDG_DATA_HOME", data)
	if err := os.MkdirAll(filepath.Join(data, "opencode"), 0700); err != nil {
		t.Fatal(err)
	}
	const id = "ses_existing_before_start"
	first, err := claimOpenCodeSession(id, 0)
	if err != nil || first == nil {
		t.Fatalf("could not claim the selected fixture session: %v", err)
	}
	t.Cleanup(func() { _ = first.Close() })

	binary := filepath.Join(root, "opencode")
	const executable = "#!/bin/sh\nprintf started > \"$WEBMUX_TEST_OPENCODE_LAUNCH_MARKER\"\n"
	if err := os.WriteFile(binary, []byte(executable), 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"XDG_DATA_HOME=" + data, "WEBMUX_TEST_OPENCODE_LAUNCH_MARKER=" + marker}
	restore := func() error {
		server, _, err := newOpenCodeObserver(binary, openCodeV2Version, root,
			[]string{"--session", id}, env, false, nil)
		if server != nil {
			server.close()
		}
		return err
	}
	if err := restore(); !errors.Is(err, errOpenCodeConversationOwner) {
		t.Fatalf("competing owner returned %v", err)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the unowned executable reached startup: %v", err)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	// The fixture executable exits without an HTTP server. Its marker shows
	// that claiming the same conversation after release admits startup.
	if err := restore(); err == nil || errors.Is(err, errOpenCodeConversationOwner) {
		t.Fatalf("unexpected result after releasing the owner: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "started" {
		t.Fatalf("released session did not start its backend: %v", err)
	}
}

func TestOpenCodeBackendEndsWithOwnedWrapper(t *testing.T) {
	for _, label := range []string{"pipe closed", "wrapper killed", "supervisor killed"} {
		t.Run(label, func(t *testing.T) {
			const session = "ses_owned_process_fixture"
			data := t.TempDir()
			if err := os.Mkdir(filepath.Join(data, "opencode"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("XDG_DATA_HOME", data)
			t.Setenv("OPENCODE_DB", "")
			if err := os.Unsetenv("OPENCODE_DB"); err != nil {
				t.Fatal(err)
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(binary, "--test-opencode-owner")
			cmd.Env = append(os.Environ(), "WEBMUX_TEST_OPENCODE_BACKEND=1", "WEBMUX_TEST_OPENCODE_CLAIM="+session)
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

			ready := make(chan map[string]bool, 1)
			ended := make(chan error, 1)
			go func() {
				reader := bufio.NewReader(output)
				seen := make(map[string]bool)
				for range 2 {
					line, _ := reader.ReadString('\n')
					seen[strings.TrimSpace(line)] = true
				}
				ready <- seen
				_, err := io.Copy(io.Discard, reader)
				ended <- err
			}()
			select {
			case seen := <-ready:
				if !seen["owned descendant ready"] || !seen["owned OpenCode conversation ready"] {
					t.Fatalf("OpenCode descendant did not acquire ownership: %v", seen)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("OpenCode fixture did not start")
			}
			if duplicate, err := claimOpenCodeSession(session, 25*time.Millisecond); err == nil {
				if duplicate != nil {
					_ = duplicate.Close()
				}
				t.Fatal("another backend acquired the live owner's conversation")
			}

			var killedSupervisor int
			switch label {
			case "pipe closed":
				if err := input.Close(); err != nil {
					t.Fatal(err)
				}
			case "wrapper killed":
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			case "supervisor killed":
				killedSupervisor = openCodeFixtureSupervisor(t, cmd.Process.Pid)
				if err := syscall.Kill(killedSupervisor, syscall.SIGKILL); err != nil {
					t.Fatal(err)
				}
				if err := input.Close(); err != nil {
					t.Fatal(err)
				}
			}
			replacement, err := claimOpenCodeSession(session, 2*time.Second)
			if err != nil || replacement == nil {
				t.Fatalf("the replacement could not claim the conversation while the old owner exited: %v", err)
			}
			_ = replacement.Close()
			if killedSupervisor != 0 && !errors.Is(syscall.Kill(-killedSupervisor, 0), syscall.ESRCH) {
				t.Fatal("a replacement claimed the conversation while the original backend group was still present")
			}
			select {
			case err := <-ended:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the backend group still holds the output pipe after wrapper termination")
			}
			if err := cmd.Wait(); (err != nil) != (label == "wrapper killed") {
				t.Fatalf("wrapper exit: %v", err)
			}
		})
	}
}

func openCodeFixtureSupervisor(t *testing.T, wrapper int) int {
	t.Helper()
	rows, err := exec.Command("/bin/ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		t.Fatal(err)
	}
	var supervisor int
	for _, row := range strings.Split(string(rows), "\n") {
		fields := strings.Fields(row)
		if len(fields) != 2 || fields[1] != strconv.Itoa(wrapper) {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 1 || supervisor != 0 {
			t.Fatal("fixture wrapper had ambiguous supervisor processes")
		}
		supervisor = pid
	}
	if supervisor == 0 {
		t.Fatal("fixture wrapper was missing its backend supervisor")
	}
	return supervisor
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
	for _, victim := range []string{"wrapper", "supervisor"} {
		t.Run(victim, func(t *testing.T) { verifyOfficialOpenCodeOwnerDeath(t, victim) })
	}
}

func verifyOfficialOpenCodeOwnerDeath(t *testing.T, victim string) {
	t.Helper()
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
	if victim == "supervisor" {
		if err := syscall.Kill(openCodeFixtureSupervisor(t, cmd.Process.Pid), syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		_ = input.Close()
	} else if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if status, err = probeOpenCodeBackend(address, password); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the private official listener survived %s termination: HTTP %d", victim, status)
		}
		time.Sleep(20 * time.Millisecond)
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

func TestOfficialOpenCodeRecoveryRejectsChangedGitProject(t *testing.T) {
	owner, _ := officialOpenCodeOwner(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	environment := append(owner.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env = owner.Dir, environment
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture Git %s: %v (%s)", args[0], err, out)
		}
	}
	git("init", "-q")
	git("remote", "add", "origin", "https://original.invalid/team/webmux-fixture.git")
	binary := owner.Args[2]
	original, _, err := newOpenCodeObserver(binary, openCodeV2Version, owner.Dir, nil, environment, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(original.close)
	if _, err := original.readStatus(ctx, true); err != nil {
		t.Fatalf("unchanged original project was refused: %v", err)
	}
	selected := original.session
	original.close()

	git("remote", "set-url", "origin", "https://replacement.invalid/team/webmux-fixture.git")
	reopened, _, err := newOpenCodeObserver(binary, openCodeV2Version, owner.Dir,
		[]string{"--session", selected}, environment, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	if _, err := reopened.read(ctx); err != nil {
		t.Fatalf("the original conversation should remain readable: %v", err)
	}
	if _, err := reopened.readStatus(ctx, true); !errors.Is(err, errOpenCodeRecoveryProjectChanged) {
		t.Fatalf("automatic continuation did not refuse the replacement project: %v", err)
	}
}

func TestOfficialOpenCodeV2ExactRestore(t *testing.T) {
	owner, _ := officialOpenCodeOwner(t)
	for _, entry := range owner.Env {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	if _, exists := os.LookupEnv("OPENCODE_DB"); exists {
		t.Skip("the exact restore fixture requires the default private store")
	}
	for _, key := range []string{"WEBMUX_RECOVERY_INSTANCE", "WEBMUX_RECOVERY_NATIVE_PARENT", "OPENCODE_CONFIG_CONTENT", "OPENCODE_PERMISSION"} {
		t.Setenv(key, "")
	}
	official := owner.Args[2]
	ctx, stop := context.WithTimeout(t.Context(), 30*time.Second)
	defer stop()
	source, _, err := newOpenCodeObserver(official, openCodeV2Version, owner.Dir, nil, os.Environ(), false, nil)
	if err != nil || source == nil {
		t.Fatalf("start official V2 fixture: %v", err)
	}
	defer source.close()
	const title = "WebMux exact restore control"
	var selected, unrelated openCodeSessionState
	if _, err := source.request(ctx, "POST", "/api/session", map[string]any{"title": title}, &selected); err != nil {
		t.Fatal(err)
	}
	if _, err := source.request(ctx, "POST", "/api/session", map[string]any{"title": "Unrelated restore control"}, &unrelated); err != nil {
		t.Fatal(err)
	}
	if selected.ID == source.session || selected.ID == unrelated.ID {
		t.Fatal("fixture sessions were not independent")
	}
	source.close()

	config := captureNativeInvocationConfiguration("opencode", []string{"opencode", "--standalone"})
	bindNativeExecutable(config, official)
	a := Activity{CLI: "opencode", CLIVersion: openCodeV2Version, NativeEvidence: "native-api", NativeSessionID: selected.ID,
		NativeStateFile: openCodeV2Store(config), Cwd: owner.Dir, Configuration: config, Argv: []string{"opencode", "--standalone"}}
	original, err := os.ReadFile(a.NativeStateFile)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"opencode", "--session", selected.ID, "--standalone"}
	args, err := prepareNativeResumeCurrent(NativeResume{Activity: a})
	if err != nil || strings.Join(args, " ") != strings.Join(want, " ") {
		t.Fatalf("exact native preflight: %v (%v)", args, err)
	}
	otherProject := a
	otherProject.Cwd = t.TempDir()
	missing := a
	missing.NativeSessionID = "ses_webmux_missing_control"
	switchStore := a
	switchStore.NativeStateFile += "-unrelated"
	selectorOnly := a
	selectorOnly.NativeEvidence = "launch-selector"
	for _, invalid := range []Activity{otherProject, missing, switchStore, selectorOnly} {
		if _, err := prepareNativeResumeCurrent(NativeResume{Activity: invalid}); err == nil {
			t.Fatal("an unverified OpenCode conversation was admitted")
		}
	}
	after, err := os.ReadFile(a.NativeStateFile)
	if err != nil || string(original) != string(after) {
		t.Fatal("preflight changed the native database")
	}

	activityPath := filepath.Join(t.TempDir(), "activity.json")
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activityPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, owner.Path, "--test-opencode-exact-restore", activityPath)
	cmd.Dir = owner.Dir
	cmd.Env = append(owner.Env, "TERM=xterm-256color")
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	defer cmd.Wait()
	defer func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }()
	result := make(chan error, 1)
	go func() {
		var screen strings.Builder
		data := make([]byte, 4096)
		for screen.Len() < 1<<20 {
			n, err := terminal.Read(data)
			screen.Write(data[:n])
			if strings.Contains(screen.String(), title) {
				result <- nil
				return
			}
			if err != nil {
				result <- err
				return
			}
		}
		result <- fmt.Errorf("terminal output limit reached")
	}()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("the restored TUI did not display the selected conversation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("the restored TUI did not display the selected conversation before the deadline")
	}
}
