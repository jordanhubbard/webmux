package handoffcheckpoint

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CheckSelfContainedGit rejects known unsupported source layouts before lease
// acquisition or native pause. Full capture still checks every entry and its
// bounds at the frozen checkpoint; this read is not capture or stop evidence.
func CheckSelfContainedGit(directory string) error {
	if !filepath.IsAbs(directory) || filepath.Clean(directory) != directory {
		return ErrUnsupported
	}
	real, err := filepath.EvalSymlinks(directory)
	if err != nil || real != directory {
		return ErrUnsupported
	}
	git, err := os.Lstat(filepath.Join(directory, ".git"))
	if err != nil || !git.IsDir() || git.Mode()&os.ModeSymlink != 0 {
		return ErrUnsupported
	}
	for _, name := range []string{"commondir", "objects/info/alternates", "objects/info/http-alternates"} {
		_, err := os.Lstat(filepath.Join(directory, ".git", filepath.FromSlash(name)))
		if !os.IsNotExist(err) {
			return ErrUnsupported
		}
	}
	return nil
}

// PreflightWorkspace refuses currently unsupported entries and workspace size
// before pausing work. It includes ignored and untracked entries, reads metadata
// only, and creates no files. A live workspace may change afterward; frozen
// capture still repeats all checks and hashes contents. Native history and
// capsule framing also consume capacity and are checked during capture.
func PreflightWorkspace(ctx context.Context, directory string, limits Limits) error {
	if !platformSupported {
		return ErrUnsupported
	}
	if err := CheckSelfContainedGit(directory); err != nil {
		return err
	}
	l, err := limits.normalized()
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	if err = checkSourceMetadata(info, l.FileBytes); err != nil {
		return err
	}
	seen := map[string]bool{}
	var total int64
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		key := strings.ToLower(name)
		if !validName(name) || seen[key] {
			return ErrUnsupported
		}
		if len(seen) >= l.Entries {
			return ErrLimit
		}
		seen[key] = true
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err = checkSourceMetadata(info, l.FileBytes); err != nil {
			return err
		}
		if !info.IsDir() {
			if info.Size() > l.Bytes-total {
				return ErrLimit
			}
			total += info.Size()
		}
		return nil
	})
}
