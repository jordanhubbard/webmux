// Package terminal owns native terminal processes independently of HTTP viewers.
package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

// Command contains only launch-time state. Callers must not persist Env: it may
// contain an SSH password. Args excludes the executable name.
type Command struct {
	Path       string
	Args       []string
	Dir        string
	Env        []string
	Cols, Rows int
	// InputAfterOutput holds early input until the provider has configured its
	// PTY and emitted terminal output. Silent commands must leave this false.
	InputAfterOutput bool
	// ShellCommand is a raw cmd.exe command on Windows. It is unused on Unix,
	// where shell commands are passed as a single -c argument.
	ShellCommand string
}

type Exit struct {
	Code int
	Err  error
	// ClientOnly means the code describes an attaching client and cannot
	// establish the shell's status.
	ClientOnly bool
}

type nativeProcess interface {
	io.ReadWriteCloser
	resize(int, int) error
	wait() Exit
	kill() error
}

// Process supports one output reader, serialized input writers, concurrent
// resize and idempotent Close. Always drain Read concurrently with Wait; ConPTY
// emits a final display frame during shutdown. Close cancels blocked I/O and
// discards remaining output; Wait alone preserves output for the reader.
type Process struct {
	controlPath      string
	controlClose     func() // Closes only this session's private SSH master.
	recovery         func(context.Context, recovery.RPCRequest) recovery.RPCResponse
	browserLocal     bool
	inputAfterOutput bool
	exitIsClient     bool
	native           nativeProcess
	done             chan struct{}
	exit             Exit
	writeMu          sync.Mutex
	controlMu        sync.Mutex
	closed           bool
	closeOnce        sync.Once
	closeErr         error
}

// PID identifies only this directly launched native child, never its provider.
func (p *Process) PID() int {
	if source, ok := p.native.(interface{ PID() int }); ok {
		return source.PID()
	}
	return 0
}

func (p *Process) SSHControlPath() string { return p.controlPath }

func (p *Process) InputAfterOutput() bool { return p.inputAfterOutput }

func (p *Process) RecoveryRPC(ctx context.Context, request recovery.RPCRequest) recovery.RPCResponse {
	if p.recovery == nil {
		return recovery.RPCResponse{Protocol: 1, Error: "This session's lifecycle provider owns recovery"}
	}
	return p.recovery(ctx, request)
}

// ValidateDimensions checks the dimensions accepted by local terminal providers.
func ValidateDimensions(cols, rows int) error {
	if cols < 1 || cols > 500 || rows < 1 || rows > 200 {
		return errors.New("terminal size must be 1-500 columns and 1-200 rows")
	}
	return nil
}

func Start(command Command) (*Process, error) {
	defer traceSlowOperation("start")()
	if err := ValidateDimensions(command.Cols, command.Rows); err != nil {
		return nil, err
	}
	if command.Path == "" || strings.ContainsRune(command.Path, 0) || strings.ContainsRune(command.Dir, 0) || strings.ContainsRune(command.ShellCommand, 0) {
		return nil, errors.New("invalid terminal command")
	}
	for _, value := range append(append([]string{}, command.Args...), command.Env...) {
		if strings.ContainsRune(value, 0) {
			return nil, errors.New("invalid terminal argument or environment")
		}
	}
	native, err := startNative(command)
	if err != nil {
		return nil, err
	}
	process := newProcess(native)
	process.inputAfterOutput = command.InputAfterOutput
	return process, nil
}

func newProcess(native nativeProcess) *Process {
	p := &Process{native: native, done: make(chan struct{})}
	go func() { p.exit = native.wait(); close(p.done) }()
	return p
}

func (p *Process) Read(data []byte) (int, error) { return p.native.Read(data) }
func (p *Process) Write(data []byte) (int, error) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return p.native.Write(data)
}
func (p *Process) Resize(cols, rows int) error {
	if err := ValidateDimensions(cols, rows); err != nil {
		return err
	}
	p.controlMu.Lock()
	closed := p.closed
	p.controlMu.Unlock()
	if closed {
		return os.ErrClosed
	}
	return p.native.resize(cols, rows)
}
func (p *Process) Wait() Exit {
	<-p.done
	exit := p.exit
	exit.ClientOnly = p.exitIsClient
	return exit
}

func (p *Process) Done() <-chan struct{} { return p.done }
func (p *Process) Close() error {
	defer traceSlowOperation("close")()
	p.closeOnce.Do(func() {
		p.controlMu.Lock()
		p.closed = true
		p.controlMu.Unlock()
		err := p.native.kill()
		if errors.Is(err, os.ErrProcessDone) {
			err = nil
		}
		p.closeErr = errors.Join(err, p.native.Close())
		if p.controlClose != nil {
			p.controlClose()
		}
	})
	return p.closeErr
}

// Opt-in diagnostics let browser-test timeouts retain server-side evidence
// without exposing launch arguments or environment values.
func traceSlowOperation(operation string) func() {
	if os.Getenv("WEBMUX_DEBUG_TERMINAL") != "1" {
		return func() {}
	}
	timer := time.AfterFunc(5*time.Second, func() {
		stacks := make([]byte, 1<<20)
		n := runtime.Stack(stacks, true)
		fmt.Fprintf(os.Stderr, "WebMux terminal %s stalled:\n%s\n", operation, stacks[:n])
	})
	return func() { timer.Stop() }
}

func (p *Process) BrowserOnServer() bool { return p.browserLocal }

// SnapshotProfile forwards only immutable native-owner handshake metadata.
func (p *Process) SnapshotProfile() (string, string) {
	if source, ok := p.native.(interface{ SnapshotProfile() (string, string) }); ok {
		return source.SnapshotProfile()
	}
	return "", ""
}
