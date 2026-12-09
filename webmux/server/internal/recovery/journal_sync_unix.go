//go:build linux || darwin

package recovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// syncNativeJournal orders the provider's exact evidence before publication of
// the host checkpoint. The open file is the one whose bytes were parsed.
func syncNativeJournal(ctx context.Context, root *os.Root, name string, file *os.File, observed os.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	type ancestor struct {
		name string
		info os.FileInfo
	}
	var ancestors []ancestor
	for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
		info, err := root.Lstat(parent)
		if err != nil || !info.IsDir() {
			return errors.New("native journal directory is unavailable")
		}
		directory, err := root.Open(parent)
		if err != nil {
			return err
		}
		pinned, err := directory.Stat()
		if err != nil || !os.SameFile(info, pinned) {
			_ = directory.Close()
			return errors.New("native journal directory changed")
		}
		if err := syncDirectoryFile(directory); err != nil {
			return err
		}
		ancestors = append(ancestors, ancestor{parent, pinned})
	}
	if err := syncRecoveryDirectories(root); err != nil {
		return err
	}

	if err := syncPublicationFileDevice(file); err != nil {
		return err
	}

	// Reopen the root by name to catch a rename or replacement of the root or
	// one of its ancestors. All descendant checks stay confined to that root.
	published, err := os.OpenRoot(root.Name())
	if err != nil {
		return err
	}
	defer published.Close()
	pinned, err := root.Stat(".")
	if err != nil {
		return err
	}
	current, err := published.Stat(".")
	if err != nil || !os.SameFile(pinned, current) {
		return errors.New("native journal root changed")
	}
	for _, parent := range ancestors {
		current, err := published.Lstat(parent.name)
		if err != nil || !os.SameFile(parent.info, current) {
			return errors.New("native journal directory changed")
		}
	}
	current, err = published.Lstat(name)
	if err != nil || !os.SameFile(observed, current) || observed.Size() != current.Size() || !observed.ModTime().Equal(current.ModTime()) {
		return errors.New("native journal changed during publication")
	}
	return ctx.Err()
}
