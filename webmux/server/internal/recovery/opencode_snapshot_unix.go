//go:build linux || darwin

package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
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
			if err := checkOpenCodeSnapshotFile(root, filepath.Join(path, "config"), publish, openCodeSnapshotConfig.Match); err != nil {
				return errOpenCodeSnapshotConfig
			}
			if err := checkOpenCodeSnapshotFile(root, filepath.Join(path, "opencode.gitconfig"), publish, validOpenCodeSnapshotSettings); err != nil {
				return errOpenCodeSnapshotConfig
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

func checkOpenCodeSnapshotFile(root *os.Root, path string, publish bool, valid func([]byte) bool) error {
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	const limit = 4096
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return errOpenCodeSnapshotConfig
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) != info.Size() || !valid(data) {
		return errOpenCodeSnapshotConfig
	}
	if publish {
		if err := file.Sync(); err != nil {
			return err
		}
		if err := syncPublicationFileDevice(file); err != nil {
			return err
		}
	}
	after, err := root.Lstat(path)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return errOpenCodeSnapshotConfig
	}
	return nil
}
