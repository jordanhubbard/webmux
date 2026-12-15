package terminal

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func testPlanner() planner {
	return planner{platform: "linux", home: "/home/test", environment: []string{"TERM=old", "SHELL=/bin/sh", "KEEP=value"}, lookup: func(name string) (string, error) { return "/resolved/" + name, nil }}
}
func testRequest() LaunchRequest {
	return LaunchRequest{Hostname: "host.example", Username: "alice", Port: 2222, Cols: 80, Rows: 24, Transport: "ssh"}
}

func TestSSHCommandCompatibility(t *testing.T) {
	p := testPlanner()
	command, err := p.build(testRequest(), "", "/keys/key with spaces", "")
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{"-tt", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "-o", "ConnectTimeout=10", "-o", "TCPKeepAlive=yes", "-o", "StrictHostKeyChecking=accept-new", "-p", "2222", "-i", "/keys/key with spaces", "-l", "alice", "host.example"}
	if command.Path != "/resolved/ssh" || !reflect.DeepEqual(command.Args, expected) {
		t.Fatalf("command: %+v", command)
	}
	if !reflect.DeepEqual(command.Env, []string{"SHELL=/bin/sh", "KEEP=value", "TERM=xterm-256color"}) {
		t.Fatalf("environment: %v", command.Env)
	}
	if p.environment[0] != "TERM=old" {
		t.Fatal("modified parent environment")
	}
	withPassword, err := p.build(testRequest(), "fixture-password", "/keys/key with spaces", "")
	if err != nil {
		t.Fatal(err)
	}
	if withPassword.Path != "/resolved/sshpass" || !reflect.DeepEqual(withPassword.Args, append([]string{"-e", "/resolved/ssh"}, expected...)) {
		t.Fatal("wrong password transport arguments")
	}
	if strings.Contains(strings.Join(withPassword.Args, " "), "fixture-password") {
		t.Fatal("password leaked into argv")
	}
	if withPassword.Env[len(withPassword.Env)-1] != "SSHPASS=fixture-password" {
		t.Fatal("password was not passed through environment")
	}
}

func TestSSHLoopbackFastPathOnDarwin(t *testing.T) {
	p := testPlanner()
	p.platform = "darwin"
	p.currentUser = "alice"

	request := testRequest()
	request.Hostname = "localhost"
	request.Port = 22
	request.Username = ""
	command, err := p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if command.Path != "/resolved//bin/sh" || !reflect.DeepEqual(command.Args, []string{"-l"}) {
		t.Fatalf("expected local shell fast path, got: %+v", command)
	}

	request.Hostname = "127.0.0.1"
	request.Username = "alice"
	command, err = p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(command.Args, []string{"-l"}) {
		t.Fatalf("expected local shell fast path for matching user, got: %+v", command)
	}

	// Different remote user must still go through ssh, not the local shell.
	request.Username = "bob"
	command, err = p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if command.Path != "/resolved/ssh" {
		t.Fatalf("expected ssh for mismatched user, got: %+v", command)
	}

	// Non-loopback hostnames must still go through ssh.
	request.Hostname = "host.example"
	request.Username = "alice"
	command, err = p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if command.Path != "/resolved/ssh" {
		t.Fatalf("expected ssh for non-loopback host, got: %+v", command)
	}

	// Non-darwin platforms must still go through ssh even for loopback.
	p.platform = "linux"
	request.Hostname = "localhost"
	command, err = p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if command.Path != "/resolved/ssh" {
		t.Fatalf("expected ssh on non-darwin platform, got: %+v", command)
	}
}

func TestExecCommandCompatibility(t *testing.T) {
	p := testPlanner()
	request := testRequest()
	request.Transport = "exec"
	request.ExecCommand = "printf '%s' '{user}@{host}:{port}'"
	command, err := p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(command.Args, []string{"-c", "printf '%s' 'alice@host.example:2222'"}) {
		t.Fatalf("shell argv: %v", command.Args)
	}
	p.platform = "windows"
	p.environment = []string{`ComSpec=C:\Windows\System32\cmd.exe`}
	command, err = p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if command.ShellCommand != "printf '%s' 'alice@host.example:2222'" || len(command.Args) != 0 {
		t.Fatal("Windows shell line must bypass CRT quoting")
	}
	request.ExecArgv = []string{"helper", "argument with spaces", "literal \"quotes\""}
	request.ExecCwd = "/workspace"
	command, err = p.build(request, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(command.Args, request.ExecArgv[1:]) || command.ShellCommand != "" || command.Dir != "/workspace" {
		t.Fatalf("explicit argv changed: %+v", command)
	}
	request.ExecArgv = nil
	request.ExecCommand = ""
	p.environment = []string{"WEBMUX_EXEC_COMMAND=echo {host}"}
	command, err = p.build(request, "", "", "")
	if err != nil || command.ShellCommand != "echo host.example" {
		t.Fatalf("environment template: %+v, %v", command, err)
	}
}

func TestMoshCommandCompatibility(t *testing.T) {
	request := testRequest()
	request.Transport = "mosh"
	command, err := testPlanner().build(request, "", "/keys/alice's key", "/usr/local/bin/mosh-server")
	if err != nil {
		t.Fatal(err)
	}
	expected := []string{`--ssh=ssh -o StrictHostKeyChecking=accept-new -p 2222 -i '/keys/alice'"'"'s key'`, "--server=/usr/local/bin/mosh-server", "--", "alice@host.example"}
	if !reflect.DeepEqual(command.Args, expected) {
		t.Fatalf("mosh args: %v", command.Args)
	}
}

func TestMoshServiceLocale(t *testing.T) {
	for _, tc := range []struct {
		name, platform, transport string
		env, want                 []string
	}{
		{"launchd", "darwin", "mosh", nil, []string{"LANG=en_US.UTF-8"}},
		{"linux service", "linux", "mosh", nil, []string{"LANG=C.UTF-8"}},
		{"empty locale", "darwin", "mosh", []string{"LANG=", "LC_ALL=", "LC_CTYPE="}, []string{"LC_ALL=", "LC_CTYPE=", "LANG=en_US.UTF-8"}},
		{"explicit language", "darwin", "mosh", []string{"LANG=de_DE.UTF-8"}, []string{"LANG=de_DE.UTF-8"}},
		{"explicit ctype", "darwin", "mosh", []string{"LC_CTYPE=UTF-8"}, []string{"LC_CTYPE=UTF-8"}},
		{"explicit override", "darwin", "mosh", []string{"LC_ALL=C"}, []string{"LC_ALL=C"}},
		{"messages only", "darwin", "mosh", []string{"LC_MESSAGES=C"}, []string{"LC_MESSAGES=C", "LANG=en_US.UTF-8"}},
		{"ssh unchanged", "darwin", "ssh", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			p.platform = tc.platform
			p.environment = append(p.environment, tc.env...)
			r := testRequest()
			r.Transport = tc.transport
			command, err := p.build(r, "", "", "")
			if err != nil {
				t.Fatal(err)
			}
			var locales []string
			for _, value := range command.Env {
				if strings.HasPrefix(value, "LANG=") || strings.HasPrefix(value, "LC_") {
					locales = append(locales, value)
				}
			}
			if !reflect.DeepEqual(locales, tc.want) {
				t.Fatalf("locale environment = %v, want %v", locales, tc.want)
			}
		})
	}
}

func TestLauncherRejectsInvalidInputsAndMissingTools(t *testing.T) {
	for _, change := range []func(*LaunchRequest){
		func(r *LaunchRequest) { r.Hostname = "" },
		func(r *LaunchRequest) { r.Hostname = "host with spaces" },
		func(r *LaunchRequest) { r.Username = "user with spaces" },
		func(r *LaunchRequest) { r.Port = -1 },
		func(r *LaunchRequest) { r.Port = 65536 },
		func(r *LaunchRequest) { r.Transport = "unknown" },
		func(r *LaunchRequest) { r.Transport = "exec" },
	} {
		request := testRequest()
		change(&request)
		if _, err := testPlanner().build(request, "", "", ""); err == nil {
			t.Fatalf("accepted invalid request: %+v", request)
		}
	}
	p := testPlanner()
	p.lookup = func(name string) (string, error) {
		if name == "ssh" {
			return "/ssh", nil
		}
		return "", errors.New("missing")
	}
	if _, err := p.build(testRequest(), "password", "", ""); err == nil || err.Error() != "Password authentication requires sshpass to be installed on the jump box" {
		t.Fatalf("missing sshpass: %v", err)
	}
	request := testRequest()
	request.Transport = "mosh"
	if _, err := p.build(request, "", "", ""); err == nil || err.Error() != "mosh is not installed on this system" {
		t.Fatalf("missing mosh: %v", err)
	}
	if _, err := testPlanner().build(request, "", "", "relative/path"); err == nil {
		t.Fatal("accepted invalid server path")
	}
}

func TestDarwinLoopbackSSHBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, host, user, currentUser, password, key, want string
		port                                               int
	}{
		{name: "default port", host: "localhost", currentUser: "alice", want: "/resolved//bin/sh"},
		{name: "case insensitive localhost", host: "LOCALHOST", user: "alice", currentUser: "alice", want: "/resolved//bin/sh"},
		{name: "IPv6 loopback", host: "[::1]", user: "alice", currentUser: "alice", want: "/resolved//bin/sh"},
		{name: "unknown identity", host: "localhost", want: "/resolved/ssh"},
		{name: "custom port", host: "localhost", currentUser: "alice", port: 2222, want: "/resolved/ssh"},
		{name: "explicit key", host: "localhost", currentUser: "alice", key: "/keys/local", want: "/resolved/ssh"},
		{name: "explicit password", host: "localhost", currentUser: "alice", password: "fixture", want: "/resolved/sshpass"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlanner()
			p.platform = "darwin"
			p.currentUser = tc.currentUser
			r := testRequest()
			r.Hostname = tc.host
			r.Username = tc.user
			r.Port = tc.port
			c, err := p.build(r, tc.password, tc.key, "")
			if err != nil {
				t.Fatal(err)
			}
			if c.Path != tc.want {
				t.Fatalf("path=%q want=%q", c.Path, tc.want)
			}
		})
	}
}

func TestLocalTmuxCommand(t *testing.T) {
	p := testPlanner()
	p.environment = append(p.environment, "TMUX=/tmp/parent", "TMUX_PANE=%1")
	r := LaunchRequest{SessionID: "12345678-1234-1234-1234-123456789abc", Hostname: "localhost", Transport: "local", Cols: 80, Rows: 24}
	c, err := p.build(r, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Path != "/resolved/tmux" || !reflect.DeepEqual(c.Args, []string{"new-session", "-A", "-s", "webmux-" + r.SessionID, ";", "set-option", "-t", "webmux-" + r.SessionID, "mouse", "on"}) {
		t.Fatalf("command: %+v", c)
	}
	for _, env := range c.Env {
		if strings.HasPrefix(env, "TMUX=") || strings.HasPrefix(env, "TMUX_PANE=") {
			t.Fatalf("inherited parent tmux: %s", env)
		}
	}
	for _, mutate := range []func(*LaunchRequest){
		func(r *LaunchRequest) { r.Hostname = "remote" },
		func(r *LaunchRequest) { r.Username = "root" },
		func(r *LaunchRequest) { r.SessionID = "other:session" },
		func(r *LaunchRequest) { r.ExecCommand = "echo unsafe" },
	} {
		bad := r
		mutate(&bad)
		if _, err := p.build(bad, "", "", ""); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	p.lookup = func(string) (string, error) { return "", errors.New("missing") }
	if _, err := p.build(r, "", "", ""); err == nil || !strings.Contains(err.Error(), "require tmux") {
		t.Fatalf("missing tmux: %v", err)
	}
}

func TestWindowsLocalUsesNativeProviderWithoutTmux(t *testing.T) {
	p := testPlanner()
	p.platform = "windows"
	p.browserShell = `C:\WebMux\webmux.exe`
	p.lookup = func(name string) (string, error) { t.Fatalf("Windows local launch looked up %s", name); return "", nil }
	r := LaunchRequest{SessionID: "12345678-1234-4234-a234-123456789abc", RecoveryKey: strings.Repeat("a", 32), Hostname: "localhost", Transport: "local", Cols: 80, Rows: 24}
	command, err := p.build(r, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if command.Path != p.browserShell || !reflect.DeepEqual(command.Args, []string{"--browser-shell"}) {
		t.Fatalf("wrong Windows local launch: %+v", command)
	}
	r.RecoveryKey = ""
	if _, err = p.build(r, "", "", ""); err == nil {
		t.Fatal("accepted an unowned Windows local terminal")
	}
}

func TestDurableLocalWorkloadDoesNotScopeRemoteOrUnownedShells(t *testing.T) {
	const marker = "WEBMUX_RECOVERY_LOCAL_WORKLOAD=1"
	p := testPlanner()
	p.browserShell = "/resolved/webmux"
	p.environment = append(p.environment, marker)
	request := testRequest()
	request.SessionID = "12345678-1234-4234-a234-123456789abc"
	request.RecoveryKey = strings.Repeat("a", 32)
	remote, err := p.build(request, "", "", "")
	if err != nil || slices.Contains(remote.Env, marker) {
		t.Fatalf("SSH inherited the local workload flag: %v", err)
	}
	request.Transport, request.Hostname, request.Username = "local", "localhost", ""
	local, err := p.build(request, "", "", "")
	if err != nil || !slices.Contains(local.Env, marker) {
		t.Fatalf("durable local terminal did not request its workload scope: %v", err)
	}
	request.RecoveryKey = ""
	unowned, err := p.build(request, "", "", "")
	if err != nil || slices.Contains(unowned.Env, marker) {
		t.Fatalf("shell without a recovery identity requested a workload scope: %v", err)
	}
}

func TestCoordinationEnvironmentDoesNotCrossSessionBoundary(t *testing.T) {
	for _, platform := range []string{"linux", "darwin", "windows"} {
		t.Run(platform, func(t *testing.T) {
			p := testPlanner()
			p.platform = platform
			p.environment = append(p.environment, "WEBMUX_COORDINATION_FILE=foreign-file", "WEBMUX_COORDINATION_CLI=foreign-cli", "WEBMUX_COORDINATION_TOKEN=foreign-token", "WEBMUX_COORDINATION_CACHE_HOME=foreign-cache", "TMUX=foreign-tmux", "TMUX_PANE=foreign-pane")
			if platform == "windows" {
				p.environment = append(p.environment, "WebMux_Coordination_File=foreign-mixed-case")
			}
			r := testRequest()
			r.Transport, r.ExecCommand = "exec", "echo ready"
			for _, provision := range []bool{false, true} {
				if provision {
					r.Coordination = &CoordinationAccess{File: "/private/own.json", CLI: "/installed/webmux", CacheHome: "/private/own-cache"}
				}
				c, err := p.build(r, "", "", "")
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(strings.Join(c.Env, "\n"), "foreign-") {
					t.Fatal("inherited another session's coordination access")
				}
				own := strings.Contains(strings.Join(c.Env, "\n"), "WEBMUX_COORDINATION_FILE=/private/own.json")
				if own != provision || strings.Contains(strings.Join(c.Args, " "), "own.json") {
					t.Fatal("scoped interface missing or present in argv")
				}
				if strings.Contains(strings.Join(c.Env, "\n"), "WEBMUX_COORDINATION_CACHE_HOME=/private/own-cache") != provision {
					t.Fatal("trusted local locator root was lost or inherited")
				}
			}
		})
	}
}

func TestCoordinationCacheRootStaysOnExecutionHost(t *testing.T) {
	p := testPlanner()
	p.environment = append(p.environment, "WEBMUX_COORDINATION_CACHE_HOME=/foreign/cache")
	r := testRequest()
	r.Transport = "ssh"
	r.Coordination = &CoordinationAccess{File: "/private/own.json", CLI: "/installed/webmux", CacheHome: "/local/cache"}
	command, err := p.build(r, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range append(command.Env, command.Args...) {
		if strings.Contains(value, "WEBMUX_COORDINATION_CACHE_HOME=") || strings.Contains(value, "/local/cache") || strings.Contains(value, "/foreign/cache") {
			t.Fatal("local coordination cache root leaked into remote launch")
		}
	}
}

func TestInputReadinessIsSpecificToUnixLocalTmux(t *testing.T) {
	for _, platform := range []string{"linux", "darwin", "windows"} {
		for _, transport := range []string{"local", "exec", "ssh"} {
			t.Run(platform+"/"+transport, func(t *testing.T) {
				p := testPlanner()
				p.platform = platform
				p.browserShell = "/owned/webmux"
				r := LaunchRequest{SessionID: "12345678-1234-4234-a234-123456789abc", RecoveryKey: strings.Repeat("a", 32), Hostname: "localhost", Transport: transport, Cols: 80, Rows: 24}
				if transport == "exec" {
					r.ExecArgv = []string{"silent-command"}
				}
				command, err := p.build(r, "", "", "")
				if err != nil {
					t.Fatal(err)
				}
				want := transport == "local" && platform != "windows"
				if command.InputAfterOutput != want {
					t.Fatalf("input readiness=%v want %v", command.InputAfterOutput, want)
				}
			})
		}
	}
}
