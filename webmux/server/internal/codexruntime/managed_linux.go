//go:build linux

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	"golang.org/x/sys/unix"
)

// ManagedLaunch describes a new dedicated official app-server. It neither
// adopts an existing shared daemon nor copies/rewrites its authentication.
// The controller supplies the already qualified official executable digest.
// AccountHome/NativeHome are existing owner-account locations. RuntimeBase is
// an owner-private directory for short Unix socket names (normally under XDG).
type ManagedLaunch struct {
	Binary, BinarySHA256    string
	AccountHome, NativeHome string
	Directory, RuntimeBase  string
}

// ManagedPeer binds a kernel-authenticated native control connection to the
// launched execution domain and actual executable image. Persist this alongside
// the launch record; it is not an API/model assertion of process ownership.
type ManagedPeer struct {
	PID          int                      `json:"pid"`
	StartTicks   string                   `json:"start_ticks"`
	BinarySHA256 string                   `json:"binary_sha256"`
	Domain       executiondomain.Identity `json:"domain"`
}

type ManagedWorker struct {
	domain      *executiondomain.Domain
	observer    *executiondomain.Observation
	supervision workersupervisor.Ticket
	client      *Client
	socket      string
	peer        ManagedPeer
	executable  os.FileInfo
}

// ManagedAttachment is persisted local routing provenance, not a stop receipt.
// Reattachment never launches, resumes, pauses or loads a conversation.
type ManagedAttachment struct {
	Peer               ManagedPeer
	Socket, NativeHome string
	Supervisor         workersupervisor.Ticket
}

func ReattachManagedWorker(ctx context.Context, in ManagedAttachment) (*ManagedWorker, error) {
	if !filepath.IsAbs(in.Socket) || !filepath.IsAbs(in.NativeHome) || !protectedPath(in.NativeHome) || in.Peer.PID <= 1 || len(in.Peer.BinarySHA256) != 64 {
		return nil, ErrNotAuthorized
	}
	observer, err := executiondomain.Observe(ctx, in.Peer.Domain)
	if err != nil {
		return nil, err
	}
	w := &ManagedWorker{observer: observer, socket: in.Socket, peer: in.Peer, supervision: in.Supervisor}
	fail := func(err error) (*ManagedWorker, error) { w.Close(); return nil, err }
	w.client, err = DialForOwnerReviews(ctx, in.Socket)
	if err != nil {
		return fail(err)
	}
	actualHome, err := os.Stat(w.client.nativeHome)
	expectedHome, homeErr := os.Stat(in.NativeHome)
	if err != nil || homeErr != nil || !os.SameFile(actualHome, expectedHome) {
		return fail(ErrNotAuthorized)
	}
	actualSum, executable, err := managedExecutable(fmt.Sprintf("/proc/%d/exe", in.Peer.PID))
	if err != nil || actualSum != in.Peer.BinarySHA256 {
		return fail(ErrNotAuthorized)
	}
	w.executable = executable
	if err = w.Check(); err != nil {
		return fail(err)
	}
	w.client.managedCheck = w.Check
	return w, nil
}

// StartManagedWorker launches no conversation, model turn, goal or task. Its
// official interactive CLI may attach using RemoteArguments. Registration and
// task/custody admission remain controller responsibilities. A non-nil worker
// on error can own a newly started app-server and must be retained for cleanup;
// there is no fallback to a shared/unmanaged daemon.
func StartManagedWorker(ctx context.Context, in ManagedLaunch) (*ManagedWorker, error) {
	if err := validateManagedLaunch(in); err != nil {
		return nil, err
	}
	run, err := os.MkdirTemp(in.RuntimeBase, "worker-")
	if err != nil {
		return nil, ErrUnavailable
	}
	socket := filepath.Join(run, "native.sock")
	w := &ManagedWorker{socket: socket}
	w.domain, err = executiondomain.Launch(ctx, executiondomain.Spec{Command: []string{in.Binary, "app-server", "--listen", "unix://" + socket}, Dir: in.Directory, Environment: map[string]string{"HOME": in.AccountHome, "CODEX_HOME": in.NativeHome}})
	if err != nil {
		return w, err
	}
	return connectManagedWorker(ctx, w, in, w.domain.Identity())
}

// QualifyManagedLaunch checks the pinned executable and protected local paths
// without launching a process or claiming execution ownership.
func QualifyManagedLaunch(in ManagedLaunch) error { return validateManagedLaunch(in) }

func validateManagedLaunch(in ManagedLaunch) error {
	if !filepath.IsAbs(in.Binary) || len(in.BinarySHA256) != 64 || !filepath.IsAbs(in.Directory) {
		return ErrNotAuthorized
	}
	if _, err := hex.DecodeString(in.BinarySHA256); err != nil {
		return ErrNotAuthorized
	}
	for _, dir := range []string{in.AccountHome, in.NativeHome, in.Directory, in.RuntimeBase} {
		info, err := os.Stat(dir)
		if !filepath.IsAbs(dir) || err != nil || !info.IsDir() || !protectedPath(dir) {
			return ErrNotAuthorized
		}
	}
	info, err := os.Stat(in.RuntimeBase)
	if err != nil || info.Mode().Perm()&0077 != 0 {
		return ErrNotAuthorized
	}
	sum, _, err := managedExecutable(in.Binary)
	if err != nil || sum != in.BinarySHA256 {
		return ErrNotAuthorized
	}
	return nil
}

func connectManagedWorker(ctx context.Context, w *ManagedWorker, in ManagedLaunch, identity executiondomain.Identity) (*ManagedWorker, error) {
	socket := w.socket
	var err error
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		// Native Codex may publish this path as a symlink into its private
		// short-socket directory. endpoint validates both ancestries and the
		// resolved same-owner socket; rejecting all symlinks breaks that ABI.
		if _, _, e := endpoint(socket); e == nil {
			break
		}
		select {
		case <-ctx.Done():
			return w, fmt.Errorf("managed native socket startup canceled: %w", ErrUnavailable)
		case <-deadline.C:
			return w, fmt.Errorf("managed native socket startup deadline: %w", ErrUnavailable)
		case <-tick.C:
		}
	}
	w.client, err = DialForOwnerReviews(ctx, socket)
	if err != nil {
		return w, fmt.Errorf("managed native handshake: %w", err)
	}
	nativeHome, err := os.Stat(w.client.nativeHome)
	expectedHome, homeErr := os.Stat(in.NativeHome)
	if err != nil || homeErr != nil || !os.SameFile(nativeHome, expectedHome) {
		return w, ErrNotAuthorized
	}
	pid, err := managedSocketPeer(w.client)
	if err != nil {
		return w, err
	}
	start, err := managedProcessStart(pid)
	if err != nil {
		return w, err
	}
	actualSum, executable, err := managedExecutable(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || actualSum != in.BinarySHA256 {
		return w, ErrNotAuthorized
	}
	w.peer = ManagedPeer{PID: pid, StartTicks: start, BinarySHA256: actualSum, Domain: identity}
	w.executable = executable
	if err = w.Check(); err != nil {
		return w, err
	}
	w.client.managedCheck = w.Check
	return w, nil
}

func managedExecutable(path string) (string, os.FileInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > 512<<20 {
		return "", nil, ErrNotAuthorized
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, before.Size()+1))
	after, statErr := file.Stat()
	if err != nil || statErr != nil || n != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", nil, ErrNotAuthorized
	}
	return hex.EncodeToString(hash.Sum(nil)), before, nil
}

func managedSocketPeer(c *Client) (int, error) {
	connection, ok := c.conn.UnderlyingConn().(*net.UnixConn)
	if !ok {
		return 0, ErrNotAuthorized
	}
	raw, err := connection.SyscallConn()
	if err != nil {
		return 0, ErrNotAuthorized
	}
	var peer *unix.Ucred
	var credentialErr error
	err = raw.Control(func(fd uintptr) {
		peer, credentialErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	})
	if err != nil || credentialErr != nil || peer == nil || peer.Uid != uint32(os.Geteuid()) || peer.Pid <= 1 {
		return 0, ErrNotAuthorized
	}
	return int(peer.Pid), nil
}

func managedProcessStart(pid int) (string, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", ErrUnavailable
	}
	// comm can contain spaces and parentheses; starttime is field 22, after
	// the final ')' delimiting comm and the twenty remaining indexed fields.
	end := strings.LastIndexByte(string(raw), ')')
	if end < 0 {
		return "", ErrProtocol
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 {
		return "", ErrProtocol
	}
	value, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || value == 0 {
		return "", ErrProtocol
	}
	return fields[19], nil
}

// Check is read-only and still works while the owned app-server is frozen.
// A same-account socket alone is insufficient: the actual peer PID/birth,
// executable image, connection inode and dedicated cgroup must all match.
func (w *ManagedWorker) Check() error {
	if w == nil || w.client == nil || w.executable == nil || w.client.current() != nil {
		return ErrUnavailable
	}
	var domain executiondomain.Identity
	if w.domain != nil {
		domain = w.domain.Identity()
	} else if w.observer != nil && w.observer.Check() == nil {
		domain = w.observer.Identity()
	} else {
		return ErrUnavailable
	}
	pid, err := managedSocketPeer(w.client)
	if err != nil || pid != w.peer.PID {
		return ErrNotAuthorized
	}
	start, err := managedProcessStart(pid)
	if err != nil || start != w.peer.StartTicks {
		return ErrNotAuthorized
	}
	group, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil || strings.TrimSpace(string(group)) != "0::"+w.peer.Domain.Group || domain != w.peer.Domain {
		return ErrNotAuthorized
	}
	image, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || !os.SameFile(image, w.executable) {
		return ErrNotAuthorized
	}
	after, err := managedProcessStart(pid)
	if err != nil || after != start {
		return ErrNotAuthorized
	}
	return nil
}

func (w *ManagedWorker) Peer() ManagedPeer                        { return w.peer }
func (w *ManagedWorker) ExecutionDomain() *executiondomain.Domain { return w.domain }
func (w *ManagedWorker) NativeClient() *Client                    { return w.client }
func (w *ManagedWorker) NativeHome() string                       { return w.client.nativeHome }
func (w *ManagedWorker) Supervision() workersupervisor.Ticket     { return w.supervision }
func (w *ManagedWorker) RemoteArguments() []string                { return []string{"--remote", "unix://" + w.socket} }

// CatalogForThread binds a fresh owner enrollment to the exact conversation
// loaded by this dedicated worker. It does not adopt another daemon, load a
// conversation, grant a new owner, or infer ownership from shared history.
func (w *ManagedWorker) CatalogForThread(ctx context.Context, enrollment Enrollment, expected Thread, assert func() error) (*AuthorizedCatalog, TaskSnapshot, error) {
	if w == nil || w.Check() != nil || assert == nil || assert() != nil {
		return nil, TaskSnapshot{}, ErrNotAuthorized
	}
	catalog, err := NewAuthorizedCatalog(w.client, enrollment)
	if err != nil {
		return nil, TaskSnapshot{}, err
	}
	guard := func() error {
		if w.Check() != nil || assert() != nil {
			return ErrNotAuthorized
		}
		return nil
	}
	if err := catalog.soleManagedThread(ctx, expected.ID, guard); err != nil {
		return nil, TaskSnapshot{}, fmt.Errorf("managed loaded-thread boundary: %w", err)
	}
	snapshot, err := catalog.Task(ctx, enrollment.WebMuxOwner, expected, guard)
	if err != nil {
		return nil, TaskSnapshot{}, fmt.Errorf("managed native task observation: %w", err)
	}
	if err := guard(); err != nil {
		return nil, TaskSnapshot{}, fmt.Errorf("managed final ownership check: %w", err)
	}
	return catalog, snapshot, nil
}

// Close releases observation, not execution. A WebMux server restart must not
// kill the owned coding job. A controller explicitly freezes/stops its domain.
func (w *ManagedWorker) Close() error {
	var err error
	if w.client != nil {
		err = w.client.Close()
	}
	if w.domain != nil {
		err = errors.Join(err, w.domain.Close())
	}
	if w.observer != nil {
		err = errors.Join(err, w.observer.Close())
	}
	return err
}
