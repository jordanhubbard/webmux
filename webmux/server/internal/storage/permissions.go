package storage

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// PrivatePath repairs a service-owned path, refusing other owners and substituted
// links. Directory links need operator reconciliation. Regular config symlinks
// are preserved only when their targets are already private and service-owned.
func PrivatePath(name string, mode fs.FileMode) error { return privatePath(name, mode) }

func secureHome(home string) error {
	for _, dir := range []string{"", "config", "config/tls", "data", "data/sessions", "data/events", "data/evaluator", "logs", "logs/sessions"} {
		name := filepath.Join(home, dir)
		if err := os.MkdirAll(name, 0700); err != nil {
			return err
		}
		if err := PrivatePath(name, 0700); err != nil {
			return fmt.Errorf("protect WebMux directory %s: %w", dir, err)
		}
	}
	count := 0
	return filepath.WalkDir(filepath.Join(home, "config"), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		count++
		if count > 10000 {
			return fmt.Errorf("configuration inventory exceeds safety bound")
		}
		mode := fs.FileMode(0600)
		if entry.IsDir() {
			mode = 0700
		}
		if err := PrivatePath(name, mode); err != nil {
			return fmt.Errorf("protect WebMux configuration %s: %w", entry.Name(), err)
		}
		return nil
	})
}
