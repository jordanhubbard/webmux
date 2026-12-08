package handoffcheckpoint

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// SelectedRollout locates one canonical native session anchor without reading
// unrelated histories. Capture separately validates its full content and path.

func SelectedRollout(ctx context.Context, home, thread string) (string, error) {
	var found string
	count := 0
	err := filepath.WalkDir(filepath.Join(home, "sessions"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		count++
		if count > 65536 {
			return ErrLimit
		}
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), "rollout-") && strings.HasSuffix(entry.Name(), "-"+thread+".jsonl") {
			if found != "" {
				return ErrChanged
			}
			relative, e := filepath.Rel(home, path)
			if e != nil {
				return e
			}
			found = filepath.ToSlash(relative)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if found == "" {
		return "", errors.New("selected native rollout unavailable")
	}
	return found, nil
}
