//go:build linux

package recovery

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/unix"
)

func gitWatchIdentity(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode&unix.S_IFMT == b.Mode&unix.S_IFMT
}

func gitWatchUnchanged(a, b unix.Stat_t) bool {
	return gitWatchIdentity(a, b) && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// Record the backing state observed for normal notifications. If events
// overflow, the next scan can recover changes to the current filesystem.
func (w *openCodeGitWatch) rememberChange(key, name string, current *unix.Stat_t) bool {
	w.dirsMu.Lock()
	defer w.dirsMu.Unlock()
	files := w.seen[key]
	if files == nil {
		files = make(map[string]unix.Stat_t)
		w.seen[key] = files
	}
	previous, known := files[name]
	if current == nil {
		delete(files, name)
		return known
	}
	files[name] = *current
	if current.Mode&unix.S_IFMT == unix.S_IFDIR {
		return !known || !gitWatchIdentity(previous, *current)
	}
	return !known || !gitWatchUnchanged(previous, *current)
}

func (w *openCodeGitWatch) scanDirectory(parent int, dir string) (map[string]unix.Stat_t, error) {
	fd, err := openGitViewAt(parent, ".", unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(fd), "webmux-opencode-watch-directory")
	defer directory.Close()
	files := make(map[string]unix.Stat_t)
	for {
		entries, err := directory.ReadDir(128)
		for _, entry := range entries {
			name := entry.Name()
			if w.view.protected(filepath.Join(dir, name)) {
				continue
			}
			var st unix.Stat_t
			statErr := unix.Fstatat(parent, name, &st, unix.AT_SYMLINK_NOFOLLOW)
			if statErr == nil {
				files[name] = st
			} else if !errors.Is(statErr, unix.ENOENT) {
				return nil, statErr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return files, nil
			}
			return nil, err
		}
	}
}

func (w *openCodeGitWatch) rescan(thread uint32) {
	w.dirsMu.RLock()
	dirs := maps.Clone(w.dirs)
	w.dirsMu.RUnlock()
	keys := slices.Collect(maps.Keys(dirs))
	slices.SortFunc(keys, func(a, b string) int { return len(dirs[a]) - len(dirs[b]) })
	var missing []string
	for _, key := range keys {
		if !w.rescanDirectory(key, thread) {
			missing = append(missing, key)
		}
	}
	// On a cross-parent rename the new parent can be scanned after the
	// old path. An added directory with a known handle rebases its marks.
	for _, key := range missing {
		w.rescanDirectory(key, thread)
	}
}

func (w *openCodeGitWatch) rescanDirectory(key string, thread uint32) bool {
	w.dirsMu.RLock()
	dir, known := w.dirs[key]
	w.dirsMu.RUnlock()
	if !known {
		return true
	}
	parent, err := w.view.directory(dir)
	if err != nil {
		return false
	}
	defer unix.Close(parent)
	actual, err := gitWatchDirectoryKey(parent)
	if err != nil || actual != key {
		return false
	}
	current, err := w.scanDirectory(parent, dir)
	if err != nil {
		return false
	}
	w.dirsMu.Lock()
	if w.dirs[key] != dir {
		w.dirsMu.Unlock()
		return false
	}
	old := w.seen[key]
	w.seen[key] = current
	w.dirsMu.Unlock()

	for name, before := range old {
		if _, present := current[name]; !present {
			w.notifyRemoval(dir, name, thread, before.Mode&unix.S_IFMT == unix.S_IFDIR)
		}
	}
	for name, after := range current {
		before, present := old[name]
		switch after.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			if !present || !gitWatchUnchanged(before, after) {
				w.notifyWrite(dir, name, thread)
			}
		case unix.S_IFDIR:
			if !present || !gitWatchIdentity(before, after) {
				w.rebaseDiscoveredDirectory(parent, dir, name)
				w.notifyDirectory(dir, name, thread)
			}
		}
	}
	return true
}

func (w *openCodeGitWatch) rebaseDiscoveredDirectory(parent int, dir, name string) {
	fd, err := openGitViewAt(parent, name, unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	key, err := gitWatchDirectoryKey(fd)
	if err != nil {
		return
	}
	w.dirsMu.RLock()
	old, known := w.dirs[key]
	w.dirsMu.RUnlock()
	current := filepath.Join(dir, name)
	if known && old != current {
		w.relocateWatchedDirectories(old, current)
	}
}
