//go:build !windows

package recovery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func syncDirectoryFile(directory *os.File) error {
	return errors.Join(directory.Sync(), directory.Close())
}

func requireAutomaticHostPublication(*os.Root) error {
	// The Unix publication path already propagates directory and device errors.
	return nil
}

func syncHostPublication(root *os.Root, _, _ string, _ bool) (func() error, error) {
	if err := syncRecoveryDirectories(root); err != nil {
		return nil, err
	}
	return nil, syncPublicationDevice(root)
}

func syncRecoveryDirectories(root *os.Root) error {
	// Open through the pinned root, not a second resolution of its pathname.
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	if err := syncDirectoryFile(directory); err != nil {
		return fmt.Errorf("persist recovery state directory: %w", err)
	}
	// Any prefix of an overridden cache path may have been created by an
	// earlier initialization whose barrier failed. Flush the entire ancestry
	// before acknowledging even unchanged reads; existence is not durability.
	for name := filepath.Dir(root.Name()); ; name = filepath.Dir(name) {
		directory, err := os.Open(name)
		if err != nil {
			return fmt.Errorf("open recovery directory ancestor: %w", err)
		}
		if err := syncDirectoryFile(directory); err != nil {
			return fmt.Errorf("persist recovery directory ancestor: %w", err)
		}
		if filepath.Dir(name) == name {
			break
		}
	}
	return nil
}
