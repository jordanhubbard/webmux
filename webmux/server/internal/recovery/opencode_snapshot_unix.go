//go:build linux || darwin

package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

var errOpenCodeSnapshotConfig = errors.New("OpenCode continuation needs manual review: native snapshot Git configuration could not be verified")

// Stock OpenCode 2.4.1 creates a Git repository for each worktree snapshot.
// Its generated config includes exactly one native file that disables fsmonitor.
const openCodeSnapshotSettingsSHA = "79820899f681267d9d55c947363a9776e34e9958d2f43d648e00bf4350b7fa2a"

var openCodeSnapshotConfig = regexp.MustCompile(
	`^\[core\]\n(?:\t(?:repositoryformatversion = [01]|bare = false|` +
		`(?:filemode|logallrefupdates|ignorecase|precomposeunicode) = (?:true|false)|` +
		`worktree = (?:/[^"\\\r\n]*|"/(?:[^"\\\r\n]|\\["\\tnb])*"))\n)+` +
		`(?:\[extensions\]\n\tobjectformat = sha256\n)?\n\[include\]\n\tpath = opencode\.gitconfig\n$`)

func verifyOpenCodeSnapshotConfig(ctx context.Context, data string, publish bool) error {
	return readOpenCodeSnapshotConfig(ctx, data, publish, nil)
}

func readOpenCodeSnapshotConfig(ctx context.Context, data string, publish bool, snapshots map[string]openCodeSnapshotFiles) error {
	if !publish {
		if count := os.Getenv("GIT_CONFIG_COUNT"); count != "" && count != "0" {
			return errOpenCodeSnapshotConfig
		}
		if os.Getenv("GIT_CONFIG_PARAMETERS") != "" || os.Getenv("GIT_COMMON_DIR") != "" {
			return errOpenCodeSnapshotConfig
		}
	}
	root, err := os.OpenRoot(data)
	if err != nil {
		return errOpenCodeSnapshotConfig
	}
	defer root.Close()
	remaining := 1024
	remainingReferences := maxOpenCodeProofBytes
	remainingRefEntries := 1024
	projects, err := openCodeSnapshotDirectories(root, "snapshot", &remaining)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errOpenCodeSnapshotConfig
	}
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return err
		}
		parent := filepath.Join("snapshot", project.Name())
		repositories, err := openCodeSnapshotDirectories(root, parent, &remaining)
		if err != nil {
			return errOpenCodeSnapshotConfig
		}
		for _, repository := range repositories {
			if err := ctx.Err(); err != nil {
				return err
			}
			path := filepath.Join(parent, repository.Name())
			// An OpenCode snapshot store is a standalone Git repository. Git
			// reads configuration from commondir instead of the checked files
			// when that redirect exists, even with an explicit --git-dir.
			if _, err := root.Lstat(filepath.Join(path, "commondir")); !os.IsNotExist(err) {
				return errOpenCodeSnapshotConfig
			}
			config, err := readOpenCodeSnapshotFile(root, filepath.Join(path, "config"), publish, 4096, openCodeSnapshotConfig.Match)
			if err != nil {
				return errOpenCodeSnapshotConfig
			}
			settings, err := readOpenCodeSnapshotFile(root, filepath.Join(path, "opencode.gitconfig"), publish, 4096, validOpenCodeSnapshotSettings)
			if err != nil {
				return errOpenCodeSnapshotConfig
			}
			if publish || snapshots != nil {
				head, err := readOpenCodeSnapshotFile(root, filepath.Join(path, "HEAD"), publish, 4096, nil)
				if err != nil || len(head) == 0 {
					return errOpenCodeSnapshotConfig
				}
				// Keep the packed reference table with the configuration selected
				// before backend startup. Its absence is also significant.
				refs, err := readOpenCodeSnapshotFile(root, filepath.Join(path, "packed-refs"), publish, remainingReferences, nil)
				if err != nil && !os.IsNotExist(err) {
					return errOpenCodeSnapshotConfig
				}
				remainingReferences -= len(refs)
				loose := make(map[string][]byte)
				if err := captureOpenCodeLooseRefs(ctx, root, filepath.Join(path, "refs"), "", loose,
					&remainingRefEntries, &remainingReferences, publish); err != nil && !os.IsNotExist(err) {
					return errOpenCodeSnapshotConfig
				}
				if snapshots != nil {
					snapshots[path] = openCodeSnapshotFiles{
						Config: string(config), Settings: string(settings), Head: string(head), PackedRefs: refs, LooseRefs: loose,
					}
				}
			}
			if publish && syncOpenCodeSnapshotDirectory(root, path) != nil {
				return errOpenCodeSnapshotConfig
			}
		}
		if publish && syncOpenCodeSnapshotDirectory(root, parent) != nil {
			return errOpenCodeSnapshotConfig
		}
	}
	if publish && syncOpenCodeSnapshotDirectory(root, "snapshot") != nil {
		return errOpenCodeSnapshotConfig
	}
	return ctx.Err()
}

// Walk each directory through an open root. A substituted directory or a
// symbolic link cannot redirect a later lookup out of the captured tree.
func captureOpenCodeLooseRefs(ctx context.Context, root *os.Root, name, prefix string, files map[string][]byte, entriesLeft, bytesLeft *int, publish bool) error {
	before, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !before.IsDir() {
		return errOpenCodeSnapshotConfig
	}
	child, err := root.OpenRoot(name)
	if err != nil {
		return errOpenCodeSnapshotConfig
	}
	defer child.Close()
	dir, err := child.Open(".")
	if err != nil {
		return errOpenCodeSnapshotConfig
	}
	defer dir.Close()
	opened, err := dir.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return errOpenCodeSnapshotConfig
	}
	entries, err := dir.ReadDir(*entriesLeft + 1)
	if err != nil && err != io.EOF || len(entries) > *entriesLeft {
		return errOpenCodeSnapshotConfig
	}
	*entriesLeft -= len(entries)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(prefix, entry.Name())
		if !fs.ValidPath(path) {
			return errOpenCodeSnapshotConfig
		}
		if entry.IsDir() {
			if err := captureOpenCodeLooseRefs(ctx, child, entry.Name(), path, files, entriesLeft, bytesLeft, publish); err != nil {
				return errOpenCodeSnapshotConfig
			}
			continue
		}
		data, err := readOpenCodeSnapshotFile(child, entry.Name(), publish, min(4096, *bytesLeft), nil)
		if err != nil {
			return errOpenCodeSnapshotConfig
		}
		*bytesLeft -= len(data)
		files[path] = data
	}
	if publish && syncDirectoryFile(dir) != nil {
		return errOpenCodeSnapshotConfig
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(opened, after) || !opened.ModTime().Equal(after.ModTime()) {
		return errOpenCodeSnapshotConfig
	}
	return nil
}

func validOpenCodeSnapshotSettings(settings []byte) bool {
	digest := sha256.Sum256(settings)
	return hex.EncodeToString(digest[:]) == openCodeSnapshotSettingsSHA
}

func syncOpenCodeSnapshotDirectory(root *os.Root, path string) error {
	dir, err := root.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return syncDirectoryFile(dir)
}

func openCodeSnapshotDirectories(root *os.Root, path string, remaining *int) ([]os.DirEntry, error) {
	dir, err := root.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(*remaining + 1)
	if err != nil && err != io.EOF || len(entries) > *remaining {
		return nil, errOpenCodeSnapshotConfig
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return nil, errOpenCodeSnapshotConfig
		}
	}
	*remaining -= len(entries)
	return entries, nil
}

func readOpenCodeSnapshotFile(root *os.Root, path string, publish bool, limit int, valid func([]byte) bool) ([]byte, error) {
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, errOpenCodeSnapshotConfig
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil || int64(len(data)) != info.Size() || valid != nil && !valid(data) {
		return nil, errOpenCodeSnapshotConfig
	}
	if publish {
		if err := file.Sync(); err != nil {
			return nil, err
		}
		if err := syncPublicationFileDevice(file); err != nil {
			return nil, err
		}
	}
	after, err := root.Lstat(path)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return nil, errOpenCodeSnapshotConfig
	}
	return data, nil
}
