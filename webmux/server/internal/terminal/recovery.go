package terminal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/browseropen"
	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

// Recovery uses the execution host's account. Mosh has its own terminal screen
// protocol, so metadata/control uses this separate authenticated SSH pipe.
// Passwords are not persisted or silently replayed for background requests.
func (l Launcher) Recovery(ctx context.Context, launch LaunchRequest, local bool, request recovery.RPCRequest) recovery.RPCResponse {
	request.Protocol, request.SessionID, request.Key = 1, launch.SessionID, launch.RecoveryKey
	if local {
		return recovery.HostRPC(ctx, request)
	}
	response := recovery.RPCResponse{Protocol: 1}
	controlPath := launch.controlPath
	if controlPath == "" {
		controlPath = SSHControlPath(l.ControlDir, launch.SessionID)
	}
	args, err := recoverySSHArgs(launch, controlPath)
	if err != nil {
		response.Error = err.Error()
		return response
	}
	if launch.KeyID != "" {
		var document struct {
			Keys []struct {
				ID   string `yaml:"id"`
				Path string `yaml:"private_key_path"`
			} `yaml:"keys"`
		}
		if err := l.Store.ReadConfig("keys.yaml", &document); err != nil {
			response.Error = "Cannot load the execution host's SSH key configuration"
			return response
		}
		path := ""
		for _, key := range document.Keys {
			if key.ID == launch.KeyID {
				path = key.Path
				break
			}
		}
		if path == "" {
			response.Error = "The execution host's configured SSH key is unavailable"
			return response
		}
		args = append([]string{"-i", path}, args...)
	}
	return remoteRecoveryRPC(ctx, args, request)
}

func remoteRecoveryRPC(ctx context.Context, args []string, request recovery.RPCRequest) recovery.RPCResponse {
	response := recovery.RPCResponse{Protocol: 1}
	data, err := json.Marshal(request)
	if err != nil {
		response.Error = "Cannot encode the recovery control request"
		return response
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "ssh", args...)
	command.Stdin = bytes.NewReader(data)
	output, err := command.StdoutPipe()
	if err == nil {
		err = command.Start()
	}
	if err != nil {
		response.Error = "Cannot open the execution host's authenticated recovery channel"
		return response
	}
	// Bound output before JSON decoding, and close the pipe before Wait on an
	// invalid/oversized response so an untrusted host cannot fill memory or hang.
	data, readErr := io.ReadAll(io.LimitReader(output, (256<<10)+1))
	_ = output.Close()
	waitErr := command.Wait()
	if readErr != nil || waitErr != nil || len(data) > 256<<10 || json.Unmarshal(data, &response) != nil || response.Protocol != 1 {
		return recovery.RPCResponse{Protocol: 1, Error: "The execution host's recovery helper is unavailable or could not authenticate. Reconnect or recover manually; retained logs remain available."}
	}
	return response
}

func recoveryLaunchEvidence() (*recovery.Activity, error) {
	encoded := os.Getenv("WEBMUX_RECOVERY_SEED")
	if encoded == "" {
		return nil, nil
	}
	if len(encoded) > 64<<10 {
		return nil, errors.New("recovery launch evidence exceeds its limit")
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errors.New("invalid recovery launch evidence")
	}
	var activity recovery.Activity
	if json.Unmarshal(data, &activity) != nil {
		return nil, errors.New("invalid recovery launch evidence")
	}
	return &activity, nil
}

func probeRemoteRecovery(args []string) error {
	const replyLimit = 4096
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "ssh", args...)
	// Use private pipes rather than exec-managed copies: a descendant that
	// inherited either descriptor must not make Wait outlive the deadline.
	output, writer, err := sshProbePipe()
	if err != nil {
		return errors.New("could not run the local SSH client")
	}
	diagnostics, diagnosticWriter, err := sshProbePipe()
	if err != nil {
		_ = writer.Close()
		_ = output.Close()
		return errors.New("could not run the local SSH client")
	}
	// A wrapper's child can keep stdout open even after the SSH process exits.
	deadline, _ := ctx.Deadline()
	if output.SetReadDeadline(deadline) != nil || diagnostics.SetReadDeadline(deadline) != nil {
		_, _, _, _ = writer.Close(), output.Close(), diagnosticWriter.Close(), diagnostics.Close()
		return errors.New("could not run the local SSH client")
	}
	command.Stdout, command.Stderr = writer, diagnosticWriter
	err = command.Start()
	_, _ = writer.Close(), diagnosticWriter.Close()
	if err != nil {
		_, _ = output.Close(), diagnostics.Close()
		return errors.New("could not run the local SSH client")
	}
	// SSH's own stderr identifies the failing phase. Retain only a bounded
	// prefix and never surface it; classification maps it to fixed text.
	stderr := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(io.LimitReader(diagnostics, sshDiagnosticLimit))
		_, _ = io.Copy(io.Discard, diagnostics)
		stderr <- data
	}()
	defer diagnostics.Close()
	reply, readErr := io.ReadAll(io.LimitReader(output, replyLimit+1))
	_ = output.Close()
	if len(reply) > replyLimit {
		cancel()
		_ = command.Wait()
		return errors.New("unexpected capability reply from the remote helper")
	}
	err = command.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(readErr, os.ErrDeadlineExceeded) {
		return errors.New("probe exceeded the three-second deadline")
	}
	if err == nil {
		if readErr != nil || strings.TrimSpace(string(reply)) != "1" {
			return errors.New("unexpected capability reply from the remote helper")
		}
		return nil
	}
	// SSH may report private configuration or arbitrary remote output. Expose
	// only the failure category and exit status in the terminal transcript.
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return errors.New("could not run the local SSH client")
	}
	switch exit.ExitCode() {
	case 127:
		return errors.New("remote helper command unavailable (exit 127)")
	case 255:
		// SSH has exited; its stderr ends now unless a descendant (for example
		// a ProxyCommand) still holds it, in which case the deadline applies.
		if phase := sshFailurePhase(<-stderr); phase != "" {
			return errors.New("SSH connection or authentication failed (exit 255): " + phase)
		}
		return errors.New("SSH connection or authentication failed (exit 255)")
	default:
		return fmt.Errorf("SSH probe failed (exit %d)", exit.ExitCode())
	}
}

const (
	sshDiagnosticLimit               = 8 << 10
	serverClosedBeforeAuthentication = "server closed the connection before authentication (sshd MaxStartups or PerSourcePenalties admission refusal)"
)

// sshFailurePhase maps OpenSSH client diagnostics to the first failing
// connection phase. Raw stderr can include private configuration, host names
// or remote output, so only these fixed descriptions are ever reported.
func sshFailurePhase(stderr []byte) string {
	text := string(stderr)
	phases := []struct{ marker, phase string }{
		{"Could not resolve hostname", "host name lookup failed"},
		{"Connection refused", "TCP connection refused"},
		{"Connection timed out", "TCP connection timed out"},
		{"Operation timed out", "TCP connection timed out"},
		{"No route to host", "network unreachable"},
		{"Network is unreachable", "network unreachable"},
		{"Host key verification failed", "host key verification failed"},
		{"Permission denied", "authentication refused"},
		{"Too many authentication failures", "authentication refused"},
		{"Timeout, server", "server stopped responding to keepalives"},
		// sshd closes before its banner, with no other client diagnostic,
		// when MaxStartups or (OpenSSH 9.8+) PerSourcePenalties refuses this
		// source. A closed established session reads "Connection to ...".
		{"kex_exchange_identification", serverClosedBeforeAuthentication},
		{"Connection closed by", serverClosedBeforeAuthentication},
		{"Connection reset by", serverClosedBeforeAuthentication},
	}
	for _, candidate := range phases {
		if strings.Contains(text, candidate.marker) {
			return candidate.phase
		}
	}
	return ""
}

func prepareRemoteRecovery(value *browserConnect) bool {
	key := os.Getenv("WEBMUX_RECOVERY_KEY")
	if key == "" {
		return false
	}
	args, err := recoverySSHArgs(value.Request, value.ControlPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[WebMux] SSH recovery setup:", err)
		return false
	}
	if value.KeyPath != "" {
		args = append([]string{"-i", value.KeyPath}, args...)
	}
	if value.ControlPath != "" && os.Getenv("WEBMUX_COORDINATION_FILE") != "" {
		// The capability probe establishes this backend's private master before
		// installing its stream-local forward. Subsequent terminal/recovery
		// channels reuse that authenticated connection. Normal shells still
		// fall back when the platform or host does not support multiplexing.
		n := len(args) - 3
		args = append(append(append([]string{}, args[:n]...), "-o", "ControlMaster=auto", "-o", "ControlPersist=60"), args[n:]...)
	}
	probeArgs := append([]string(nil), args...)
	probeArgs = recoveryBootstrapTrust(value.Args, probeArgs)
	probeArgs[len(probeArgs)-1] = remoteHelperCommand("--recovery-capabilities")
	if err := probeRemoteRecovery(probeArgs); err != nil {
		fmt.Fprintln(os.Stderr, "[WebMux] SSH recovery capability check:", err)
		return false
	}
	coordinationConfigured, coordinationError := prepareRemoteCoordination(value, args)
	if coordinationError != nil {
		fmt.Fprintln(os.Stderr, "[WebMux] Session coordination is unavailable on this host:", coordinationError)
	}
	seed, err := recoveryLaunchEvidence()
	if err != nil {
		fmt.Fprintln(os.Stderr, "[WebMux] SSH recovery setup:", err)
		return false
	}
	recording := false
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	response := remoteRecoveryRPC(ctx, args, recovery.RPCRequest{Protocol: 1, SessionID: value.Request.SessionID, Key: key, Operation: "ensure", Recording: &recording, Seed: seed, BrowserControl: value.Request.Transport == "mosh"})
	cancel()
	if response.Error != "" {
		fmt.Fprintln(os.Stderr, "[WebMux] Work recovery is unavailable on this host:", response.Error)
		return false
	}
	for _, event := range response.Events {
		if event.Kind == "provider" && recovery.Verify(event, key) {
			if packet, err := recovery.SignedPacket(event, key); err == nil {
				fmt.Fprint(os.Stdout, packet)
			}
		}
	}
	if os.Getenv("WEBMUX_COORDINATION_FILE") != "" {
		event := recovery.Event{Kind: "coordination"}
		if coordinationConfigured {
			event.Coordination = "ssh-stream-local-configured"
		}
		observe, finish := context.WithTimeout(context.Background(), 3*time.Second)
		observed := remoteRecoveryRPC(observe, args, recovery.RPCRequest{Protocol: 1, SessionID: value.Request.SessionID, Key: key, Operation: "coordination-observe"})
		finish()
		if observed.Error == "" {
			event.Cwd, event.Platform = observed.CoordinationDirectory, observed.CoordinationPlatform
		}
		if packet, err := recovery.SignedPacket(event, key); err == nil {
			fmt.Fprint(os.Stdout, packet)
		}
	}
	if value.Request.Transport == "mosh" {
		value.Args = append(value.Args, "sh", "-c", remoteHelperScript("--session-attach", value.Request.SessionID))
	} else {
		value.Args = append(value.Args, remoteHelperCommand("--session-attach", value.Request.SessionID))
	}
	return true
}

// Match the original SSH connection's explicitly selected first-use policy.
// Fixed background RPCs retain StrictHostKeyChecking=yes; changed keys remain
// refused. A bootstrap must not impose a second, different enrollment flow.
func recoveryBootstrapTrust(original, probe []string) []string {
	selected := false
	for _, arg := range original {
		if arg == "StrictHostKeyChecking=accept-new" {
			selected = true
		}
	}
	out := append([]string(nil), probe...)
	if selected {
		for i, arg := range out {
			if arg == "StrictHostKeyChecking=yes" {
				out[i] = "StrictHostKeyChecking=accept-new"
			}
		}
	}
	return out
}

// SessionShell creates or reattaches a stable provider, then replaces itself
// with the client. The provider's scoped shell owns recovery.
func SessionShell() error {
	if os.Getenv("WEBMUX_RECOVERY_SEED_UNAVAILABLE") == "1" {
		fmt.Fprintln(os.Stderr, "[WebMux] Saved recovery evidence is too large to send. Retained logs remain available in Recover work.")
	}
	id, key := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY")
	seed, err := recoveryLaunchEvidence()
	if err != nil {
		return err
	}
	if err := recovery.InitializeHostEvidence(id, key, false, seed); err != nil {
		return err
	}
	provider, err := recovery.EnsureProvider(context.Background(), id, key)
	if err != nil {
		return err
	}
	shell := filepath.Base(os.Getenv("SHELL"))
	if !provider.Survived && provider.Mode == "ready" && (shell == "bash" || shell == "zsh") {
		provider.Mode = "starting-shell"
	}
	if packet, err := recovery.SignedPacket(provider, key); err == nil {
		fmt.Fprint(os.Stdout, packet)
	}
	return AttachSession(id)
}

func AttachSession(id string) error {
	if !regexp.MustCompile(`^[a-f0-9-]{36}$`).MatchString(id) {
		return errors.New("invalid provider session identity")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return errors.New("tmux is unavailable on the execution host")
	}
	var env []string
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		if name != "TMUX" && name != "TMUX_PANE" {
			env = append(env, item)
		}
	}
	target := "webmux-" + id
	args := []string{tmux, "attach-session", "-t", target, ";", "set-option", "-t", target, "mouse", "on"}
	return browseropen.Execute(tmux, args, env)
}

func recoverySSHArgs(request LaunchRequest, controlPath string) ([]string, error) {
	if request.Transport != "ssh" && request.Transport != "mosh" && request.Transport != "" {
		return nil, errors.New("this transport's lifecycle provider owns recovery")
	}
	if err := ValidateSSHAddress(request.Hostname, request.Username, request.Port); err != nil {
		if request.Port != 0 && (request.Port < 1 || request.Port > 65535) {
			return nil, errors.New("invalid execution-host SSH port")
		}
		return nil, errors.New("invalid execution-host identity")
	}
	port := request.Port
	if port == 0 {
		port = 22
	}
	args := []string{"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2", "-p", strconv.Itoa(port)}
	if controlPath != "" {
		args = append(args, "-o", "ControlPath="+controlPath)
	}
	if request.Username != "" {
		args = append(args, "-l", request.Username)
	}
	return append(args, "--", request.Hostname, remoteHelperCommand("--recovery-rpc")), nil
}
