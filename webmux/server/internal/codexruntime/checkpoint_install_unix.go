//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

func installCheckpointRollout(ctx context.Context, home string, c checkpoint.Continuation, assert func() error) (string, error) {
	if assert() == nil && ctx.Err() == nil && protectedPath(home) {
		destination, err := filepath.EvalSymlinks(home)
		if err != nil {
			return "", err
		}
		origin, err := filepath.EvalSymlinks(c.Imported.Directory)
		if err != nil {
			return "", err
		}
		if destination == origin || strings.HasPrefix(destination, origin+string(os.PathSeparator)) || strings.HasPrefix(origin, destination+string(os.PathSeparator)) {
			return "", ErrNotAuthorized
		}
		if c.RolloutBytes < 1 || c.RolloutBytes > 64<<20 || !safeText(c.Rollout, 2048) {
			return "", ErrNotAuthorized
		}
		root, err := os.OpenRoot(destination)
		if err != nil {
			return "", err
		}
		defer root.Close()
		parts := strings.Split(c.Rollout, "/")
		if len(parts) != 5 || parts[0] != "sessions" || filepath.ToSlash(filepath.Clean(c.Rollout)) != c.Rollout {
			return "", ErrNotAuthorized
		}
		prefix := ""
		for _, part := range parts[:4] {
			if part == "" || part == "." || part == ".." {
				return "", ErrNotAuthorized
			}
			prefix = filepath.Join(prefix, part)
			if err = root.Mkdir(prefix, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
			info, e := root.Lstat(prefix)
			if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0022 != 0 {
				return "", ErrNotAuthorized
			}
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || stat.Uid != uint32(os.Geteuid()) {
				return "", ErrNotAuthorized
			}
			parent, e := root.Open(filepath.Dir(prefix))
			if e != nil {
				return "", e
			}
			e = parent.Sync()
			parent.Close()
			if e != nil {
				return "", e
			}
		}
		inputRoot, err := os.OpenRoot(c.Imported.Context)
		if err != nil {
			return "", err
		}
		defer inputRoot.Close()
		input, err := inputRoot.OpenFile("rollout.jsonl", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return "", err
		}
		defer input.Close()
		info, err := input.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != c.RolloutBytes {
			return "", ErrNotAuthorized
		}
		if assert() != nil || ctx.Err() != nil {
			return "", ErrNotAuthorized
		}
		output, err := root.OpenFile(filepath.FromSlash(c.Rollout), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
		if err != nil {
			return "", err
		}
		defer output.Close() // Partial/uncertain copies are retained, never overwritten.
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(output, hash), io.LimitReader(input, c.RolloutBytes+1))
		if err != nil || n != c.RolloutBytes || hex.EncodeToString(hash.Sum(nil)) != c.RolloutSHA256 || assert() != nil || ctx.Err() != nil {
			return "", ErrTaskUnavailable
		}
		if err = output.Sync(); err != nil {
			return "", err
		}
		parent, err := root.Open(filepath.Dir(filepath.FromSlash(c.Rollout)))
		if err != nil {
			return "", err
		}
		defer parent.Close()
		if err = parent.Sync(); err != nil {
			return "", err
		}
		return filepath.Join(destination, filepath.FromSlash(c.Rollout)), nil
	}
	return "", ErrNotAuthorized
}
