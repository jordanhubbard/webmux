//go:build windows

package recovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Publish only a journal whose parsed file and pathname still agree. The
// writable reopen is tied to the parsed handle and never writes journal data.
func syncNativeJournal(ctx context.Context, root *os.Root, name string, file *os.File, observed os.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	parent := filepath.Dir(name)
	for component := parent; component != "."; component = filepath.Dir(component) {
		info, err := root.Lstat(component)
		if err != nil || !info.IsDir() {
			return errors.New("native journal directory is unavailable")
		}
	}
	directory, err := root.Open(parent)
	if err != nil {
		return err
	}
	defer directory.Close()
	ntfs, err := recoveryDirectoryIsNTFS(directory)
	if err != nil {
		return err
	}
	if !ntfs {
		return errors.New("native journal publication requires NTFS on Windows")
	}
	if err := syncReopenedWindowsFile(windows.Handle(file.Fd()), windows.GENERIC_WRITE, windows.FILE_NON_DIRECTORY_FILE); err != nil {
		return fmt.Errorf("persist the verified native journal file: %w", err)
	}
	if err := syncWindowsPublicationDirectory(windows.Handle(directory.Fd()), windows.FILE_WRITE_DATA); err != nil {
		return err
	}
	pinnedParent, err := directory.Stat()
	if err != nil {
		return err
	}
	if err := syncWindowsPublicationParents(pinnedParent, filepath.Join(root.Name(), parent)); err != nil {
		return err
	}

	published, err := os.OpenRoot(root.Name())
	if err != nil {
		return err
	}
	defer published.Close()
	pinnedRoot, err := root.Stat(".")
	if err != nil {
		return err
	}
	currentRoot, err := published.Stat(".")
	if err != nil || !os.SameFile(pinnedRoot, currentRoot) {
		return errors.New("native journal root changed during publication")
	}
	currentParent, err := published.Lstat(parent)
	if err != nil || !os.SameFile(pinnedParent, currentParent) {
		return errors.New("native journal directory changed during publication")
	}
	current, err := published.Lstat(name)
	if err != nil || !os.SameFile(observed, current) || observed.Size() != current.Size() || !observed.ModTime().Equal(current.ModTime()) {
		return errors.New("native journal changed during publication")
	}
	return ctx.Err()
}
