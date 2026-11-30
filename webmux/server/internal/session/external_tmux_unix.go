//go:build !windows

package session

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type externalOutput struct{ data bytes.Buffer }

func (b *externalOutput) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 32768 {
		return 0, errors.New("external observation exceeds bound")
	}
	return b.data.Write(p)
}

func externalQuery(ctx context.Context, argv []string, cwd string, args ...string) (string, error) {
	i := externalCommandIndex(argv)
	command := exec.CommandContext(ctx, argv[0], append(append([]string{}, argv[1:i]...), args...)...)
	command.Dir = cwd
	var output externalOutput
	command.Stdout = &output
	// Native diagnostics can contain paths/configuration. Keep them out of HTTP
	// errors and never interpret terminal output as authority.
	if err := command.Run(); err != nil {
		return "", ErrExternalTmuxReview
	}
	return strings.TrimSuffix(output.data.String(), "\n"), nil
}

func inspectExternalTmux(ctx context.Context, s Session) (externalTmuxSnapshot, error) {
	argv, ok := externalTmuxAttachArgv(s.ExecArgv)
	if !ok {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	cwd := s.ExecCwd
	if cwd == "" {
		var err error
		cwd, err = os.UserHomeDir()
		if err != nil {
			return externalTmuxSnapshot{}, ErrExternalTmuxReview
		}
	}
	if binding := s.ExternalTmux; binding != nil && (binding.Version == 1 || binding.Version == externalTmuxBindingVersion) && binding.Route == externalRoute(s) {
		if filepath.IsAbs(binding.Socket) && !strings.ContainsAny(binding.Socket, "\x00\r\n") {
			argv = externalServerArgv(argv, binding.Socket)
		}
		if binding.Executable != "" {
			argv[0] = binding.Executable
		}
	}
	executable, err := externalTmuxExecutable(argv[0], cwd)
	if err != nil {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	argv[0] = executable
	var target string
	for i := externalCommandIndex(argv) + 1; i < len(argv); i++ {
		if argv[i] == "-t" {
			target = argv[i+1]
			break
		}
	}
	text, err := externalQuery(ctx, argv, cwd, "list-panes", "-s", "-t", target, "-F", externalTmuxFormat)
	if err != nil {
		return externalTmuxSnapshot{}, err
	}
	identities := strings.Split(text, "\n")
	for _, identity := range identities {
		if identity != identities[0] || !externalTmuxIdentity.MatchString(identity) {
			return externalTmuxSnapshot{}, ErrExternalTmuxReview
		}
	}
	socket, err := externalQuery(ctx, argv, cwd, "display-message", "-p", "#{socket_path}")
	if err != nil {
		return externalTmuxSnapshot{}, err
	}
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	scope, err := externalTmuxScope(ctx)
	if err != nil {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	return externalTmuxSnapshot{Identity: identities[0], Socket: socket, Scope: scope, Executable: executable}, nil
}

// Resolve relative launch paths in the recorded working directory, and reject
// script shims before querying them. The candidate must be the native child whose
// PID the server observes; a launcher that spawns another client cannot attest it.
func externalTmuxExecutable(file, cwd string) (string, error) {
	var err error
	if strings.ContainsRune(file, filepath.Separator) {
		if !filepath.IsAbs(file) {
			if cwd == "" {
				cwd, err = os.Getwd()
				if err != nil {
					return "", err
				}
			}
			file = filepath.Join(cwd, file)
		}
	} else {
		file, err = exec.LookPath(file)
		if err != nil {
			return "", err
		}
	}
	file, err = filepath.Abs(file)
	if err != nil {
		return "", err
	}
	file, err = filepath.EvalSymlinks(file)
	if err != nil {
		return "", err
	}
	fd, err := syscall.Open(file, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	f := os.NewFile(uintptr(fd), "external-native-image")
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return "", ErrExternalTmuxReview
	}
	var magic [4]byte
	if _, err = io.ReadFull(f, magic[:]); err != nil {
		return "", err
	}
	switch binary.BigEndian.Uint32(magic[:]) {
	case 0x7f454c46, 0xfeedface, 0xcefaedfe, 0xfeedfacf, 0xcffaedfe, 0xcafebabe, 0xbebafeca, 0xcafebabf, 0xbfbafeca:
		return file, nil
	}
	return "", ErrExternalTmuxReview
}

func awaitExternalTmux(ctx context.Context, s Session, expected externalTmuxSnapshot, p process) error {
	child, ok := p.(interface{ PID() int })
	if !ok || child.PID() <= 0 {
		return ErrExternalTmuxReview
	}
	pid := strconv.Itoa(child.PID())
	var exited <-chan struct{}
	if source, ok := p.(interface{ Done() <-chan struct{} }); ok {
		exited = source.Done()
	}
	// Always address the resolved socket, including when the saved command used
	// a default server or -L. The final server-side format comparison guards the
	// attach itself, rather than trusting a prior pathname observation.
	argv := []string{expected.Executable, "-N", "-S", expected.Socket, "attach-session", "-t", strings.Split(expected.Identity, "|")[2]}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-exited:
			return ErrExternalTmuxReview
		default:
		}
		text, err := externalQuery(ctx, argv, s.ExecCwd, "list-clients", "-t", strings.Split(expected.Identity, "|")[2], "-F", externalTmuxFormat+"|#{client_pid}")
		if err != nil {
			return ErrExternalTmuxReview
		}
		for _, line := range strings.Split(text, "\n") {
			if line == expected.Identity+"|"+pid {
				live, err := inspectExternalTmux(ctx, s)
				if err == nil && live == expected {
					return nil
				}
				return ErrExternalTmuxReview
			}
		}
		select {
		case <-exited:
			return ErrExternalTmuxReview
		case <-ctx.Done():
			return ErrExternalTmuxReview
		case <-ticker.C:
		}
	}
}
