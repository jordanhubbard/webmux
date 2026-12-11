//go:build darwin || linux

package coordinationclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

type sharedCodexRegistration struct {
	Server, Helper, AccessFile, Session, Invocation, CredentialFile string
	Template                                                        bool
}

type SharedCodexLaunch struct {
	Server string
	Args   []string
	Status string
	Close  func()
	Native <-chan CodexViewerSelection
}

// PrepareSharedCodexLaunch is used only by a coordinator-provisioned CLI wrapper.
// It preserves explicit embedded/remote/profile/config choices. There is no
// provider credential discovery, daemon restart or input RPC. The dedicated
// manager may create one disabled credential-free shared launch template; only
// this conversation's leaf overrides enable it with private invocation grants.
func PrepareSharedCodexLaunch(ctx context.Context, binary, directory, helper, public string, args []string, assert func() error) (SharedCodexLaunch, error) {
	out := SharedCodexLaunch{Args: append([]string(nil), args...), Status: "mcp-shared-launch-unavailable"}
	if !sharedCodexSupported(args) {
		out.Status = "mcp-policy-preserved"
		return out, nil
	}
	access, err := Load()
	if err != nil || assert == nil || assert() != nil {
		return out, nil
	}
	// Revalidate the provisioning identity and ask the live coordinator before
	// each configuration dispatch. A retained locator alone is not evidence that
	// coordinator mode or this invocation's grant is still enabled.
	permit := func() error {
		fresh, err := Load()
		if err != nil || fresh.Subject != access.Subject || fresh.Capability != access.Capability || fresh.Endpoint != access.Endpoint || fresh.Socket != access.Socket || assert() != nil {
			return native.ErrNotAuthorized
		}
		probe, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return Request(probe, fresh, "GET", "/view", nil, io.Discard)
	}
	if permit() != nil {
		return out, nil
	}
	file, err := AccessPath()
	if err != nil {
		return out, nil
	}
	p := sharedCodexRegistration{}
	p.Server, p.Template = workerbinding.SharedServer, true
	p.Helper, p.AccessFile, p.Session = helper, file, access.Subject.Session
	p.Invocation, p.CredentialFile = os.Getenv(WorkerInstanceEnv), os.Getenv(workerbinding.FileEnv)
	for _, path := range []string{binary, directory, helper, file, p.CredentialFile} {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return out, nil
		}
	}
	// This prepares a transport, not a binding proof. The broker subsequently
	// authenticates the public key and challenges the real native conversation.
	info, err := os.Lstat(p.CredentialFile)
	if !workerbinding.ValidPublicKey(public) || !workerbinding.ValidNonce(p.Invocation) || err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return out, nil
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, e := os.UserHomeDir()
		if e != nil {
			return out, nil
		}
		home = filepath.Join(userHome, ".codex")
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(home) {
		return out, nil
	}
	// Starting the same native daemon is its standard lifecycle operation. Never
	// stop/restart it or change its updater/remote-control settings on failure.
	startCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	cmd := sharedCodexDaemonCommand(startCtx, binary, directory)
	var output launchOutput
	cmd.Stdout = &output
	cmd.Stderr = &output
	err = cmd.Run()
	cancel()
	if err != nil || output.exceeded {
		return out, nil
	}
	var daemon struct {
		Socket  string `json:"socketPath"`
		Version string `json:"appServerVersion"`
	}
	records := 0
	for _, line := range bytes.Split(output.data.Bytes(), []byte("\n")) {
		var record struct {
			Socket  string `json:"socketPath"`
			Version string `json:"appServerVersion"`
		}
		if json.Unmarshal(line, &record) == nil && record.Socket != "" {
			daemon = record
			records++
		}
	}
	socket := filepath.Join(home, "app-server-control", "app-server-control.sock")
	if records != 1 || daemon.Socket != socket || daemon.Version != workerbinding.CodexVersion {
		return out, nil
	}
	_, _, err = native.CheckLocalEndpoint(socket)
	if err != nil {
		return out, nil
	}
	if err := native.EnsureCoordinationTemplate(ctx, socket, home, directory, helper, false, permit); err != nil {
		return out, nil
	}
	bridge, err := newCodexBridge(socket, directory, p, permit, nil)
	if err != nil {
		return out, nil
	}
	out.Args = append([]string{"--remote", "unix://" + bridge.socket}, args...)
	out.Status = "mcp-shared-configured"
	out.Close = bridge.close
	out.Native = bridge.native
	out.Server = p.Server
	return out, nil
}

// ObserveSharedCodexLaunch uses the native daemon lifecycle when Codex's
// effective settings permit automatic startup. The bridge preserves daemon
// configuration and forwards the TUI's requests as sent.
func ObserveSharedCodexLaunch(ctx context.Context, binary, directory, cliVersion string, args []string) SharedCodexLaunch {
	out := SharedCodexLaunch{Args: args}
	if !native.SupportsSharedViewerCLI(cliVersion) || !sharedCodexSupported(args) || !filepath.IsAbs(directory) {
		return out
	}
	for _, name := range []string{
		"CODEX_EXEC_SERVER_URL", "OPENAI_FEDERATION_RULE_ID", "OPENAI_IDENTITY_TOKEN_FILE",
		"OPENAI_IDENTITY_TOKEN_SOURCE", "OPENAI_SPIFFE_AUDIENCE", "OPENAI_SPIFFE_ID",
		"OPENAI_WORKLOAD_IDENTITY_CONTEXT",
	} {
		if _, present := os.LookupEnv(name); present {
			return out
		}
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return out
		}
		home = filepath.Join(userHome, ".codex")
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(home) {
		return out
	}
	socket := filepath.Join(home, "app-server-control", "app-server-control.sock")
	if _, err := os.Stat(socket); errors.Is(err, os.ErrNotExist) {
		if !codexAutomaticDaemonEnabled(ctx, binary, directory) ||
			sharedCodexDaemonCommand(ctx, binary, directory).Run() != nil {
			return out
		}
	}
	_, pin, err := native.CheckLocalEndpoint(socket)
	if err != nil || native.QualifyViewerDaemon(ctx, socket, home, cliVersion) != nil || pin() != nil {
		return out
	}
	qualify := func(ctx context.Context) error {
		if pin() == nil {
			return nil
		}
		// The viewer can reconnect to a new daemon in the same home. Check its
		// native identity before opening the forwarded connection. The bridge
		// pins this replacement across qualification and the dial.
		return native.QualifyViewerDaemon(ctx, socket, home, cliVersion)
	}
	bridge, err := newCodexBridge(socket, directory, sharedCodexRegistration{}, nil, qualify)
	if err != nil {
		return out
	}
	out.Args = append([]string{"--remote", "unix://" + bridge.socket, "--cd", directory}, args...)
	out.Close, out.Native = bridge.close, bridge.native
	return out
}

func codexAutomaticDaemonEnabled(ctx context.Context, binary, directory string) bool {
	if runtime.GOOS == "linux" {
		release, err := os.ReadFile("/proc/sys/kernel/osrelease")
		if err != nil || bytes.Contains(bytes.ToLower(release), []byte("microsoft")) {
			// Stock Codex determines Windows-backed WSL store eligibility
			// itself. Leave WSL startup to the native client.
			return false
		}
	}
	command := exec.CommandContext(ctx, binary, "features", "list")
	command.Dir = directory
	command.Env = CodexProcessEnvironment(command.Environ())
	var output launchOutput
	command.Stdout = &output
	if command.Run() != nil || output.exceeded {
		return false
	}
	features := make(map[string]string)
	for _, line := range strings.Split(output.data.String(), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 {
			features[fields[0]] = fields[2]
		}
	}
	if features["daemon_auto_start"] != "true" {
		return false
	}
	if features["gcp_setup_wizard"] == "false" && features["gateway_setup_wizard"] == "false" {
		return true
	}
	// Without existing native login, the stock TUI may need to run a local
	// account/provider setup flow before it can choose a shared backend.
	login := exec.CommandContext(ctx, binary, "login", "status")
	login.Dir = directory
	login.Env = command.Env
	return login.Run() == nil
}

func sharedCodexDaemonCommand(ctx context.Context, binary, directory string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, "app-server", "daemon", "start")
	cmd.Dir = directory
	// The daemon is shared across conversations and outlives this launcher.
	// WebMux bootstrap context belongs only to this wrapper and its explicit
	// per-conversation MCP environment. Preserve normal owner configuration and
	// provider selection, but never make one pane the daemon's ambient identity.
	cmd.Env = CodexProcessEnvironment(cmd.Environ())
	return cmd
}

type launchOutput struct {
	data     bytes.Buffer
	exceeded bool
}

func (b *launchOutput) Write(raw []byte) (int, error) {
	n := len(raw)
	limit := (64 << 10) - b.data.Len()
	if n > limit {
		b.exceeded = true
		raw = raw[:limit]
	}
	_, _ = b.data.Write(raw)
	return n, nil
}

// Model choices are forwarded unchanged to native thread start/resume. Other
// unsupported options retain their original local CLI launch. A remote TUI
// refuses explicit permission overrides on resume; never strip those flags.
func sharedCodexSupported(args []string) bool {
	prompt, selection := false, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return !prompt && len(args)-i <= 2
		}
		switch arg {
		case "--no-alt-screen":
		case "-m", "--model":
			if i+1 >= len(args) || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return false
			}
			i++
		case "resume":
			if prompt || selection || i+1 >= len(args) || !workerbinding.ValidThread(args[i+1]) {
				return false
			}
			selection = true
			i++
		default:
			if strings.HasPrefix(arg, "--model=") && len(arg) > len("--model=") {
				continue
			}
			if strings.HasPrefix(arg, "-") || prompt {
				return false
			}
			prompt = true
		}
	}
	return true
}
