package session

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
)

var ErrExternalTmuxReview = errors.New("the external destination is unverified or changed; review the current tmux session before attaching")

const externalTmuxBindingVersion = 2

// ExternalTmuxBinding is written only after an owner-reviewed native attachment.
// A socket/name or a retired manager record cannot create this evidence.
type ExternalTmuxBinding struct {
	Version    int    `yaml:"version"`
	Selection  string `yaml:"selection"`
	Route      string `yaml:"route"`
	Socket     string `yaml:"socket"`
	Executable string `yaml:"executable"`
}

type ExternalTmuxPreview struct {
	Selection string `json:"selection"`
	Server    string `json:"server"`
	Session   string `json:"session"`
	Target    string `json:"target"`
	Status    string `json:"status"`
}

type externalTmuxSnapshot struct{ Identity, Socket, Scope, Executable string }

const externalTmuxFormat = "#{pid}|#{start_time}|#{session_id}|#{session_created}"

var externalTmuxIdentity = regexp.MustCompile(`^[1-9][0-9]*\|[0-9]+\|\$[0-9]+\|[0-9]+$`)

func externalRoute(s Session) string {
	data, _ := json.Marshal([]any{s.Owner, s.ID, s.Transport, s.HostID, s.Hostname, s.Port, s.Username, s.KeyID, s.ExecCommand, s.ExecArgv, s.ExecCwd, s.SavedFields})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func externalSelection(s Session, native externalTmuxSnapshot) string {
	data, _ := json.Marshal([]any{externalRoute(s), native})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (b *Broker) inspectExternal(ctx context.Context, s Session) (externalTmuxSnapshot, error) {
	if !s.reviewableSavedFields() || s.Transport != "exec" || s.KeyID != "" || s.Agent() || !ExternalTmuxAttach(s.ExecArgv) {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	// Version 1 may be inspected for an explicit re-review, but cannot authorize
	// automatic attachment after the saved identity representation changes.
	if s.ExternalTmux != nil && s.ExternalTmux.Version != 1 && s.ExternalTmux.Version != externalTmuxBindingVersion {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	probe := b.externalProbe
	if probe == nil {
		probe = inspectExternalTmux
	}
	v, err := probe(ctx, s)
	if err != nil || len(v.Identity) > 128 || !externalTmuxIdentity.MatchString(v.Identity) || v.Scope == "" || !filepath.IsAbs(v.Socket) || len(v.Socket) > 4096 || !utf8.ValidString(v.Socket) || strings.ContainsFunc(v.Socket, unicode.IsControl) {
		return externalTmuxSnapshot{}, ErrExternalTmuxReview
	}
	return v, nil
}

func (b *Broker) ExternalTmuxPreview(ctx context.Context, owner, id string) (ExternalTmuxPreview, error) {
	b.mu.Lock()
	e, err := b.ownedLocked(owner, id)
	if b.closed {
		b.mu.Unlock()
		return ExternalTmuxPreview{}, ErrClosed
	}
	if err != nil {
		b.mu.Unlock()
		return ExternalTmuxPreview{}, err
	}
	s := e.value.clone()
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	native, err := b.inspectExternal(ctx, s)
	if err != nil {
		return ExternalTmuxPreview{}, err
	}
	selection := externalSelection(s, native)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ExternalTmuxPreview{}, ErrClosed
	}
	if b.entries[id] != e || externalSelection(e.value, native) != selection {
		return ExternalTmuxPreview{}, ErrRecoveryConflict
	}
	status := "unverified"
	if e.value.ExternalTmux != nil {
		status = "changed"
		if e.value.ExternalTmux.Version == externalTmuxBindingVersion && e.value.ExternalTmux.Selection == selection {
			status = "approved"
		}
	}
	argv, _ := externalTmuxAttachArgv(s.ExecArgv)
	target := ""
	for i := externalCommandIndex(argv) + 1; i < len(argv); i++ {
		if argv[i] == "-t" {
			target = strings.TrimPrefix(argv[i+1], "=")
			break
		}
	}
	return ExternalTmuxPreview{Selection: selection, Server: native.Socket, Session: strings.Split(native.Identity, "|")[2], Target: target, Status: status}, nil
}

// Called with mu held; every potentially blocking native operation releases it.
// The old viewer stays published until the new client passes the native guard
// and its own PID is observed attached to that exact server/session incarnation.
func (b *Broker) startExternalTmuxLocked(e *entry, password, reviewed string) error {
	if password != "" {
		return ErrExternalTmuxReview
	}
	if e.launchDone != nil {
		return ErrRecoveryConflict
	}
	s := e.value.clone()
	old, generation := e.run, e.generation
	done := make(chan struct{})
	e.launchDone = done
	b.workers.Add(1)
	defer func() { e.launchDone = nil; close(done); b.workers.Done() }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.mu.Unlock()
	native, err := b.inspectExternal(ctx, s)
	selection := externalSelection(s, native)
	if err == nil {
		b.mu.Lock()
		if b.closed {
			err = ErrClosed
		} else if b.entries[s.ID] != e || e.run != old || e.generation != generation || externalSelection(e.value, native) != selection {
			err = ErrRecoveryConflict
		}
		b.mu.Unlock()
	}
	if err == nil {
		if reviewed != "" {
			if reviewed != selection {
				err = ErrExternalTmuxReview
			}
		} else if s.ExternalTmux == nil || s.ExternalTmux.Version != externalTmuxBindingVersion || s.ExternalTmux.Selection != selection {
			err = ErrExternalTmuxReview
		}
	}
	var p process
	request := s.launchRequest()
	if err == nil {
		request.ExecArgv, err = guardedExternalTmuxArgv(s.ExecArgv, native)
	}
	if err == nil {
		// These are viewers, not a new coordination/provider launch. No command
		// or native turn is replayed and no removed manager is consulted.
		p, err = b.launch(request, password)
	}
	if err == nil {
		wait := b.externalWait
		if wait == nil {
			wait = awaitExternalTmux
		}
		err = wait(ctx, s, native, p)
	}
	b.mu.Lock()
	if b.closed {
		err = ErrClosed
	} else if b.entries[s.ID] != e || e.run != old || e.generation != generation || externalSelection(e.value, native) != selection {
		err = ErrRecoveryConflict
	}
	if err != nil {
		b.mu.Unlock()
		if p != nil {
			_ = p.Close()
		}
		b.mu.Lock()
		return err
	}
	previous := e.value.clone()
	e.value.ExternalTmux = &ExternalTmuxBinding{Version: externalTmuxBindingVersion, Selection: selection, Route: externalRoute(s), Socket: native.Socket, Executable: native.Executable}
	// This transaction has already observed the new native client attached.
	// Returning a stale connecting snapshot can overwrite the browser's earlier
	// connected event. The input gate still waits for actual PTY output.
	e.value.State, e.value.UpdatedAt = "connected", now()
	if e.value.RecoveryKey == "" {
		e.value.RecoveryKey, err = recovery.NewInstance()
	}
	if err == nil {
		err = b.persistLocked()
	}
	if err != nil {
		e.value = previous
		b.mu.Unlock()
		_ = p.Close()
		b.mu.Lock()
		return err
	}
	if old != nil {
		old.stop()
		old.log.stop("reconnect")
	}
	e.generation++
	e.value.CoordinationActivity, e.value.CoordinationChannel = nil, ""
	e.shellReady, e.shellInstance = false, ""
	e.browserRequest, e.browserControlID = nil, ""
	b.installProcessLocked(e, p, request, "", nil)
	b.mu.Unlock()
	if old != nil {
		_ = old.process.Close()
	}
	b.mu.Lock()
	return nil
}

func externalCommandIndex(argv []string) int {
	i := 1
	for i < len(argv) && strings.HasPrefix(argv[i], "-") {
		if argv[i] == "-S" || argv[i] == "-L" || argv[i] == "-T" {
			i++
		}
		i++
	}
	return i
}

func tmuxArgument(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func externalServerArgv(argv []string, socket string) []string {
	index := externalCommandIndex(argv)
	global := []string{argv[0], "-N", "-S", socket}
	for i := 1; i < index; i++ {
		if argv[i] == "-S" || argv[i] == "-L" {
			i++
			continue
		}
		if argv[i] == "-N" {
			continue
		}
		global = append(global, argv[i])
		if argv[i] == "-T" {
			i++
			global = append(global, argv[i])
		}
	}
	return append(global, argv[index:]...)
}

func guardedExternalTmuxArgv(saved []string, native externalTmuxSnapshot) ([]string, error) {
	argv, ok := externalTmuxAttachArgv(saved)
	if !ok || !externalTmuxIdentity.MatchString(native.Identity) {
		return nil, ErrExternalTmuxReview
	}
	if native.Executable != "" {
		argv[0] = native.Executable
	}
	argv = externalServerArgv(argv, native.Socket)
	index := externalCommandIndex(argv)
	global := argv[:index:index]
	target := strings.Split(native.Identity, "|")[2]
	command := []string{"attach-session", "-E"}
	for i := index + 1; i < len(argv); i++ {
		command = append(command, argv[i])
		if argv[i] == "-t" {
			i++
			command = append(command, target)
		}
	}
	for i := range command {
		command[i] = tmuxArgument(command[i])
	}
	condition := "#{==:" + externalTmuxFormat + "," + native.Identity + "}"
	return append(global, "if-shell", "-F", "-t", target, condition, strings.Join(command, " "), "display-message -p 'external-destination-changed'"), nil
}
