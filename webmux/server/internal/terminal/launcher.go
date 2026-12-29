package terminal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/browseropen"
	"github.com/jordanhubbard/webmux/server/internal/config"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

// CoordinationAccess locates the session-scoped interface without carrying a bearer in argv.
type CoordinationAccess struct {
	File string
	CLI  string
	// Local execution only; remote hosts resolve their own private cache root.
	CacheHome string
}

// LaunchRequest carries internal session state; address fields are validated
// again before constructing a terminal or companion SSH command.
// Passwords are separate so they cannot accidentally enter persisted sessions.
type LaunchRequest struct {
	ResolvedKeyPath                      *string             `json:"-"`
	controlPath                          string              // Private to this run, never serialized or persisted.
	Coordination                         *CoordinationAccess `json:"-"`
	RecoveryKey                          string              `json:"-"`
	RecoverySeed                         *recovery.Activity  `json:"-"`
	SessionID                            string
	Hostname, Username, Transport, KeyID string
	Port, Cols, Rows                     int
	ExecCommand                          string
	ExecArgv                             []string
	ExecCwd                              string
}

type Launcher struct {
	Store      *storage.Store
	ControlDir string
}

func (l Launcher) Launch(request LaunchRequest, password string) (*Process, error) {
	request.controlPath = SSHControlPath(l.ControlDir, request.SessionID)
	if request.Coordination != nil && l.ControlDir != "" && (request.Transport == "ssh" || request.Transport == "mosh" || request.Transport == "") {
		generation, err := recovery.NewInstance()
		if err != nil {
			return nil, err
		}
		request.controlPath = SSHControlPath(l.ControlDir, request.SessionID+"/"+generation)
	}
	keyPath, moshServer := "", ""
	if request.ResolvedKeyPath != nil {
		keyPath = *request.ResolvedKeyPath
	} else if request.Transport != "exec" && request.Transport != "local" && request.KeyID != "" {
		var document struct {
			Keys []struct {
				ID   string `yaml:"id"`
				Path string `yaml:"private_key_path"`
			} `yaml:"keys"`
		}
		if err := l.Store.ReadConfig("keys.yaml", &document); err != nil {
			return nil, fmt.Errorf("load SSH keys: %w", err)
		}
		for _, key := range document.Keys {
			if key.ID == request.KeyID {
				keyPath = key.Path
				break
			}
		}
	}
	if request.Transport == "mosh" {
		var document struct {
			App struct {
				Transport struct {
					Server string `yaml:"mosh_server_path"`
				} `yaml:"transport"`
			} `yaml:"app"`
		}
		if err := l.Store.ReadConfig("app.yaml", &document); err != nil {
			return nil, fmt.Errorf("load mosh configuration: %w", err)
		}
		moshServer = document.App.Transport.Server
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	currentUser := ""
	if u, err := user.Current(); err == nil {
		currentUser = u.Username
	}
	browserShell, err := os.Executable()
	if err != nil {
		return nil, err
	}
	command, err := (planner{controlPath: request.controlPath, browserShell: browserShell, platform: runtime.GOOS, home: home, environment: os.Environ(), lookup: exec.LookPath, currentUser: currentUser}).build(request, password, keyPath, moshServer)
	if err != nil {
		return nil, err
	}
	local := request.Transport == "local" || command.Path == browserShell
	if !local && password == "" && (request.Transport == "ssh" || request.Transport == "" || request.Transport == "mosh") {
		// Probe in the PTY child, not under the broker's lock during restore.
		payload, err := json.Marshal(browserConnect{Request: request, KeyPath: keyPath, Path: command.Path, Args: command.Args, ControlPath: request.controlPath})
		if err != nil {
			return nil, err
		}
		command.Path, command.Args = browserShell, []string{"--browser-connect", string(payload)}
	}
	process, err := startLaunch(request, command)
	if process != nil {
		// A tmux client can exit zero after a detach or a failed pane exit.
		// The SSH helper may attach to tmux on hosts with durable recovery.
		process.exitIsClient = filepath.Base(command.Path) == "tmux" || request.Transport == "mosh" ||
			command.Path == browserShell && len(command.Args) > 0 &&
				(command.Args[0] == "--session-shell" || command.Args[0] == "--browser-connect")
		process.browserLocal = local
		process.controlPath = request.controlPath
		if !local && request.Coordination != nil && l.ControlDir != "" {
			process.controlClose = func() { closeCoordinationMaster(request, request.controlPath) }
		}
		if request.Transport != "exec" && (local || password == "") {
			process.recovery = func(ctx context.Context, rpc recovery.RPCRequest) recovery.RPCResponse {
				return l.Recovery(ctx, request, local, rpc)
			}
		}
	}
	return process, err
}

type planner struct {
	controlPath                 string
	platform, home, currentUser string
	browserShell                string
	environment                 []string
	lookup                      func(string) (string, error)
}

func isLoopbackHost(hostname string) bool {
	switch strings.ToLower(hostname) {
	case "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return false
}

func (p planner) env(name string) string {
	for i := len(p.environment) - 1; i >= 0; i-- {
		key, value, ok := strings.Cut(p.environment[i], "=")
		if ok && (key == name || p.platform == "windows" && strings.EqualFold(key, name)) {
			return value
		}
	}
	return ""
}

func (p planner) build(request LaunchRequest, password, keyPath, moshServer string) (Command, error) {
	var command Command
	if err := ValidateSSHAddress(request.Hostname, request.Username, request.Port); err != nil {
		return command, err
	}
	if request.Port == 0 {
		request.Port = 22
	}
	if err := ValidateDimensions(request.Cols, request.Rows); err != nil {
		return command, err
	}
	command = Command{Dir: p.home, Cols: request.Cols, Rows: request.Rows, Env: append([]string{}, p.environment...)}
	// A new PTY must not inherit another terminal's control/metadata routing.
	for i := len(command.Env) - 1; i >= 0; i-- {
		key, _, _ := strings.Cut(command.Env[i], "=")
		if p.platform == "windows" {
			key = strings.ToUpper(key)
		}
		if key == "TERM" || key == "TMUX" || key == "TMUX_PANE" || strings.HasPrefix(key, "WEBMUX_RECOVERY_") || strings.HasPrefix(key, "WEBMUX_COORDINATION_") {
			command.Env = append(command.Env[:i], command.Env[i+1:]...)
		}
	}
	command.Env = append(command.Env, "TERM=xterm-256color")
	if request.Coordination != nil {
		command.Env = append(command.Env, "WEBMUX_COORDINATION_FILE="+request.Coordination.File, "WEBMUX_COORDINATION_CLI="+request.Coordination.CLI)
		if request.Coordination.CacheHome != "" && (request.Transport == "local" || request.Transport == "exec") {
			command.Env = append(command.Env, "WEBMUX_COORDINATION_CACHE_HOME="+request.Coordination.CacheHome)
		}
	}
	if request.RecoveryKey != "" {
		command.Env = append(command.Env, "WEBMUX_RECOVERY_KEY="+request.RecoveryKey, "WEBMUX_RECOVERY_SESSION="+request.SessionID)
		if request.RecoverySeed != nil {
			data, err := json.Marshal(request.RecoverySeed)
			if err == nil && len(data) <= 48<<10 {
				command.Env = append(command.Env, "WEBMUX_RECOVERY_SEED="+base64.RawURLEncoding.EncodeToString(data))
			} else {
				command.Env = append(command.Env, "WEBMUX_RECOVERY_SEED_UNAVAILABLE=1")
			}
		}
	}
	resolve := func(name string) (string, error) {
		path, err := p.lookup(name)
		if err != nil {
			return "", fmt.Errorf("%s is not installed or is not available on PATH", name)
		}
		return path, nil
	}
	var err error
	switch request.Transport {
	case "local":
		if request.Hostname != "localhost" || request.Username != "" || password != "" || keyPath != "" || request.KeyID != "" || request.ExecCommand != "" || len(request.ExecArgv) != 0 {
			return Command{}, errors.New("local connections must use localhost without credentials or commands")
		}
		if !regexp.MustCompile(`^[a-f0-9-]{36}$`).MatchString(request.SessionID) {
			return Command{}, errors.New("invalid local session ID")
		}
		if p.platform == "windows" {
			if p.browserShell == "" || request.RecoveryKey == "" {
				return Command{}, errors.New("Windows local terminals require a session-owned native provider")
			}
			command.Path, command.Args = p.browserShell, []string{"--browser-shell"}
			break
		}
		// tmux may flush input while configuring its attaching PTY. The broker
		// must retain early keystrokes until actual terminal output follows.
		command.InputAfterOutput = true
		command.Path, err = resolve("tmux")
		if err != nil {
			return Command{}, errors.New("Local terminals require tmux installed on the WebMux server and available on PATH")
		}
		// Detaching the client leaves the shell alive for reconnect and recovery.
		// Mouse mode lets tmux handle wheel events in its alternate screen and
		// enter copy mode for pane history. Set it on this session only, including
		// when -A reattaches an existing shell.
		session := "webmux-" + request.SessionID
		command.Args = []string{"new-session", "-A", "-s", session}
		if p.browserShell != "" {
			command.Args = append(command.Args, "--", p.browserShell, "--browser-shell")
		}
		command.Args = append(command.Args, ";", "set-option", "-t", session, "mouse", "on")
		for i := len(command.Env) - 1; i >= 0; i-- {
			if strings.HasPrefix(command.Env[i], "TMUX=") || strings.HasPrefix(command.Env[i], "TMUX_PANE=") {
				command.Env = append(command.Env[:i], command.Env[i+1:]...)
			}
		}
		if p.browserShell != "" && request.RecoveryKey != "" {
			command.Path, command.Args = p.browserShell, []string{"--session-shell"}
			command.Env = append(command.Env, "WEBMUX_RECOVERY_LOCAL_WORKLOAD=1")
		}
	case "exec":
		if request.ExecCwd != "" {
			command.Dir = request.ExecCwd
		}
		if len(request.ExecArgv) > 0 {
			command.Path, err = resolve(request.ExecArgv[0])
			command.Args = append([]string{}, request.ExecArgv[1:]...)
			break
		}
		template := request.ExecCommand
		if template == "" {
			template = p.env("WEBMUX_EXEC_COMMAND")
		}
		if template == "" {
			return Command{}, &config.ValidationError{Message: "No launch command is saved for this terminal, and WEBMUX_EXEC_COMMAND is unset on the server."}
		}
		line := strings.NewReplacer("{host}", request.Hostname, "{port}", strconv.Itoa(request.Port), "{user}", request.Username).Replace(template)
		if p.platform == "windows" {
			shell := p.env("COMSPEC")
			if shell == "" {
				shell = "cmd.exe"
			}
			command.Path, err = resolve(shell)
			command.ShellCommand = line
		} else {
			shell := strings.TrimSpace(p.env("SHELL"))
			if shell == "" {
				shell = "/bin/sh"
			}
			command.Path, err = resolve(shell)
			command.Args = []string{"-c", line}
		}
	case "mosh":
		// Service managers such as launchd may supply no locale. Mosh refuses
		// the resulting ASCII default; supply UTF-8 only when the operator has
		// not configured any character-set locale (LC_ALL > LC_CTYPE > LANG).
		if p.env("LC_ALL") == "" && p.env("LC_CTYPE") == "" && p.env("LANG") == "" {
			locale := "C.UTF-8"
			if p.platform == "darwin" {
				locale = "en_US.UTF-8"
			}
			for i := len(command.Env) - 1; i >= 0; i-- {
				if strings.HasPrefix(command.Env[i], "LANG=") || p.platform == "windows" && strings.HasPrefix(strings.ToUpper(command.Env[i]), "LANG=") {
					command.Env = append(command.Env[:i], command.Env[i+1:]...)
				}
			}
			command.Env = append(command.Env, "LANG="+locale)
		}
		command.Path, err = resolve("mosh")
		if err != nil {
			return Command{}, errors.New("mosh is not installed on this system")
		}
		ssh := "ssh -o StrictHostKeyChecking=accept-new -p " + strconv.Itoa(request.Port)
		if p.controlPath != "" {
			ssh += " -o ControlMaster=auto -o ControlPersist=60 -o " + shellQuote("ControlPath="+p.controlPath)
		}
		if keyPath != "" {
			ssh += " -i " + shellQuote(keyPath)
		}
		command.Args = []string{"--ssh=" + ssh}
		if moshServer != "" {
			if err := config.ValidateMoshServerPath(moshServer); err != nil {
				return Command{}, err
			}
			command.Args = append(command.Args, "--server="+moshServer)
		}
		destination := request.Hostname
		if request.Username != "" {
			destination = request.Username + "@" + destination
		}
		// Mosh permutes options even after the destination. Terminate its
		// option parser before appending remote helper flags such as
		// --session-attach or --browser-shell.
		command.Args = append(command.Args, "--", destination)

	case "ssh", "":
		// On macOS, an ssh hop to the local machine lands in a fresh sshd
		// session with no Aqua/keychain attachment, breaking keyring-backed
		// CLIs (e.g. jira-cli) even though the webmux server itself runs in
		// the user's unlocked GUI session. Skip the unnecessary ssh hop for
		// same-user loopback connections so the spawned shell inherits that
		// session directly, same as any other locally spawned PTY.
		if p.platform == "darwin" && p.currentUser != "" && isLoopbackHost(request.Hostname) &&
			request.Port == 22 && password == "" && keyPath == "" &&
			(request.Username == "" || request.Username == p.currentUser) {
			shell := strings.TrimSpace(p.env("SHELL"))
			if shell == "" {
				shell = "/bin/sh"
			}
			command.Path, err = resolve(shell)
			command.Args = []string{"-l"}
			if p.browserShell != "" {
				command.Path = p.browserShell
				command.Args = []string{"--browser-shell"}
				if _, tmuxErr := p.lookup("tmux"); tmuxErr == nil && request.RecoveryKey != "" {
					command.Args = []string{"--session-shell"}
				}
			}
			break
		}
		command.Path, err = resolve("ssh")
		command.Args = []string{"-tt", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "-o", "ConnectTimeout=10", "-o", "TCPKeepAlive=yes", "-o", "StrictHostKeyChecking=accept-new", "-p", strconv.Itoa(request.Port)}
		if p.controlPath != "" {
			command.Args = append(command.Args, "-o", "ControlMaster=auto", "-o", "ControlPersist=no", "-o", "ControlPath="+p.controlPath)
		}
		if keyPath != "" {
			command.Args = append(command.Args, "-i", keyPath)
		}
		if request.Username != "" {
			command.Args = append(command.Args, "-l", request.Username)
		}
		command.Args = append(command.Args, request.Hostname)

		if err == nil && password != "" {
			ssh := command.Path
			command.Path, err = resolve("sshpass")
			if err != nil {
				return Command{}, errors.New("Password authentication requires sshpass to be installed on the jump box")
			}
			command.Args = append([]string{"-e", ssh}, command.Args...)
			command.Env = append(command.Env, "SSHPASS="+password)
		}
	default:
		return Command{}, errors.New("unsupported terminal transport")
	}
	if err != nil {
		return Command{}, err
	}
	return command, nil
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }

// Probe with a portable command before changing SSH's login behavior. Missing
// helpers (including on Windows SSH hosts) leave the normal shell available.
func remoteBrowserAvailable(r LaunchRequest, keyPath string) bool {
	if r.Transport != "ssh" && r.Transport != "mosh" && r.Transport != "" {
		return false
	}
	if ValidateSSHAddress(r.Hostname, r.Username, r.Port) != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	port := r.Port
	if port == 0 {
		port = 22
	}
	args := []string{"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=2", "-p", strconv.Itoa(port)}
	if keyPath != "" {
		args = append(args, "-i", keyPath)
	}
	if r.Username != "" {
		args = append(args, "-l", r.Username)
	}
	args = append(args, "--", r.Hostname, "webmux --browser-capabilities")
	output, err := exec.CommandContext(ctx, "ssh", args...).Output()
	return err == nil && strings.TrimSpace(string(output)) == "1"
}

// browserConnect contains no environment or password; it is an internal argv
// payload to a child of the same WebMux binary, never an HTTP request.
type browserConnect struct {
	Request       LaunchRequest
	KeyPath, Path string
	Args          []string
	ControlPath   string
}

func ConnectBrowser(payload string) error {
	var value browserConnect
	if err := json.Unmarshal([]byte(payload), &value); err != nil {
		return err
	}
	if prepareRemoteRecovery(&value) {
		// Provisioning happened over authenticated stdin before this terminal
		// attaches. The attach argv contains only the stable provider identity.
	} else {
		fmt.Fprintln(os.Stderr, "[WebMux] WARNING: This SSH terminal is not protected against disconnects or WebMux restarts. Durable recovery could not be initialized; install WebMux and tmux on the execution host and reconnect before starting work.")
		if remoteBrowserAvailable(value.Request, value.KeyPath) {
			if value.Request.Transport == "mosh" {
				value.Args = append(value.Args, "webmux", "--browser-shell")
			} else {
				value.Args = append(value.Args, "webmux --browser-shell")
			}
		}
		if value.Request.Transport != "mosh" {
			// With no tmux attachment, SSH reports the remote command's
			// exit status. Older helpers leave this route unverified.
			if packet, err := recovery.Packet(recovery.Event{Kind: "shell-exit", Mode: "direct-ssh", SessionID: value.Request.SessionID}); err == nil {
				fmt.Fprint(os.Stdout, packet)
			}
		}
	}
	// Keep ordinary SSH available, but make the missing durability explicit.
	return browseropen.Execute(value.Path, append([]string{value.Path}, value.Args...), os.Environ())
}
