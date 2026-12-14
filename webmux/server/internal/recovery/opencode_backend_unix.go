//go:build linux || darwin

package recovery

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func launchOpenCodeBackend(binary, cwd string, env []string, output io.Writer, launch *openCodeBackendLaunch, claimBeforeStart bool) (*os.File, *os.File, <-chan struct{}, error) {
	helper, err := os.Executable()
	if err != nil {
		return nil, nil, nil, err
	}
	reader, owner, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	defer reader.Close()
	ready, readyWriter, err := os.Pipe()
	if err != nil {
		_ = owner.Close()
		return nil, nil, nil, err
	}
	defer readyWriter.Close()

	cmd := exec.Command(helper, "--recovery-opencode-backend", binary)
	// The installed launcher can also be entered through a provider alias.
	cmd.Args[0] = "webmux"
	cmd.Dir, cmd.Env = cwd, env
	cmd.Stdout, cmd.Stderr = output, output
	cmd.ExtraFiles = []*os.File{reader, readyWriter}
	if launch != nil && launch.snapshots != nil {
		plan, err := sealOpenCodeSnapshotLaunch(launch.snapshots)
		if err != nil {
			owner.Close()
			ready.Close()
			return nil, nil, nil, err
		}
		defer plan.Close()
		cmd.ExtraFiles = append(cmd.ExtraFiles, plan)
		cmd.Args = append(cmd.Args, "--protect-snapshot-config")
	}
	if launch != nil && launch.executable != nil {
		cmd.ExtraFiles = append(cmd.ExtraFiles, launch.executable)
		cmd.Args = append(cmd.Args, "--sealed-executable")
	}
	if claimBeforeStart {
		cmd.Args = append(cmd.Args, "--claim-before-start")
	}
	cmd.WaitDelay = time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = owner.Close()
		_ = ready.Close()
		return nil, nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return owner, ready, done, nil
}

// RunOpenCodeBackend supervises one private official backend. The kernel closes
// the wrapper's end of the pipe even after SIGKILL. A viewer or controller does
// not own that pipe, so losing either of them leaves the running job alone.
func RunOpenCodeBackend(args []string) error {
	if len(args) == 0 {
		return errors.New("missing OpenCode backend executable")
	}
	var protectSnapshots, sealedExecutable, claimBeforeStart bool
	for _, arg := range args[1:] {
		switch arg {
		case "--protect-snapshot-config":
			protectSnapshots = true
		case "--sealed-executable":
			sealedExecutable = true
		case "--claim-before-start":
			claimBeforeStart = true
		default:
			return errors.New("invalid OpenCode backend arguments")
		}
	}
	binary := args[0]
	group := syscall.Getpgrp()
	session, err := unix.Getsid(0)
	if err != nil || group != os.Getpid() || session != group || !filepath.IsAbs(binary) {
		return errors.New("OpenCode backend requires a private process group and absolute executable")
	}
	owner := os.NewFile(3, "opencode-owner")
	if owner == nil {
		return errors.New("OpenCode backend requires an owner pipe")
	}
	defer owner.Close()
	info, err := owner.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return errors.New("OpenCode backend requires an owner pipe")
	}
	ready := os.NewFile(4, "opencode-owner-ready")
	if ready == nil {
		return errors.New("OpenCode backend requires an ownership acknowledgement pipe")
	}
	defer ready.Close()
	info, err = ready.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return errors.New("OpenCode backend requires an ownership acknowledgement pipe")
	}
	syscall.CloseOnExec(int(owner.Fd()))
	syscall.CloseOnExec(int(ready.Fd()))
	ownerClaimed := make(chan struct{})
	ownerExited := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	grants := make(chan chan error)
	go superviseOpenCodeOwner(owner, ready, ownerClaimed, ownerExited, release, grants)

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, cliSignals()...)
	defer signal.Stop(signals)
	if claimBeforeStart {
		select {
		case <-ownerClaimed:
		case <-ownerExited:
			return nil
		case <-signals:
			return nil
		}
	}
	select {
	case <-ownerExited:
		return nil
	default:
	}
	cmd := exec.Command(binary, "serve", "--hostname", "127.0.0.1", "--port", "0")
	var executable *os.File
	if sealedExecutable {
		fd := uintptr(5)
		if protectSnapshots {
			fd++
		}
		if runtime.GOOS == "darwin" {
			executable = os.NewFile(fd, "opencode-executable-volume")
			if !openCodeExecutableVolume(executable) {
				executable.Close()
				return errors.New("invalid read-only OpenCode executable volume")
			}
			syscall.CloseOnExec(int(fd))
		} else {
			executable, err = readSealedOpenCodeExecutable(fd)
		}
		if err != nil {
			return err
		}
		defer executable.Close()
	}
	var releaseSnapshotMountFiles func()
	var snapshotOwner *os.File
	var startup *openCodeSnapshotAdmission
	var guardExited, mountExited <-chan struct{}
	if protectSnapshots {
		cmd, releaseSnapshotMountFiles, startup, err = protectOpenCodeLaunch(cmd, executable)
		if err != nil {
			return err
		}
		if startup != nil {
			defer startup.gate.Close()
			defer startup.close()
			mountExited = startup.exited
		}
		snapshotOwner, guardExited, err = startOpenCodeSnapshotGuard()
		if err != nil {
			releaseSnapshotMountFiles()
			return err
		}
		defer snapshotOwner.Close()
	} else {
		if err := pinOpenCodeCommand(cmd, executable); err != nil {
			return err
		}
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = openCodeBackendLifetime()
	if cmd.SysProcAttr != nil {
		// Keep the launching thread alive for the Linux death signal.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
	}
	err = cmd.Start()
	if releaseSnapshotMountFiles != nil {
		releaseSnapshotMountFiles()
	}
	if err != nil {
		if snapshotOwner != nil {
			// No backend was started, so the guard can exit normally.
			_, _ = snapshotOwner.Write([]byte{0})
		}
		return err
	}
	backendExited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(backendExited)
	}()
	if startup == nil || admitOpenCodeSnapshotStartup(startup, ownerExited, backendExited, guardExited, signals) {
		waiting := true
		for waiting {
			select {
			case reply := <-grants:
				if startup == nil || startup.grantConfigWrites == nil {
					reply <- errOpenCodeConversationOwner
				} else {
					reply <- startup.grantConfigWrites()
				}
			case <-ownerExited:
				waiting = false
			case <-backendExited:
				waiting = false
			case <-guardExited:
				waiting = false
			case <-mountExited:
				waiting = false
			case <-signals:
				waiting = false
			}
		}
	}

	// Keep the group leader alive until cleanup. The group stays bound to
	// this invocation, including after the backend itself has exited.
	_ = syscall.Kill(-group, syscall.SIGINT)
	time.Sleep(time.Second)
	return syscall.Kill(-group, syscall.SIGKILL)
}

const openCodeSnapshotReady byte = 1

// The sandbox waits for the supervisor after its own checks pass.
// If startup is canceled before admission, closing the socket refuses launch.
func admitOpenCodeSnapshotStartup(startup *openCodeSnapshotAdmission, owner, backend, guard <-chan struct{}, signals <-chan os.Signal) bool {
	defer startup.gate.Close()
	ready := make(chan bool, 1)
	go func() {
		var state [1]byte
		_, err := io.ReadFull(startup.gate, state[:])
		ready <- err == nil && state[0] == openCodeSnapshotReady
	}()
	select {
	case verified := <-ready:
		if !verified {
			return false
		}
	case <-owner:
		return false
	case <-backend:
		return false
	case <-guard:
		return false
	case <-startup.exited:
		return false
	case <-signals:
		return false
	}
	if err := startup.prepare(); err != nil {
		return false
	}
	if startup.beforeGrant != nil && startup.beforeGrant() != nil {
		return false
	}
	select {
	case <-owner:
	case <-backend:
	case <-guard:
	case <-startup.exited:
	case <-signals:
	default:
		_, err := startup.gate.Write([]byte{openCodeSnapshotReady})
		return err == nil
	}
	return false
}

// Bubblewrap can be killed during setup before its children arm their
// parent-death signals. A sibling in the private group owns the fallback.
func startOpenCodeSnapshotGuard() (*os.File, <-chan struct{}, error) {
	reader, owner, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()

	guard := exec.Command("/proc/self/exe", "--recovery-opencode-snapshot-guard")
	guard.Args[0] = "webmux"
	guard.Env = []string{}
	guard.ExtraFiles = []*os.File{reader}
	if err := guard.Start(); err != nil {
		_ = owner.Close()
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = guard.Wait()
		close(exited)
	}()
	return owner, exited, nil
}

// RunOpenCodeSnapshotGuard keeps the process group safe from PID reuse
// while waiting for the supervisor to close its only copy of the writer.
func RunOpenCodeSnapshotGuard() error {
	group := syscall.Getpgrp()
	session, err := unix.Getsid(0)
	if runtime.GOOS != "linux" || err != nil || group <= 1 || group != session || group == os.Getpid() {
		return errors.New("OpenCode snapshot guard requires a private supervisor group")
	}
	owner := os.NewFile(3, "opencode-snapshot-supervisor")
	if owner == nil {
		return errors.New("OpenCode snapshot guard requires a supervisor pipe")
	}
	defer owner.Close()
	info, err := owner.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return errors.New("OpenCode snapshot guard requires a supervisor pipe")
	}
	// The supervisor first offers the backend a graceful group shutdown.
	signal.Ignore(syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	var cancel [1]byte
	n, err := owner.Read(cancel[:])
	switch {
	case n == 1 && cancel[0] == 0:
		return nil
	case errors.Is(err, io.EOF):
		return syscall.Kill(-group, syscall.SIGKILL)
	default:
		return errors.New("OpenCode snapshot guard received an invalid supervisor signal")
	}
}

func superviseOpenCodeOwner(owner, ready *os.File, claimed, exited chan<- struct{}, release <-chan struct{}, grants chan<- chan error) {
	reader := bufio.NewReaderSize(owner, 160)
	line, err := reader.ReadSlice('\n')
	if err != nil {
		close(exited)
		return
	}
	id, waitForOwner := strings.CutPrefix(string(line[:len(line)-1]), openCodeWaitForOwnerPrefix)
	var wait time.Duration
	if waitForOwner {
		// A terminal can disappear just ahead of its native process group.
		// Give the previous guardian time to drain without taking its lease.
		wait = 2 * time.Second
	}
	lock, err := claimOpenCodeSession(id, wait)
	if err != nil {
		_, _ = ready.Write([]byte{0})
		close(exited)
		return
	}
	if lock != nil {
		defer lock.Close()
	}
	if _, err := ready.Write([]byte{1}); err == nil {
		close(claimed)
		if command, err := reader.ReadByte(); err == nil && command == openCodeConfigWriteGrant {
			reply := make(chan error, 1)
			select {
			case <-release:
				return
			case grants <- reply:
			}
			select {
			case <-release:
				return
			case err := <-reply:
				if err == nil {
					_, _ = ready.Write([]byte{openCodeConfigWriteGrant})
					_, _ = reader.ReadByte()
				} else {
					_, _ = ready.Write([]byte{0})
				}
			}
		}
	}
	close(exited)
	// Keep the claim while the guardian tears down the original process group.
	<-release
}

func claimOpenCodeSession(id string, wait time.Duration) (*os.File, error) {
	if !ValidNativeID("opencode", id) {
		return nil, errors.New("invalid OpenCode ownership identity")
	}
	// Explicit alternate databases already fall outside verified recovery.
	if _, overridden := os.LookupEnv("OPENCODE_DB"); overridden {
		return nil, nil
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(os.Getenv("HOME"), ".local", "share")
	}
	if !filepath.IsAbs(data) {
		return nil, errors.New("invalid OpenCode data directory")
	}
	store, err := os.OpenRoot(filepath.Join(data, "opencode"))
	if err != nil {
		return nil, err
	}
	defer store.Close()
	leases, err := openCodeOwnershipDirectory(store)
	if err != nil {
		return nil, err
	}
	defer leases.Close()
	lock, err := leases.OpenFile(id, os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	identity, err := lock.Stat()
	if err != nil || !identity.Mode().IsRegular() || identity.Mode().Perm()&0077 != 0 {
		_ = lock.Close()
		return nil, errors.New("OpenCode ownership file is unavailable or not private")
	}
	deadline := time.Now().Add(wait)
	for {
		err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return lock, nil
		}
		remaining := time.Until(deadline)
		if !errors.Is(err, unix.EWOULDBLOCK) || remaining <= 0 {
			_ = lock.Close()
			return nil, err
		}
		time.Sleep(min(25*time.Millisecond, remaining))
	}
}

func openCodeOwnershipDirectory(store *os.Root) (*os.Root, error) {
	const leaseDirectory = ".webmux-owners"
	if err := store.Mkdir(leaseDirectory, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := store.Lstat(leaseDirectory)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("OpenCode ownership directory is unavailable or not private")
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("OpenCode ownership directory belongs to another account")
	}
	leases, err := store.OpenRoot(leaseDirectory)
	if err != nil {
		return nil, err
	}
	pinned, err := leases.Stat(".")
	if err != nil || !os.SameFile(info, pinned) {
		_ = leases.Close()
		return nil, errors.New("OpenCode ownership directory changed before admission")
	}
	return leases, nil
}

func reserveOpenCodeWake(activity Activity, entry string) error {
	storePath := openCodeV2Store(activity.Configuration)
	if storePath == "" || storePath != activity.NativeStateFile {
		return errors.New("the original OpenCode store is unavailable")
	}
	store, err := os.OpenRoot(filepath.Dir(storePath))
	if err != nil {
		return err
	}
	defer store.Close()
	leases, err := openCodeOwnershipDirectory(store)
	if err != nil {
		return err
	}
	defer leases.Close()
	// Preserve this one-attempt marker even when a request or its reply is lost.
	marker, err := leases.OpenFile("wake-"+entry, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return errors.New("OpenCode continuation was already attempted")
	}
	if err != nil {
		return err
	}
	if err := errors.Join(marker.Sync(), marker.Close()); err != nil {
		return err
	}
	child, err := leases.Open(".")
	if err != nil {
		return err
	}
	defer child.Close()
	if err := syncDirectoryFile(child); err != nil {
		return err
	}
	parent, err := store.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	return syncDirectoryFile(parent)
}
