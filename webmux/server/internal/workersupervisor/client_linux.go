//go:build linux

package workersupervisor

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

type Client struct {
	ticket    Ticket
	token     string
	transport *http.Transport
	http      *http.Client
}

// Prepare is idempotent for one private launch directory and exact executable
// specification. It launches nothing. A different specification cannot overwrite
// an existing launch; callers retain the original ticket across lost responses.
func Prepare(directory string, spec executiondomain.Spec, executable string) (Ticket, error) {
	return prepare(directory, spec, executable, false, "")
}

// PrepareNative additionally provisions a distinct supervisor-owned input socket.
// Only the fixed official app-server launch form qualifies. The private short
// socket directory is retained in the launch record across request replay.
func PrepareNative(directory string, spec executiondomain.Spec, executable string) (Ticket, error) {
	if nativeTarget(spec) == "" {
		return Ticket{}, ErrInvalid
	}
	return prepare(directory, spec, executable, true, "")
}

// PrepareNativeReview gives the caller a private discard capability for an
// idle review. Only its digest is retained in the launch record.
func PrepareNativeReview(directory string, spec executiondomain.Spec, executable, discardKey string) (Ticket, error) {
	if nativeTarget(spec) == "" || !hexadecimal(discardKey, 16) {
		return Ticket{}, ErrInvalid
	}
	digest := sha256.Sum256([]byte(discardKey))
	return prepare(directory, spec, executable, true, hex.EncodeToString(digest[:]))
}

func prepare(directory string, spec executiondomain.Spec, executable string, nativeInput bool, reviewDiscardSHA string) (Ticket, error) {
	if privateDirectory(directory) != nil || len(spec.Command) == 0 || len(spec.Command) > 128 || !filepath.IsAbs(spec.Command[0]) || !filepath.IsAbs(spec.Dir) || filepath.Clean(spec.Dir) != spec.Dir || !hexadecimal(executable, 32) {
		return Ticket{}, ErrInvalid
	}
	for _, arg := range spec.Command {
		if len(arg) > 32<<10 || strings.ContainsRune(arg, '\x00') {
			return Ticket{}, ErrInvalid
		}
	}
	for key, value := range spec.Environment {
		if !validEnvironmentKey(key) || strings.ContainsRune(value, '\x00') {
			return Ticket{}, ErrInvalid
		}
	}
	encoded, err := json.Marshal(spec)
	if err != nil || len(encoded) > 64<<10 {
		return Ticket{}, ErrInvalid
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Ticket{}, err
	}
	defer root.Close()
	var previous launch
	if err = readPrivate(root, "launch.json", &previous); err == nil {
		if previous.Contract != Contract || !hexadecimal(previous.ID, 16) || !hexadecimal(previous.Token, 32) || previous.SHA256 != executable || previous.ReviewDiscardSHA != reviewDiscardSHA || (previous.InputSocket != "") != nativeInput || !reflect.DeepEqual(previous.Spec, spec) {
			return Ticket{}, ErrRetained
		}
		return Ticket{ID: previous.ID, Directory: directory}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Ticket{}, ErrRetained
	}
	if err = os.Mkdir(filepath.Join(directory, "capsules"), 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return Ticket{}, err
	}
	if privateDirectory(filepath.Join(directory, "capsules")) != nil {
		return Ticket{}, ErrInvalid
	}
	var id [16]byte
	var token [32]byte
	if _, err = rand.Read(id[:]); err != nil {
		return Ticket{}, err
	}
	if _, err = rand.Read(token[:]); err != nil {
		return Ticket{}, err
	}
	inputSocket := ""
	if nativeInput {
		// Only a private local socket lives here, not native config, credentials,
		// history or work. A short path is required by sockaddr_un and official CLI.
		dir, err := os.MkdirTemp("", "webmux-input-")
		if err != nil {
			return Ticket{}, err
		}
		canonical, err := filepath.EvalSymlinks(dir)
		if err != nil {
			_ = os.Remove(dir)
			return Ticket{}, err
		}
		inputSocket = filepath.Join(canonical, "native.sock")
		if !validInputSocket(inputSocket) {
			_ = os.Remove(dir)
			return Ticket{}, ErrInvalid
		}
	}
	config := launch{InputSocket: inputSocket, Contract: Contract, ID: hex.EncodeToString(id[:]), Token: hex.EncodeToString(token[:]), SHA256: executable, Spec: spec, ReviewDiscardSHA: reviewDiscardSHA}
	raw, err := json.Marshal(config)
	if err != nil {
		return Ticket{}, err
	}
	ticket := Ticket{ID: config.ID, Directory: directory}
	if err = exclusive(directory, "launch.json", raw); err != nil {
		if inputSocket != "" {
			_ = os.Remove(filepath.Dir(inputSocket))
		}
		return ticket, ErrRetained
	}
	return ticket, nil
}

func Open(ticket Ticket) (*Client, error) {
	if !hexadecimal(ticket.ID, 16) || privateDirectory(ticket.Directory) != nil {
		return nil, ErrInvalid
	}
	root, err := os.OpenRoot(ticket.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var config launch
	if readPrivate(root, "launch.json", &config) != nil || config.Contract != Contract || config.ID != ticket.ID || !hexadecimal(config.Token, 32) {
		return nil, ErrInvalid
	}
	transport := &http.Transport{Proxy: nil, MaxIdleConns: 1, MaxConnsPerHost: 1, DisableCompression: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", address(ticket.ID))
		if err != nil {
			return nil, err
		}
		if !sameUID(conn) {
			conn.Close()
			return nil, ErrInvalid
		}
		return conn, nil
	}}
	return &Client{ticket: ticket, token: config.Token, transport: transport, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 16 * time.Second}}, nil
}

func (c *Client) Close() error { c.transport.CloseIdleConnections(); return nil }

// DiscardNativeReview stops only a worker started with the caller's review
// capability. The caller must still own the unpublished recovery attempt.
func DiscardNativeReview(ctx context.Context, ticket Ticket, key string) error {
	c, err := Open(ticket)
	if err != nil {
		return err
	}
	defer c.Close()
	state, err := c.call(ctx, "POST", "/v1/discard-review", reviewDiscardRequest{Key: key})
	if err != nil || state.Phase != "review-discarded" || state.Receipt == nil || state.Receipt.Source != state.Domain || state.Receipt.VerifiedAt.IsZero() {
		return ErrRetained
	}
	return nil
}

func (c *Client) call(ctx context.Context, method, path string, in any) (State, error) {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return State{}, err
		}
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://local-supervisor"+path, body)
	if err != nil {
		return State{}, err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	response, err := c.http.Do(request)
	if err != nil {
		return State{}, ErrRetained
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return State{}, ErrRetained
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, (128<<10)+1))
	if err != nil || len(raw) > 128<<10 {
		return State{}, ErrRetained
	}
	var state State
	if decode(raw, &state) != nil || state.Contract != Contract || state.ID != c.ticket.ID {
		return State{}, ErrRetained
	}
	if state.Phase == "stopped" && !state.stopped(c.ticket) {
		return State{}, ErrRetained
	}
	return state, nil
}

// State can read a durable *verified stop receipt* after the helper retires.
// Other stale state files never prove live ownership, freezing or termination.
func (c *Client) State(ctx context.Context) (State, error) {
	state, err := c.call(ctx, "GET", "/v1/state", nil)
	if err == nil {
		return state, nil
	}
	root, readErr := os.OpenRoot(c.ticket.Directory)
	if readErr != nil {
		return State{}, ErrRetained
	}
	defer root.Close()
	if readPrivate(root, "state.json", &state) != nil || !state.stopped(c.ticket) || syncDirectory(c.ticket.Directory) != nil {
		return State{}, ErrRetained
	}
	return state, nil
}

// VerifyWorkerExit requires a response from the original supervisor. Unlike a
// previous-boot check, disk records alone cannot establish same-boot loss.
func VerifyWorkerExit(ctx context.Context, ticket Ticket, spec executiondomain.Spec, binary string, domain executiondomain.Identity) (WorkerExit, error) {
	retained, err := Lookup(ticket.Directory, spec, binary)
	if err != nil || retained != ticket {
		return WorkerExit{}, ErrRetained
	}
	c, err := Open(ticket)
	if err != nil {
		return WorkerExit{}, err
	}
	defer c.Close()
	state, err := c.call(ctx, "GET", "/v1/worker-exited", nil)
	if err != nil || state.Domain != domain || state.Phase != "running" || state.Binding != nil || state.InputFenced || state.Receipt != nil {
		return WorkerExit{}, ErrRetained
	}
	return WorkerExit{ticket: ticket, domain: domain}, nil
}

// FenceInput drains acknowledged external RPCs before a native pause. It never
// changes the worker goal or treats client disappearance as a successful drain.
func (c *Client) FenceInput(ctx context.Context, binding Binding) (State, error) {
	if !binding.valid() {
		return State{}, ErrInvalid
	}
	return c.call(ctx, "POST", "/v1/fence-input", request{Binding: binding})
}

// InputSocket returns only a live unfenced supervisor-owned viewer endpoint.
// It never falls back to exposing the real controller socket.
func (c *Client) InputSocket(ctx context.Context) (string, error) {
	v, err := c.ViewerLaunch(ctx)
	return v.Socket, err
}

func (c *Client) ViewerLaunch(ctx context.Context) (ViewerLaunch, error) {
	var empty ViewerLaunch
	state, err := c.State(ctx)
	if err != nil || state.Phase != "running" || !state.InputProxy || state.InputFenced {
		return empty, ErrRetained
	}
	root, err := os.OpenRoot(c.ticket.Directory)
	if err != nil {
		return empty, err
	}
	defer root.Close()
	var config launch
	if readPrivate(root, "launch.json", &config) != nil || config.ID != c.ticket.ID || !validInputSocket(config.InputSocket) || nativeTarget(config.Spec) == "" || len(config.Spec.Environment) != 2 {
		return empty, ErrRetained
	}
	home, nativeHome := config.Spec.Environment["HOME"], config.Spec.Environment["CODEX_HOME"]
	for _, p := range []string{home, nativeHome, config.Spec.Dir} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			return empty, ErrRetained
		}
	}
	return ViewerLaunch{Binary: config.Spec.Command[0], BinarySHA256: config.SHA256, AccountHome: home, NativeHome: nativeHome, Directory: config.Spec.Dir, Socket: config.InputSocket, Domain: state.Domain}, nil
}

func (c *Client) Freeze(ctx context.Context, binding Binding) (State, error) {
	if !binding.valid() {
		return State{}, ErrInvalid
	}
	return c.call(ctx, "POST", "/v1/freeze", request{Binding: binding})
}

func (c *Client) Seal(ctx context.Context, binding Binding, checkpoint, accounting string) (State, error) {
	if !binding.valid() || !hexadecimal(checkpoint, 32) || !hexadecimal(accounting, 32) {
		return State{}, ErrInvalid
	}
	return c.call(ctx, "POST", "/v1/seal", request{Binding: binding, Checkpoint: checkpoint, Accounting: accounting})
}

// Stop sends one command. On a lost response, its caller reconciles State; it
// does not relaunch the helper or resend a native stop. The helper independently
// finishes a committed operation even if this client's connection disappears.
func (c *Client) Stop(ctx context.Context, binding Binding, checkpoint, accounting string) (State, error) {
	if !binding.valid() || !hexadecimal(checkpoint, 32) || !hexadecimal(accounting, 32) {
		return State{}, ErrInvalid
	}
	return c.call(ctx, "POST", "/v1/stop", request{Binding: binding, Checkpoint: checkpoint, Accounting: accounting})
}

func Start(ctx context.Context, ticket Ticket) (*Client, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return start(ctx, ticket, executable, []string{Helper}, nil)
}

func start(ctx context.Context, ticket Ticket, executable string, prefix []string, environment map[string]string) (*Client, error) {
	client, err := Open(ticket)
	if err != nil {
		return nil, err
	}
	if err = exclusive(ticket.Directory, "launch-requested", []byte(ticket.ID)); err == nil {
		args := []string{"--user", "--quiet", "--unit=webmux-supervisor-" + ticket.ID + ".service", "--property=Type=exec", "--property=RemainAfterExit=no", "--property=KillMode=control-group", "--property=Restart=no", "--property=TimeoutStopSec=15s", "--working-directory=" + ticket.Directory}
		env := os.Environ()
		keys := []string{}
		for key, value := range environment {
			if !validEnvironmentKey(key) || strings.ContainsRune(value, '\x00') {
				client.Close()
				return nil, ErrInvalid
			}
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			args = append(args, "--setenv="+key)
			filtered := env[:0]
			for _, value := range env {
				if !strings.HasPrefix(value, key+"=") {
					filtered = append(filtered, value)
				}
			}
			env = append(filtered, key+"="+environment[key])
		}
		args = append(args, "--", executable)
		args = append(args, prefix...)
		args = append(args, ticket.Directory)
		command := exec.CommandContext(ctx, "systemd-run", args...)
		command.Env = env
		if command.Run() != nil {
			client.Close()
			return nil, ErrRetained
		}
	} else if !errors.Is(err, os.ErrExist) {
		client.Close()
		return nil, ErrRetained
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		state, err := client.State(ctx)
		if err == nil {
			if state.Phase == "running" {
				return client, nil
			}
			if state.Phase != "launch-pending" {
				return client, ErrRetained
			}
		}
		select {
		case <-ctx.Done():
			client.Close()
			return nil, ErrRetained
		case <-tick.C:
		}
	}
}

func validEnvironmentKey(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// Lookup verifies a previously retained launch without creating a ticket or
// launching/adopting execution. Recovery cannot substitute a fresh directory.
func Lookup(directory string, spec executiondomain.Spec, executable string) (Ticket, error) {
	if privateDirectory(directory) != nil || !hexadecimal(executable, 32) {
		return Ticket{}, ErrInvalid
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Ticket{}, err
	}
	defer root.Close()
	retained, err := readRetainedLaunch(root, spec, executable)
	if err != nil {
		return Ticket{}, err
	}
	return Ticket{ID: retained.ID, Directory: directory}, nil
}

func readRetainedLaunch(root *os.Root, spec executiondomain.Spec, executable string) (launch, error) {
	var retained launch
	if readPrivate(root, "launch.json", &retained) != nil || retained.Contract != Contract || !hexadecimal(retained.ID, 16) || !hexadecimal(retained.Token, 32) || retained.SHA256 != executable || !reflect.DeepEqual(retained.Spec, spec) {
		return launch{}, ErrRetained
	}
	return retained, nil
}

// PreviousBoot verifies the retained exact launch and supervisor identity. A
// missing socket, process, or transient unit is not evidence of a previous boot.
// Handoff sources keep their original execution fence.
func PreviousBoot(ticket Ticket, spec executiondomain.Spec, binary string, domain executiondomain.Identity) error {
	retained, err := Lookup(ticket.Directory, spec, binary)
	if err != nil || retained != ticket {
		return ErrRetained
	}
	root, err := os.OpenRoot(ticket.Directory)
	if err != nil {
		return err
	}
	defer root.Close()
	var state State
	if err := readPrivate(root, "state.json", &state); err != nil ||
		state.Contract != Contract || state.ID != ticket.ID || state.Domain != domain ||
		state.Phase != "running" || state.Binding != nil || state.Receipt != nil || state.InputFenced {
		return ErrRetained
	}
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	boot := strings.ReplaceAll(strings.TrimSpace(string(raw)), "-", "")
	if err != nil || len(domain.Boot) != 36 || !hexadecimal(strings.ReplaceAll(domain.Boot, "-", ""), 16) ||
		!hexadecimal(boot, 16) || strings.TrimSpace(string(raw)) == domain.Boot {
		return ErrRetained
	}
	return nil
}
