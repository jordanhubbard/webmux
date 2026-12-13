//go:build linux

package recovery

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"golang.org/x/sys/unix"
)

// A watched host directory supplies changes made outside the FUSE view. A
// change originating in this process already generated a VFS event in the
// view, so do not report it twice.
type openCodeGitWatch struct {
	view    *openCodeGitView
	queue   *os.File
	mount   *os.File
	dirsMu  sync.RWMutex
	dirs    map[string]string
	request atomic.Pointer[gitViewNotification]
	done    chan struct{}
}

type gitViewNotification struct {
	thread uint32
	path   string
}

const (
	gitViewNotificationIoctl = 0x5701
	gitViewCloseMask         = unix.FAN_CLOSE_WRITE | unix.FAN_MOVED_TO
	gitViewWatchMask         = gitViewCloseMask | unix.FAN_RENAME | unix.FAN_ONDIR | unix.FAN_EVENT_ON_CHILD
	gitViewEventHeader       = 24
)

func newOpenCodeGitWatch(view *openCodeGitView) (*openCodeGitWatch, error) {
	fd, err := unix.FanotifyInit(unix.FAN_CLOEXEC|unix.FAN_NONBLOCK|unix.FAN_REPORT_DFID_NAME, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	watch := &openCodeGitWatch{view: view, queue: os.NewFile(uintptr(fd), "webmux-opencode-git-watch"), dirs: make(map[string]string)}
	if err := watch.observe(int(view.backing.Fd()), "."); err != nil {
		watch.queue.Close()
		return nil, err
	}
	return watch, nil
}

func gitWatchDirectoryKey(fd int) (string, error) {
	var st unix.Statfs_t
	if err := unix.Fstatfs(fd, &st); err != nil {
		return "", fmt.Errorf("stat watched filesystem: %w", err)
	}
	handle, _, err := unix.NameToHandleAt(fd, "", unix.AT_EMPTY_PATH)
	if err != nil {
		return "", fmt.Errorf("identify watched directory: %w", err)
	}
	order := binary.NativeEndian
	data := make([]byte, 0, 16+handle.Size())
	data = order.AppendUint32(data, uint32(st.Fsid.Val[0]))
	data = order.AppendUint32(data, uint32(st.Fsid.Val[1]))
	data = order.AppendUint32(data, uint32(handle.Size()))
	data = order.AppendUint32(data, uint32(handle.Type()))
	data = append(data, handle.Bytes()...)
	return string(data), nil
}

func (w *openCodeGitWatch) observe(fd int, dir string) error {
	key, err := gitWatchDirectoryKey(fd)
	if err != nil {
		return err
	}

	w.dirsMu.Lock()
	defer w.dirsMu.Unlock()
	if w.dirs[key] == dir {
		return nil
	}
	connection, err := w.queue.SyscallConn()
	if err != nil {
		return err
	}
	var markErr error
	if err := connection.Control(func(queue uintptr) {
		markErr = unix.FanotifyMark(int(queue), unix.FAN_MARK_ADD|unix.FAN_MARK_ONLYDIR,
			gitViewWatchMask, unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd))
	}); err != nil {
		return err
	}
	if markErr != nil {
		return fmt.Errorf("mark watched directory: %w", markErr)
	}
	w.dirs[key] = dir
	return nil
}

func (w *openCodeGitWatch) start(path string) error {
	mount, err := os.Open(path)
	if err != nil {
		return err
	}
	w.mount = mount
	w.done = make(chan struct{})
	go w.serve()
	return nil
}

func (w *openCodeGitWatch) close() {
	w.queue.Close()
	if w.done != nil {
		<-w.done
		w.mount.Close()
	}
}

func (w *openCodeGitWatch) serve() {
	defer close(w.done)
	// The FUSE caller PID is the thread that made the VFS request.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	thread := uint32(unix.Gettid())
	var buf [32768]byte
	for {
		n, err := w.queue.Read(buf[:])
		if err != nil {
			return
		}
		batch := buf[:n]
		for len(batch) >= gitViewEventHeader {
			size := int(binary.NativeEndian.Uint32(batch))
			header := int(binary.NativeEndian.Uint16(batch[6:]))
			if size > len(batch) || header < gitViewEventHeader || header > size {
				break
			}
			mask := binary.NativeEndian.Uint64(batch[8:])
			pid := binary.NativeEndian.Uint32(batch[20:])
			if pid != uint32(os.Getpid()) {
				switch {
				case mask&(unix.FAN_RENAME|unix.FAN_ONDIR) == unix.FAN_RENAME|unix.FAN_ONDIR:
					w.movedDirectory(batch[header:size])
				case mask&gitViewCloseMask != 0 && mask&unix.FAN_ONDIR == 0:
					w.changed(batch[header:size], thread)
				}
			}
			batch = batch[size:]
		}
	}
}

type gitWatchName struct {
	kind byte
	key  string
	name string
	size int
}

func readGitWatchName(info []byte) gitWatchName {
	// The named event record carries a filesystem ID, directory handle
	// and null-terminated name. A rename can carry two such records.
	if len(info) < 20 {
		return gitWatchName{}
	}
	record := int(binary.NativeEndian.Uint16(info[2:]))
	handle := int(binary.NativeEndian.Uint32(info[12:]))
	if record > len(info) || record <= 20 || handle <= 0 || handle >= record-20 {
		return gitWatchName{}
	}
	name, _, ok := bytes.Cut(info[20+handle:record], []byte{0})
	base := string(name)
	if !ok || base == "" || base == "." || base == ".." || filepath.Base(base) != base {
		return gitWatchName{}
	}
	return gitWatchName{kind: info[0], key: string(info[4 : 20+handle]), name: base, size: record}
}

func (w *openCodeGitWatch) movedDirectory(info []byte) {
	var oldName, newName gitWatchName
	for len(info) > 0 {
		name := readGitWatchName(info)
		if name.size == 0 {
			return
		}
		switch name.kind {
		case unix.FAN_EVENT_INFO_TYPE_OLD_DFID_NAME:
			oldName = name
		case unix.FAN_EVENT_INFO_TYPE_NEW_DFID_NAME:
			newName = name
		}
		info = info[name.size:]
	}
	w.dirsMu.RLock()
	oldParent, oldKnown := w.dirs[oldName.key]
	newParent, newKnown := w.dirs[newName.key]
	if !oldKnown || !newKnown {
		w.dirsMu.RUnlock()
		return
	}
	oldPath := filepath.Join(oldParent, oldName.name)
	newPath := filepath.Join(newParent, newName.name)
	if w.view.protected(oldPath) || w.view.protected(newPath) {
		w.dirsMu.RUnlock()
		return
	}
	moved := make(map[string]string)
	for key, path := range w.dirs {
		if path == oldPath || strings.HasPrefix(path, oldPath+"/") {
			moved[key] = path
		}
	}
	w.dirsMu.RUnlock()
	for key, path := range moved {
		destination := newPath + strings.TrimPrefix(path, oldPath)
		fd, err := w.view.directory(destination)
		if err != nil {
			continue
		}
		actual, err := gitWatchDirectoryKey(fd)
		unix.Close(fd)
		if err != nil || actual != key {
			continue
		}
		w.dirsMu.Lock()
		if w.dirs[key] == path {
			w.dirs[key] = destination
		}
		w.dirsMu.Unlock()
	}
}

func (w *openCodeGitWatch) changed(info []byte, thread uint32) {
	event := readGitWatchName(info)
	if event.kind != unix.FAN_EVENT_INFO_TYPE_DFID_NAME {
		return
	}
	w.dirsMu.RLock()
	dir, known := w.dirs[event.key]
	w.dirsMu.RUnlock()
	if !known {
		return
	}
	base := event.name
	path := filepath.Join(dir, base)
	if w.view.protected(path) {
		return
	}
	parent, err := w.view.directory(dir)
	if err != nil {
		return
	}
	defer unix.Close(parent)
	actual, err := gitWatchDirectoryKey(parent)
	if err != nil || actual != event.key {
		return
	}
	var st unix.Stat_t
	if err := unix.Fstatat(parent, base, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return
	}

	// Events are inode-based. The retained mount descriptor continues to
	// address the same FUSE inodes after the host path has been detached.
	w.request.Store(&gitViewNotification{thread: thread, path: path})
	defer w.request.Store(nil)
	fd, err := openGitViewAt(int(w.mount.Fd()), path, unix.O_WRONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	// Verify the synthetic handle before issuing the write. A failed
	// handoff must never turn into a write to the backing file.
	if err := unix.IoctlSetInt(fd, gitViewNotificationIoctl, 0); err == nil {
		_, _ = unix.Write(fd, []byte{0})
	}
}

func (w *openCodeGitWatch) isNotification(ctx context.Context, path string) bool {
	request := w.request.Load()
	if request == nil || request.path != path {
		return false
	}
	caller, ok := fuse.FromContext(ctx)
	return ok && caller.Pid == request.thread
}

type gitViewNotificationHandle struct{}

func (gitViewNotificationHandle) Write(_ context.Context, data []byte, _ int64) (uint32, syscall.Errno) {
	return uint32(len(data)), 0
}

func (n *gitViewNode) Ioctl(ctx context.Context, f fs.FileHandle, command uint32, arg uint64, input, output []byte) (int32, syscall.Errno) {
	if command == gitViewNotificationIoctl {
		if _, ok := f.(gitViewNotificationHandle); ok {
			return 0, 0
		}
		return 0, unix.ENOTTY
	}
	if file, ok := f.(fs.FileIoctler); ok {
		return file.Ioctl(ctx, command, arg, input, output)
	}
	return 0, unix.ENOTTY
}
