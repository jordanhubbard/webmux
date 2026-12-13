//go:build linux

package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"golang.org/x/sys/unix"
)

const gitConfigLimit = 1 << 20
const gitConfigStagePrefix = ".webmux-config-"

// Git fills a private .lock, closes it, then renames it over the config.
// Keep the proposed bytes in the view until that rename is requested.
type gitConfigDraft struct {
	fs.Inode
	mu     sync.Mutex
	data   []byte
	frozen bool
	mode   uint32
	inode  uint64
}

func (d *gitConfigDraft) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	d.mu.Lock()
	defer d.mu.Unlock()
	out.Mode = unix.S_IFREG | d.mode
	out.Size = uint64(len(d.data))
	out.Nlink, out.Ino = 1, d.inode
	out.Owner = fuse.Owner{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())}
	return 0
}

func (d *gitConfigDraft) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	mode, changeMode := in.GetMode()
	if !changeMode || in.Valid & ^uint32(fuse.FATTR_MODE|fuse.FATTR_FH) != 0 {
		return unix.ENOTSUP
	}
	d.mu.Lock()
	if d.frozen {
		d.mu.Unlock()
		return unix.EBUSY
	}
	d.mode = mode & 0777
	d.mu.Unlock()
	return d.Getattr(ctx, f, out)
}

func (d *gitConfigDraft) Read(_ context.Context, _ fs.FileHandle, dst []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if off < 0 {
		return nil, unix.EINVAL
	}
	if off >= int64(len(d.data)) {
		return fuse.ReadResultData(nil), 0
	}
	n := copy(dst, d.data[off:])
	return fuse.ReadResultData(dst[:n]), 0
}

func (d *gitConfigDraft) Write(_ context.Context, _ fs.FileHandle, data []byte, off int64) (uint32, syscall.Errno) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.frozen {
		return 0, unix.EBUSY
	}
	if off < 0 || off > gitConfigLimit || len(data) > gitConfigLimit-int(off) {
		return 0, unix.EFBIG
	}
	end := int(off) + len(data)
	if end > len(d.data) {
		d.data = append(d.data, make([]byte, end-len(d.data))...)
	}
	copy(d.data[off:], data)
	return uint32(len(data)), 0
}

// The transaction flushes the completed contents before claiming the real
// lock. At this point there is no backing transaction for Git to sync.
func (*gitConfigDraft) Fsync(context.Context, fs.FileHandle, uint32) syscall.Errno {
	return 0
}

func (v *openCodeGitView) configSnapshot(path string) *gitViewFile {
	v.configMu.Lock()
	defer v.configMu.Unlock()
	if file := v.updatedConfigs[path]; file != nil {
		return file
	}
	return v.inputs[path]
}

func (v *openCodeGitView) configDraft(path string) *gitConfigDraft {
	v.configMu.Lock()
	defer v.configMu.Unlock()
	return v.configDrafts[path]
}

func (n *gitViewNode) createConfigDraft(ctx context.Context, path string, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	v := n.view
	v.configMu.Lock()
	defer v.configMu.Unlock()
	if !v.configWritable {
		return nil, nil, 0, unix.EROFS
	}
	if v.configDrafts[path] != nil {
		return nil, nil, 0, unix.EEXIST
	}
	v.configSerial++
	draft := &gitConfigDraft{mode: 0600, inode: 1<<62 | v.configSerial}
	ino := n.NewInode(ctx, draft, fs.StableAttr{Mode: unix.S_IFREG, Ino: draft.inode})
	var attr fuse.AttrOut
	draft.Getattr(ctx, nil, &attr)
	out.Attr = attr.Attr
	v.configDrafts[path] = draft
	return ino, nil, fuse.FOPEN_DIRECT_IO, 0
}

func (v *openCodeGitView) removeConfigDraft(path string) syscall.Errno {
	v.configMu.Lock()
	defer v.configMu.Unlock()
	if v.configDrafts[path] == nil {
		return unix.ENOENT
	}
	delete(v.configDrafts, path)
	return 0
}

func (n *gitViewNode) commitConfigDraft(path, target string) syscall.Errno {
	v := n.view
	v.configMu.Lock()
	defer v.configMu.Unlock()
	draft := v.configDrafts[path]
	if draft == nil || !v.configWritable {
		return unix.EROFS
	}
	file := v.updatedConfigs[target]
	if file == nil {
		file = v.inputs[target]
	}
	draft.mu.Lock()
	defer draft.mu.Unlock()
	parent, err := v.directory(filepath.Dir(target))
	if err != nil {
		return fs.ToErrno(err)
	}
	defer unix.Close(parent)
	if err := publishGitConfig(parent, file.input, draft.data, v.configKey); err != nil {
		return fs.ToErrno(err)
	}
	draft.frozen = true
	delete(v.configDrafts, path)
	input := file.input
	input.Present, input.Content = true, bytes.Clone(draft.data)
	v.configSerial++
	v.updatedConfigs[target] = &gitViewFile{input: input, inode: 1<<62 | v.configSerial}
	return 0
}

type gitConfigPublication struct {
	Boot         *ExecutionBoot
	PID          int
	Birth        string
	Name         string
	ParentDevice uint64
	ParentInode  uint64
	Device       uint64
	Inode        uint64
	Bytes        [sha256.Size]byte
}

type signedGitConfigPublication struct {
	Publication gitConfigPublication
	MAC         string
}

func gitConfigBacking(parent int, name string) ([]byte, uint32, bool, error) {
	fd, err := openGitViewAt(parent, name, unix.O_RDONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, 0600, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return nil, 0, false, err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Uid != uint32(os.Geteuid()) || info.Size > gitConfigLimit {
		return nil, 0, false, unix.EPERM
	}
	data, err := io.ReadAll(io.LimitReader(file, gitConfigLimit+1))
	if len(data) > gitConfigLimit {
		return nil, 0, false, unix.EFBIG
	}
	return data, info.Mode & 0777, true, err
}

func gitConfigSyncDirectory(fd int) error {
	dir, err := openGitViewAt(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	return unix.Fsync(dir)
}

func gitConfigWriteFile(parent int, name string, mode uint32, data []byte) (unix.Stat_t, error) {
	var info unix.Stat_t
	fd, err := openGitViewAt(parent, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
	if err != nil {
		return info, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return info, err
	}
	if err := unix.Fchmod(fd, mode); err != nil {
		return info, err
	}
	if err := file.Sync(); err != nil {
		return info, err
	}
	err = unix.Fstat(fd, &info)
	return info, err
}

func gitConfigOwnsLock(parent int, publication gitConfigPublication) bool {
	var actual unix.Stat_t
	return unix.Fstatat(parent, publication.Name+".lock", &actual, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		actual.Mode&unix.S_IFMT == unix.S_IFREG && actual.Uid == uint32(os.Geteuid()) &&
		uint64(actual.Dev) == publication.Device && actual.Ino == publication.Inode
}

func gitConfigStage(parent int, name string, key string) (string, int, error) {
	scope := gitConfigStagePrefix + workSourceMAC(key, name)[:24] + "-"
	stage := scope + rand.Text()
	if err := unix.Mkdirat(parent, stage, 0700); err != nil {
		return "", -1, err
	}
	fd, err := openGitViewAt(parent, stage, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		_ = unix.Unlinkat(parent, stage, unix.AT_REMOVEDIR)
		return "", -1, err
	}
	return stage, fd, nil
}

func gitConfigDiscardStage(parent, stage int, name string) {
	_ = unix.Unlinkat(stage, "record", 0)
	_ = unix.Unlinkat(stage, "candidate", 0)
	_ = unix.Unlinkat(parent, name, unix.AT_REMOVEDIR)
}

func publishGitConfig(parent int, old openCodeGitLocalInput, data []byte, key string) error {
	name := filepath.Base(old.Path)
	boot := currentExecutionBoot()
	birth, _, err := codexProcessState(os.Getpid())
	if err != nil || !boot.valid() || key == "" {
		return unix.EPERM
	}
	before, mode, present, err := gitConfigBacking(parent, name)
	if err != nil {
		return err
	}
	if present != old.Present || !bytes.Equal(before, old.Content) {
		return unix.ESTALE
	}
	stageName, stage, err := gitConfigStage(parent, name, key)
	if err != nil {
		return err
	}
	defer unix.Close(stage)
	retain := false
	defer func() {
		if !retain {
			gitConfigDiscardStage(parent, stage, stageName)
		}
	}()
	info, err := gitConfigWriteFile(stage, "candidate", mode, data)
	if err != nil {
		return err
	}
	publication := gitConfigPublication{Boot: boot, PID: os.Getpid(), Birth: birth, Name: name,
		ParentDevice: old.ParentDevice, ParentInode: old.ParentInode,
		Device: uint64(info.Dev), Inode: info.Ino, Bytes: sha256.Sum256(data)}
	record, err := json.Marshal(signedGitConfigPublication{Publication: publication, MAC: workSourceMAC(key, publication)})
	if err != nil {
		return err
	}
	if _, err := gitConfigWriteFile(stage, "record", 0600, record); err != nil {
		return err
	}
	if err := unix.Fsync(stage); err != nil {
		return err
	}
	if err := gitConfigSyncDirectory(parent); err != nil {
		return err
	}
	lock := name + ".lock"
	if err := unix.Linkat(stage, "candidate", parent, lock, 0); err != nil {
		return err
	}
	if err := gitConfigSyncDirectory(parent); err != nil {
		retain = true
		return err
	}
	defer func() {
		if !retain && gitConfigOwnsLock(parent, publication) {
			_ = unix.Unlinkat(parent, lock, 0)
			_ = gitConfigSyncDirectory(parent)
		}
	}()
	current, _, present, err := gitConfigBacking(parent, name)
	if err != nil {
		return err
	}
	if present != old.Present || !bytes.Equal(current, old.Content) || !gitConfigOwnsLock(parent, publication) {
		return unix.ESTALE
	}
	if err := unix.Renameat(parent, lock, parent, name); err != nil {
		return err
	}
	retain = true
	if err := gitConfigSyncDirectory(parent); err != nil {
		return err
	}
	retain = false
	return nil
}

// Be available on every verified native restore. A consumed wake can leave
// a Git lock behind even when the next recovery is an explicit idle reopen.
func recoverOpenCodeGitTransactions(cwd, key string) error {
	if key == "" || os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" {
		return nil
	}
	base, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil
	}
	for dir := base; ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, ".git")
		info, err := os.Lstat(path)
		if err == nil {
			proof := &openCodeInputProof{encoder: json.NewEncoder(io.Discard), digest: sha256.New()}
			worktree, common, err := proof.openCodeGitDirectories(path, info)
			if err != nil || proof.verifyNamedInputs() != nil {
				return nil
			}
			stageKey := workSourceMAC(key, "open-code-git-config/v1")
			return errors.Join(recoverOpenCodeGitDirectory(common, "config", stageKey),
				recoverOpenCodeGitDirectory(worktree, "config.worktree", stageKey))
		}
		if !os.IsNotExist(err) || filepath.Dir(dir) == dir {
			return nil
		}
	}
}

func recoverOpenCodeGitDirectory(directory, name, key string) error {
	parent, err := unix.Openat2(unix.AT_FDCWD, directory, &unix.OpenHow{
		Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return nil
	}
	defer unix.Close(parent)
	return recoverGitConfig(parent, name, key)
}

func recoverGitConfig(parent int, name, key string) error {
	if key == "" {
		return nil
	}
	dir, err := openGitViewAt(parent, ".", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	directory := os.NewFile(uintptr(dir), name)
	defer directory.Close()
	scope := gitConfigStagePrefix + workSourceMAC(key, name)[:24] + "-"
	for {
		entries, err := directory.ReadDir(64)
		for _, entry := range entries {
			if entry.IsDir() && strings.HasPrefix(entry.Name(), scope) {
				if err := recoverGitConfigStage(parent, name, entry.Name(), key); err != nil {
					return err
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func recoverGitConfigStage(parent int, name, stageName, key string) error {
	stage, err := openGitViewAt(parent, stageName, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil
	}
	defer unix.Close(stage)
	var info unix.Stat_t
	if unix.Fstat(stage, &info) != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&0777 != 0700 {
		return nil
	}
	data, _, present, err := gitConfigBacking(stage, "record")
	var record signedGitConfigPublication
	if err != nil || !present || len(data) > 4096 || json.Unmarshal(data, &record) != nil {
		return nil
	}
	p := record.Publication
	now := currentExecutionBoot()
	if p.Name != name || p.PID < 2 || !now.valid() || !p.Boot.valid() ||
		!hmac.Equal([]byte(record.MAC), []byte(workSourceMAC(key, p))) {
		return nil
	}
	birth, _, processErr := codexProcessState(p.PID)
	if !p.Boot.restartedOn(now) && (*p.Boot != *now ||
		(processErr == nil && birth == p.Birth) || (processErr != nil && !os.IsNotExist(processErr))) {
		return nil
	}
	var repository, candidate unix.Stat_t
	if unix.Fstat(parent, &repository) != nil || p.ParentDevice != uint64(repository.Dev) || p.ParentInode != repository.Ino ||
		unix.Fstatat(stage, "candidate", &candidate, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		candidate.Mode&unix.S_IFMT != unix.S_IFREG || candidate.Uid != uint32(os.Geteuid()) ||
		uint64(candidate.Dev) != p.Device || candidate.Ino != p.Inode {
		return nil
	}
	content, _, present, err := gitConfigBacking(stage, "candidate")
	if err != nil || !present || sha256.Sum256(content) != p.Bytes {
		return nil
	}
	if gitConfigOwnsLock(parent, p) {
		if err := unix.Unlinkat(parent, name+".lock", 0); err != nil {
			return fmt.Errorf("clear interrupted OpenCode Git configuration lock: %w", err)
		}
		if err := gitConfigSyncDirectory(parent); err != nil {
			return err
		}
	}
	gitConfigDiscardStage(parent, stage, stageName)
	return gitConfigSyncDirectory(parent)
}
