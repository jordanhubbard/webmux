//go:build linux

package recovery

import (
	"context"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"golang.org/x/sys/unix"
)

// The view exposes the captured Git inputs while ordinary repository operations
// still act on the original filesystem. Protected directories are verified
// through descriptors before a backing operation can run.
type openCodeGitView struct {
	root    *gitViewNode
	backing *os.File
	device  uint64
	inode   uint64
	parents map[string]openCodeLocalInput
	inputs  map[string]*gitViewFile
	watch   *openCodeGitWatch

	configMu       sync.Mutex
	configWritable bool
	configSerial   uint64
	configKey      string
	configDrafts   map[string]*gitConfigDraft
	updatedConfigs map[string]*gitViewFile
}

type gitViewFile struct {
	fs.Inode
	input openCodeLocalInput
	inode uint64
	view  *openCodeGitView
	path  string
}

func (f *gitViewFile) mode() uint32 {
	if f.input.Directory {
		return unix.S_IFDIR | 0555
	}
	mode := uint32(unix.S_IFREG | 0444)
	if f.input.ExecuteMode != nil {
		mode |= *f.input.ExecuteMode
	}
	return mode
}

func (f *gitViewFile) Readdir(context.Context) (fs.DirStream, syscall.Errno) {
	var entries []fuse.DirEntry
	if f.view != nil && f.input.Directory && !f.input.Empty {
		for path, child := range f.view.inputs {
			if filepath.Dir(path) == f.path && child.input.Present {
				entries = append(entries, fuse.DirEntry{Name: filepath.Base(path), Mode: child.mode(), Ino: child.inode})
			}
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	}
	return fs.NewListDirStream(entries), 0
}

func (f *gitViewFile) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if f.view == nil || !f.input.Directory || f.input.Empty {
		return nil, unix.ENOENT
	}
	return f.view.lookupInput(ctx, &f.Inode, filepath.Join(f.path, name), out)
}

func (v *openCodeGitView) lookupInput(ctx context.Context, parent *fs.Inode, path string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	file := v.configSnapshot(path)
	if file == nil || !file.input.Present {
		return nil, unix.ENOENT
	}
	var attr fuse.AttrOut
	file.Getattr(ctx, nil, &attr)
	out.Attr = attr.Attr
	node := &gitViewFile{input: file.input, inode: file.inode, view: v, path: path}
	return parent.NewInode(ctx, node, fs.StableAttr{Mode: file.mode(), Ino: file.inode}), 0
}

func (f *gitViewFile) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	out.Mode = f.mode()
	out.Size = uint64(len(f.input.Content))
	out.Nlink = 1
	out.Ino = f.inode
	out.Owner = fuse.Owner{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())}
	return 0
}

func (f *gitViewFile) Open(_ context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if flags&(unix.O_ACCMODE|unix.O_TRUNC) != unix.O_RDONLY {
		return nil, 0, unix.EROFS
	}
	return nil, fuse.FOPEN_DIRECT_IO, 0
}

func (f *gitViewFile) Read(_ context.Context, _ fs.FileHandle, dst []byte, offset int64) (fuse.ReadResult, syscall.Errno) {
	data := f.input.Content
	if offset < 0 {
		return nil, unix.EINVAL
	}
	if offset >= int64(len(data)) {
		return fuse.ReadResultData(nil), 0
	}
	return fuse.ReadResultData(data[offset:min(offset+int64(len(dst)), int64(len(data)))]), 0
}

func (f *gitViewFile) Setattr(context.Context, fs.FileHandle, *fuse.SetAttrIn, *fuse.AttrOut) syscall.Errno {
	return unix.EROFS
}

func newOpenCodeGitView(source string, inputs []openCodeLocalInput) (*openCodeGitView, error) {
	fd, err := unix.Open(source, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	v := &openCodeGitView{
		backing:        os.NewFile(uintptr(fd), source),
		parents:        make(map[string]openCodeLocalInput),
		inputs:         make(map[string]*gitViewFile),
		configDrafts:   make(map[string]*gitConfigDraft),
		updatedConfigs: make(map[string]*gitViewFile),
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		v.backing.Close()
		return nil, err
	}
	v.device, v.inode = uint64(st.Dev), st.Ino
	v.root = &gitViewNode{view: v}
	for i, input := range inputs {
		relative, err := filepath.Rel(source, input.Path)
		if err != nil || relative == "." || !filepath.IsLocal(relative) || !input.matchesLaunchFiles() {
			v.backing.Close()
			return nil, errOpenCodeStartupChanged
		}
		v.parents[filepath.Dir(relative)] = input
		v.inputs[relative] = &gitViewFile{input: input, inode: 1<<63 | uint64(i+1)}
	}
	for parent := range v.parents {
		fd, err := v.directory(parent)
		if err != nil {
			v.backing.Close()
			return nil, errOpenCodeStartupChanged
		}
		unix.Close(fd)
	}
	return v, nil
}

func (v *openCodeGitView) mount(target string) (*fuse.Server, error) {
	watch, err := newOpenCodeGitWatch(v)
	if err != nil {
		return nil, err
	}
	v.watch = watch
	zero := time.Duration(0)
	server, err := fs.Mount(target, v.root, &fs.Options{
		AttrTimeout: &zero, EntryTimeout: &zero, NegativeTimeout: &zero,
		RootStableAttr: &fs.StableAttr{Ino: v.inode},
		MountOptions:   fuse.MountOptions{FsName: "webmux-opencode", Name: "webmux-opencode", Options: []string{"default_permissions"}},
	})
	if err != nil {
		watch.close()
		return nil, err
	}
	if err := watch.start(target); err != nil {
		watch.close()
		_ = server.Unmount()
		return nil, err
	}
	return server, nil
}

func openGitViewAt(parent int, leaf string, flags, mode uint64) (int, error) {
	return unix.Openat2(parent, leaf, &unix.OpenHow{
		Flags: flags | unix.O_CLOEXEC,
		Mode:  mode, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
}

func (v *openCodeGitView) verifyDirectory(fd int, path string) error {
	if saved, ok := v.parents[path]; ok {
		var actual unix.Stat_t
		if err := unix.Fstat(fd, &actual); err != nil {
			return err
		}
		if uint64(actual.Dev) != saved.ParentDevice || actual.Ino != saved.ParentInode {
			return unix.ESTALE
		}
	}
	return nil
}

func (v *openCodeGitView) directory(path string) (int, error) {
	const flags = unix.O_PATH | unix.O_DIRECTORY
	backing, err := v.backing.SyscallConn()
	if err != nil {
		return -1, err
	}
	var fd int
	var openErr error
	// A namespace can still deliver FUSE requests after the public mount is
	// detached. Hold the backing file open until the kernel duplicates it.
	if err := backing.Control(func(root uintptr) {
		fd, openErr = openGitViewAt(int(root), ".", flags, 0)
	}); err != nil {
		return -1, err
	}
	if openErr != nil {
		return -1, openErr
	}
	prefix := "."
	if err := v.verifyDirectory(fd, prefix); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if path == "." {
		return fd, nil
	}
	for _, name := range strings.Split(path, "/") {
		next, err := openGitViewAt(fd, name, flags, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
		prefix = filepath.Join(prefix, name)
		if err := v.verifyDirectory(fd, prefix); err != nil {
			unix.Close(fd)
			return -1, err
		}
	}
	return fd, nil
}

// Git writes configuration through its sibling lock before renaming it over
// the input. Keep that transaction outside the sealed view as well.
func (v *openCodeGitView) configLock(path string) bool {
	config, ok := strings.CutSuffix(path, ".lock")
	if !ok {
		return false
	}
	switch filepath.Base(config) {
	case "config", "config.worktree":
		input := v.inputs[config]
		return input != nil && input.input.GitConfig
	default:
		return false
	}
}

// Prevent operations on an ancestor from replacing a protected directory or
// exposing an input under a different name within the view.
func (v *openCodeGitView) protected(path string) bool {
	if v.inputs[path] != nil || v.configLock(path) || v.configStage(path) {
		return true
	}
	for parent := range v.parents {
		if path == parent || strings.HasPrefix(parent, path+"/") {
			return true
		}
	}
	return false
}

func (v *openCodeGitView) configStage(path string) bool {
	_, parent := v.parents[filepath.Dir(path)]
	return parent && strings.HasPrefix(filepath.Base(path), gitConfigStagePrefix)
}

type gitViewNode struct {
	fs.Inode
	view *openCodeGitView
}

func (n *gitViewNode) path() string {
	return filepath.Clean(n.Path(&n.view.root.Inode))
}

func (n *gitViewNode) open(flags, mode uint64) (int, error) {
	path := n.path()
	parent, err := n.view.directory(filepath.Dir(path))
	if err != nil {
		return -1, err
	}
	defer unix.Close(parent)
	fd, err := openGitViewAt(parent, filepath.Base(path), flags, mode)
	if err != nil {
		return -1, err
	}
	if err := n.view.verifyDirectory(fd, path); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func (n *gitViewNode) child(ctx context.Context, fd int, attr *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return nil, fs.ToErrno(err)
	}
	generation := uint64(1)
	var extended unix.Statx_t
	if unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &extended) == nil &&
		extended.Mask&unix.STATX_BTIME != 0 {
		generation = max(1, uint64(extended.Btime.Sec)*1e9+uint64(extended.Btime.Nsec))
	}
	attr.FromStat(&st)
	inode := st.Ino ^ bits.RotateLeft64(uint64(st.Dev)^n.view.device, 32)
	return n.NewInode(ctx, &gitViewNode{view: n.view}, fs.StableAttr{Mode: st.Mode, Ino: inode, Gen: generation}), 0
}

func (n *gitViewNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	parent, err := n.view.directory(n.path())
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	defer unix.Close(parent)
	path := filepath.Join(n.path(), name)
	if n.view.configLock(path) {
		if draft := n.view.configDraft(path); draft != nil {
			var attr fuse.AttrOut
			draft.Getattr(ctx, nil, &attr)
			out.Attr = attr.Attr
			return &draft.Inode, 0
		}
		return nil, unix.ENOENT
	}
	if n.view.configStage(path) {
		return nil, unix.ENOENT
	}
	if watch := n.view.watch; watch != nil {
		if request := watch.notification(ctx); request != nil && request.path == path && request.createDirectory {
			return nil, unix.ENOENT
		}
		if request := watch.notification(ctx); request != nil && request.remove != 0 && request.path == path {
			if n.view.protected(path) || !gitViewIsAbsent(parent, name) {
				return nil, unix.ENOENT
			}
			node := &gitViewRemovedEntry{watch: watch, request: request}
			var attr fuse.AttrOut
			node.Getattr(ctx, nil, &attr)
			out.Attr = attr.Attr
			return n.NewInode(ctx, node, fs.StableAttr{Mode: request.remove}), 0
		}
		_ = watch.observe(parent, n.path())
	}
	if n.view.inputs[path] != nil {
		return n.view.lookupInput(ctx, &n.Inode, path, out)
	}
	fd, err := openGitViewAt(parent, name, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	defer unix.Close(fd)
	if err := n.view.verifyDirectory(fd, path); err != nil {
		return nil, fs.ToErrno(err)
	}
	return n.child(ctx, fd, out)
}

func (n *gitViewNode) Getattr(ctx context.Context, file fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	if existing, ok := file.(fs.FileGetattrer); ok {
		return existing.Getattr(ctx, out)
	}
	fd, err := n.open(unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fs.ToErrno(err)
	}
	defer unix.Close(fd)
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return fs.ToErrno(err)
	}
	out.FromStat(&st)
	return 0
}

func (n *gitViewNode) Setattr(ctx context.Context, file fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if existing, ok := file.(fs.FileSetattrer); ok {
		return existing.Setattr(ctx, in, out)
	}
	flags := uint64(unix.O_PATH | unix.O_NOFOLLOW)
	size, truncate := in.GetSize()
	if truncate {
		flags = unix.O_WRONLY
	}
	fd, err := n.open(flags, 0)
	if err != nil {
		return fs.ToErrno(err)
	}
	defer unix.Close(fd)
	if mode, ok := in.GetMode(); ok {
		if err := unix.Fchmodat(fd, "", mode, unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return fs.ToErrno(err)
		}
	}
	uid, changeUID := in.GetUID()
	gid, changeGID := in.GetGID()
	if changeUID || changeGID {
		user, group := -1, -1
		if changeUID {
			user = int(uid)
		}
		if changeGID {
			group = int(gid)
		}
		if err := unix.Fchownat(fd, "", user, group, unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return fs.ToErrno(err)
		}
	}
	if truncate {
		if err := unix.Ftruncate(fd, int64(size)); err != nil {
			return fs.ToErrno(err)
		}
	}
	atime, setATime := in.GetATime()
	mtime, setMTime := in.GetMTime()
	if setATime || setMTime {
		times := []unix.Timespec{{Nsec: unix.UTIME_OMIT}, {Nsec: unix.UTIME_OMIT}}
		if setATime {
			times[0] = unix.NsecToTimespec(atime.UnixNano())
		}
		if setMTime {
			times[1] = unix.NsecToTimespec(mtime.UnixNano())
		}
		if err := unix.UtimesNanoAt(fd, "", times, unix.AT_EMPTY_PATH|unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return fs.ToErrno(err)
		}
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return fs.ToErrno(err)
	}
	out.FromStat(&st)
	return 0
}

func (n *gitViewNode) Statfs(_ context.Context, out *fuse.StatfsOut) syscall.Errno {
	fd, err := n.open(unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fs.ToErrno(err)
	}
	defer unix.Close(fd)
	var st syscall.Statfs_t
	if err := syscall.Fstatfs(fd, &st); err != nil {
		return fs.ToErrno(err)
	}
	out.FromStatfsT(&st)
	return 0
}

func (n *gitViewNode) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if watch := n.view.watch; watch != nil {
		if event := watch.notification(ctx); event != nil && event.remove == 0 && !event.createDirectory && event.path == n.path() {
			return gitViewNotificationHandle{}, fuse.FOPEN_DIRECT_IO, 0
		}
	}
	fd, err := n.open(uint64(flags&^(unix.O_APPEND|fuse.FMODE_EXEC)), 0)
	if err != nil {
		return nil, 0, fs.ToErrno(err)
	}
	return fs.NewLoopbackFile(fd), 0, 0
}

func (n *gitViewNode) Create(ctx context.Context, name string, flags, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	path := filepath.Join(n.path(), name)
	if n.view.configLock(path) {
		return n.createConfigDraft(ctx, path, out)
	}
	if n.view.protected(path) {
		return nil, nil, 0, unix.EROFS
	}
	parent, err := n.view.directory(n.path())
	if err != nil {
		return nil, nil, 0, fs.ToErrno(err)
	}
	defer unix.Close(parent)
	fd, err := openGitViewAt(parent, name, uint64(flags&^(unix.O_APPEND|fuse.FMODE_EXEC)|unix.O_CREAT), uint64(mode&07777))
	if err != nil {
		return nil, nil, 0, fs.ToErrno(err)
	}
	child, errno := n.child(ctx, fd, out)
	if errno != 0 {
		unix.Close(fd)
		return nil, nil, 0, errno
	}
	return child, fs.NewLoopbackFile(fd), 0, 0
}

func (n *gitViewNode) Readlink(context.Context) ([]byte, syscall.Errno) {
	fd, err := n.open(unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	defer unix.Close(fd)
	out := make([]byte, unix.PathMax)
	length, err := unix.Readlinkat(fd, "", out)
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	return out[:length], 0
}

func (n *gitViewNode) Readdir(context.Context) (fs.DirStream, syscall.Errno) {
	parent, err := n.view.directory(n.path())
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	defer unix.Close(parent)
	if n.view.watch != nil {
		_ = n.view.watch.observe(parent, n.path())
	}
	fd, err := openGitViewAt(parent, ".", unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	stream, errno := fs.NewLoopbackDirStreamFd(fd)
	if errno != 0 {
		unix.Close(fd)
		return nil, errno
	}
	defer stream.Close()
	path := n.path()
	var entries []fuse.DirEntry
	for stream.HasNext() {
		entry, errno := stream.Next()
		if errno != 0 {
			return nil, errno
		}
		entryPath := filepath.Join(path, entry.Name)
		if n.view.inputs[entryPath] == nil && !n.view.configLock(entryPath) && !n.view.configStage(entryPath) {
			entries = append(entries, entry)
		}
	}
	for name := range n.view.inputs {
		if filepath.Dir(name) != path {
			continue
		}
		file := n.view.configSnapshot(name)
		if file.input.Present {
			entries = append(entries, fuse.DirEntry{Name: filepath.Base(name), Mode: file.mode(), Ino: file.inode})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return fs.NewListDirStream(entries), 0
}

func (n *gitViewNode) Rename(_ context.Context, name string, dst fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	target, ok := dst.(*gitViewNode)
	if !ok || target.view != n.view {
		return unix.EXDEV
	}
	sourcePath, targetPath := filepath.Join(n.path(), name), filepath.Join(target.path(), newName)
	if flags == 0 && sourcePath == targetPath+".lock" && n.view.configLock(sourcePath) {
		return n.commitConfigDraft(sourcePath, targetPath)
	}
	if n.view.protected(sourcePath) || n.view.protected(targetPath) {
		return unix.EROFS
	}
	sourceFD, err := n.view.directory(n.path())
	if err != nil {
		return fs.ToErrno(err)
	}
	defer unix.Close(sourceFD)
	targetFD, err := n.view.directory(target.path())
	if err != nil {
		return fs.ToErrno(err)
	}
	defer unix.Close(targetFD)
	return fs.ToErrno(unix.Renameat2(sourceFD, name, targetFD, newName, uint(flags)))
}

func (n *gitViewNode) Unlink(ctx context.Context, name string) syscall.Errno {
	return n.remove(ctx, name, 0)
}

func (n *gitViewNode) Rmdir(ctx context.Context, name string) syscall.Errno {
	return n.remove(ctx, name, unix.AT_REMOVEDIR)
}

func (n *gitViewNode) remove(ctx context.Context, name string, flags int) syscall.Errno {
	path := filepath.Join(n.path(), name)
	if flags == 0 && n.view.configLock(path) {
		return n.view.removeConfigDraft(path)
	}
	if n.view.protected(path) {
		return unix.EROFS
	}
	fd, err := n.view.directory(n.path())
	if err != nil {
		return fs.ToErrno(err)
	}
	defer unix.Close(fd)
	if watch := n.view.watch; watch != nil {
		if event := watch.notification(ctx); event != nil {
			mode := uint32(unix.S_IFREG)
			if flags == unix.AT_REMOVEDIR {
				mode = unix.S_IFDIR
			}
			if event.path == path && event.remove == mode && gitViewIsAbsent(fd, name) {
				return 0
			}
			return unix.ENOENT
		}
		if event := watch.request.Load(); event != nil && event.remove != 0 && event.path == path {
			return unix.EAGAIN
		}
	}
	return fs.ToErrno(unix.Unlinkat(fd, name, flags))
}

func (n *gitViewNode) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if watch := n.view.watch; watch != nil {
		if event := watch.notification(ctx); event != nil {
			path := filepath.Join(n.path(), name)
			if !event.createDirectory || event.path != path || n.view.protected(path) {
				return nil, unix.ENOENT
			}
			fd, err := n.view.directory(path)
			if err != nil {
				return nil, fs.ToErrno(err)
			}
			defer unix.Close(fd)
			return n.child(ctx, fd, out)
		}
	}
	return n.createEntry(ctx, name, out, func(parent int) error { return unix.Mkdirat(parent, name, mode) })
}

func (n *gitViewNode) Symlink(ctx context.Context, target, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	return n.createEntry(ctx, name, out, func(parent int) error { return unix.Symlinkat(target, parent, name) })
}

func (n *gitViewNode) Link(ctx context.Context, target fs.InodeEmbedder, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	other, ok := target.(*gitViewNode)
	if !ok || other.view != n.view || n.view.protected(other.path()) {
		return nil, unix.EROFS
	}
	fd, err := other.open(unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	defer unix.Close(fd)
	return n.createEntry(ctx, name, out, func(parent int) error {
		return unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd), parent, name, unix.AT_SYMLINK_FOLLOW)
	})
}

func (n *gitViewNode) createEntry(ctx context.Context, name string, out *fuse.EntryOut, create func(int) error) (*fs.Inode, syscall.Errno) {
	if n.view.protected(filepath.Join(n.path(), name)) {
		return nil, unix.EROFS
	}
	parent, err := n.view.directory(n.path())
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	defer unix.Close(parent)
	if err := create(parent); err != nil {
		return nil, fs.ToErrno(err)
	}
	child, err := openGitViewAt(parent, name, unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fs.ToErrno(err)
	}
	defer unix.Close(child)
	return n.child(ctx, child, out)
}
