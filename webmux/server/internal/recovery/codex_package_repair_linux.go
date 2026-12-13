//go:build linux

package recovery

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const codexDaemonRoot = "packages/app-server-daemon"
const codexRepairRoot = codexDaemonRoot + "/.webmux-repairs"
const codexRepairOwnerPrefix = "install-lock-webmux-"

// These releases use the qualified Linux daemon package and lock protocols.
func supportsCodexDaemonRepair(version string) bool {
	return version == "codex-cli 0.177.3" || version == "codex-cli 0.177.4"
}

func repairCodexWriterPackage(ctx context.Context, state HostState, key string, prepared preparedAction) error {
	witness, cli := state.CodexWriter, state.CLI
	if witness == nil || witness.Package == nil || cli == nil || !state.Recording ||
		state.Control == nil || state.Control.Instance == cli.Instance ||
		cli.CLI != "codex" || cli.Platform != "linux" || !supportsCodexDaemonRepair(cli.Version) ||
		!witness.Processes.Boot.restartedOn(currentExecutionBoot()) ||
		!reflect.DeepEqual(prepared.Configuration, cli.Configuration) ||
		!hmac.Equal([]byte(witness.Signature), []byte(witness.sign(key))) {
		return nil
	}
	original := cli.Configuration
	if original == nil || original.Executable.validate() != nil || !ValidNativeID("codex", cli.SessionID) {
		return nil
	}
	event := *cli
	event.NativeEvidence = "process-state"
	task := state.TaskHistory
	if !reflect.DeepEqual(event, witness.CLI) || task == nil ||
		task.SourceFile != cli.StateFile || task.NativeSessionID != cli.SessionID || task.Provider != "codex" ||
		task.Validate() != nil || !taskHistoryAnchor(task) || !authenticTaskCheckpoint(task, key) ||
		!codexWriterExited(witness.Processes, cli.StateFile) {
		return nil
	}
	pkg := *witness.Package
	home, reason := codexRecoveryHome(original)
	if reason != "" || pkg.UID != uint32(os.Geteuid()) {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil || resolved != pkg.Home {
		return nil
	}
	if err := pkg.repair(ctx, *original.Executable); err != nil {
		return fmt.Errorf("could not verify or repair the original Codex daemon package: %w", err)
	}
	return nil
}

func ownedCodexFile(info os.FileInfo, uid uint32) bool {
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && owner.Uid == uid && info.Mode()&(0022|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

func (p codexWriterPackage) selected(root *os.Root) bool {
	selection := filepath.Join(codexDaemonRoot, "current")
	target, err := root.Readlink(selection)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(p.Home, codexDaemonRoot, target)
	}
	return filepath.Clean(target) == filepath.Join(p.Home, filepath.Dir(filepath.Dir(p.Name)))
}

func (p codexWriterPackage) repair(ctx context.Context, source NativeExecutable) error {
	rel, err := filepath.Rel(codexDaemonRoot, p.Name)
	parts := strings.Split(rel, string(filepath.Separator))
	if err != nil || !filepath.IsLocal(rel) || len(parts) != 4 || parts[0] != "releases" ||
		parts[1] == "." || parts[1] == ".." || parts[2] != "bin" || parts[3] != "codex" {
		return errors.New("invalid managed package path")
	}
	root, err := os.OpenRoot(p.Home)
	if err != nil {
		return err
	}
	defer root.Close()
	if !p.selected(root) {
		return nil // The native package manager selected a newer release.
	}
	path := filepath.Join(p.Home, p.Name)
	if image, err := readNativeExecutable(ctx, path); err == nil && image.Path == path && image.SHA256 == source.SHA256 {
		if info, err := root.Lstat(p.Name); err == nil && p.matchesOriginal(info) {
			return nil
		}
		// A prior worker may have published the replacement and lost power
		// before releasing its directory lock. Only our retained damaged
		// inode distinguishes this from a native package replacement.
		if saved, err := root.Lstat(p.damagedBackup()); err == nil && p.matchesOriginal(saved) {
			if err := p.checkPackageDirectories(root); err != nil {
				return err
			}
			return p.finishPublishedRepair(root)
		}
		return nil
	}
	if err := p.checkPackageDirectories(root); err != nil {
		return err
	}
	release, err := p.lock(root)
	if err != nil {
		return err
	}
	defer release()
	if !p.selected(root) {
		return nil
	}
	current, err := root.OpenFile(p.Name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer current.Close()
	info, err := current.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || !ownedCodexFile(info, p.UID) ||
		uint64(st.Dev) != p.Device || st.Ino != p.Inode || info.Mode().Perm()&0100 == 0 {
		return errors.New("selected executable identity changed")
	}
	if count, err := unix.Flistxattr(int(current.Fd()), nil); err != nil || count != 0 {
		return errors.New("selected executable has unverified filesystem attributes")
	}
	// A server from another conversation can use the same package. Preserve its
	// live process and let its existing native owner manage the installation.
	if codexPackageRunning(path, p.UID) {
		return errors.New("a native daemon is using the selected package")
	}
	return p.replace(ctx, root, source, info)
}

// Directory ownership is a mutation guard. A healthy native executable
// can use the normal Recover path even when its release is group-writable.
func (p codexWriterPackage) checkPackageDirectories(root *os.Root) error {
	for dir := filepath.Dir(p.Name); ; dir = filepath.Dir(dir) {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() || !ownedCodexFile(info, p.UID) {
			return errors.New("original package directory is unavailable or changed")
		}
		if dir == "." {
			break
		}
	}
	return nil
}

func (p codexWriterPackage) matchesOriginal(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode().IsRegular() && ownedCodexFile(info, p.UID) && uint64(st.Dev) == p.Device && st.Ino == p.Inode
}

func (p codexWriterPackage) damagedBackup() string {
	return filepath.Join(codexRepairRoot, fmt.Sprintf("damaged-%x-%x", p.Device, p.Inode))
}

func (p codexWriterPackage) finishPublishedRepair(root *os.Root) error {
	release, err := p.lock(root)
	if err != nil {
		return err
	}
	defer release()
	if !p.selected(root) {
		return nil
	}
	return syncCodexPackageDirs(root, filepath.Dir(p.Name), codexRepairRoot)
}

func (p codexWriterPackage) lock(root *os.Root) (func(), error) {
	var locks []*os.File
	closeLocks := func() {
		for i := len(locks) - 1; i >= 0; i-- {
			_ = locks[i].Close()
		}
	}
	state, err := root.Lstat("app-server-daemon")
	if err != nil || !state.IsDir() || !ownedCodexFile(state, p.UID) {
		return nil, errors.New("native daemon lock directory is unavailable")
	}
	for _, name := range []string{"app-server-daemon/daemon.lock", codexDaemonRoot + "/install.lock"} {
		flags := os.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK
		if name != "app-server-daemon/daemon.lock" {
			flags |= os.O_CREATE
		}
		file, err := root.OpenFile(name, flags, 0600)
		if err != nil {
			closeLocks()
			return nil, err
		}
		locks = append(locks, file)
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || !ownedCodexFile(info, p.UID) {
			closeLocks()
			return nil, errors.New("native package lock identity changed")
		}
		if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			closeLocks()
			return nil, errors.New("the native daemon or package installer is busy")
		}
	}
	// The stock installer chooses its package lock based on PATH. Different
	// processes sharing CODEX_HOME can choose differently. Cover both forms.
	owner := filepath.Join(codexDaemonRoot, codexRepairOwnerPrefix+rand.Text())
	lock := filepath.Join(codexDaemonRoot, "install.lock.d")
	boot := currentExecutionBoot()
	if !boot.valid() {
		closeLocks()
		return nil, errors.New("native process boot identity is unavailable")
	}
	if err := p.reapInstallationLock(root, lock, boot); err != nil {
		closeLocks()
		return nil, err
	}
	if err := root.Mkdir(owner, 0700); err != nil {
		closeLocks()
		return nil, err
	}
	discard := func() { _ = root.RemoveAll(owner); closeLocks() }
	for name, value := range map[string]string{
		"pid":        strconv.Itoa(os.Getpid()),
		"started_at": strconv.FormatInt(time.Now().Unix(), 10),
		"boot":       boot.Boot,
	} {
		file, err := root.OpenFile(filepath.Join(owner, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			discard()
			return nil, err
		}
		_, err = file.WriteString(value)
		if err == nil {
			err = file.Sync()
		}
		if err := errors.Join(err, file.Close()); err != nil {
			discard()
			return nil, err
		}
	}
	if err := syncCodexPackageDirs(root, owner); err != nil {
		discard()
		return nil, err
	}
	target := filepath.Join(p.Home, owner)
	if err := root.Symlink(target, lock); err != nil {
		discard()
		return nil, errors.New("the native package directory lock is busy")
	}
	return func() {
		if existing, err := root.Readlink(lock); err == nil && existing == target {
			_ = root.Remove(lock)
		}
		discard()
	}, nil
}

// A power cut can strand our own directory-lock marker. Only reap a
// private, same-account marker from an earlier boot or a vanished process.
func (p codexWriterPackage) reapInstallationLock(root *os.Root, lock string, boot *ExecutionBoot) error {
	target, err := root.Readlink(lock)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	busy := errors.New("the native package directory lock is busy")
	if err != nil {
		return busy
	}
	owner, err := filepath.Rel(p.Home, target)
	if err != nil || filepath.Dir(owner) != codexDaemonRoot ||
		!strings.HasPrefix(filepath.Base(owner), codexRepairOwnerPrefix) {
		return busy
	}
	dir, err := root.Lstat(owner)
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 || !ownedCodexFile(dir, p.UID) {
		return busy
	}
	saved, err := root.OpenRoot(owner)
	if err != nil {
		return busy
	}
	defer saved.Close()
	readSmall := func(name string) string {
		info, err := saved.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 64 || !ownedCodexFile(info, p.UID) {
			return ""
		}
		data, _ := saved.ReadFile(name)
		return string(data)
	}
	oldBoot := readSmall("boot")
	pid, err := strconv.Atoi(readSmall("pid"))
	if err != nil || pid <= 1 || !validBootDigest(oldBoot) ||
		(oldBoot == boot.Boot && !errors.Is(unix.Kill(pid, 0), unix.ESRCH)) {
		return busy
	}
	if live, err := root.Readlink(lock); err != nil || live != target {
		return busy
	}
	if err := root.Remove(lock); err != nil {
		return err
	}
	return root.RemoveAll(owner)
}

func codexPackageRunning(path string, uid uint32) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		proc := filepath.Join("/proc", entry.Name())
		info, err := os.Stat(proc)
		if err != nil {
			continue
		}
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !ok || owner.Uid != uid {
			continue
		}
		exe, err := os.Readlink(filepath.Join(proc, "exe"))
		if err == nil && strings.TrimSuffix(exe, " (deleted)") == path {
			return true
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			name, _ := os.ReadFile(filepath.Join(proc, "comm"))
			if strings.HasPrefix(string(name), "codex") {
				return true
			}
		}
	}
	return false
}

func (p codexWriterPackage) replace(ctx context.Context, root *os.Root, source NativeExecutable, observed os.FileInfo) error {
	input, err := os.OpenFile(source.Path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1<<30 {
		return errors.New("original CLI executable is unavailable")
	}
	if err := root.Mkdir(codexRepairRoot, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	repairDir, err := root.Lstat(codexRepairRoot)
	if err != nil || !repairDir.IsDir() || repairDir.Mode().Perm() != 0700 || !ownedCodexFile(repairDir, p.UID) {
		return errors.New("package repair directory is unavailable")
	}
	stageName := filepath.Join(codexRepairRoot, fmt.Sprintf("stage-%x-%x", p.Device, p.Inode))
	if err := root.Remove(stageName); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stage, err := root.OpenFile(stageName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(stageName)
	defer stage.Close()
	hash := sha256.New()
	out := io.MultiWriter(stage, hash)
	buffer := make([]byte, 1<<20)
	for remaining := info.Size(); remaining > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := io.ReadFull(input, buffer[:min(remaining, int64(len(buffer)))])
		if err != nil {
			return err
		}
		if _, err := out.Write(buffer[:n]); err != nil {
			return err
		}
		remaining -= int64(n)
	}
	if hex.EncodeToString(hash.Sum(nil)) != source.SHA256 {
		return errors.New("original CLI executable digest changed")
	}
	stageInfo, err := stage.Stat()
	if err != nil || stageInfo.Sys().(*syscall.Stat_t).Gid != observed.Sys().(*syscall.Stat_t).Gid {
		return errors.New("replacement would change package group ownership")
	}
	if err := stage.Chmod(observed.Mode().Perm()); err != nil {
		return err
	}
	if err := stage.Sync(); err != nil {
		return err
	}
	current, err := root.Lstat(p.Name)
	if err != nil || !os.SameFile(current, observed) || current.ModTime() != observed.ModTime() || current.Size() != observed.Size() || !p.selected(root) {
		return errors.New("managed executable changed before publication")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Preserve the damaged inode before switching the only path used by Codex.
	// A retry after interruption can verify and reuse the same retained copy.
	backup := p.damagedBackup()
	if err := root.Link(p.Name, backup); err != nil {
		saved, statErr := root.Lstat(backup)
		if !errors.Is(err, os.ErrExist) || statErr != nil || !os.SameFile(saved, observed) {
			return err
		}
	}
	if err := syncCodexPackageDirs(root, codexRepairRoot, codexDaemonRoot); err != nil {
		return err
	}
	if err := root.Rename(stageName, p.Name); err != nil {
		return err
	}
	return syncCodexPackageDirs(root, filepath.Dir(p.Name), codexRepairRoot)
}

func syncCodexPackageDirs(root *os.Root, paths ...string) error {
	for _, dir := range paths {
		fd, err := root.Open(dir)
		if err != nil {
			return err
		}
		if err := syncDirectoryFile(fd); err != nil {
			return err
		}
	}
	return nil
}
