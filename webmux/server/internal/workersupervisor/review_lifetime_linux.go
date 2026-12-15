//go:build linux

package workersupervisor

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

const reviewLifetimeFile = "review-owner.lock"

// ReviewLifetime pins the controller's exclusive lock while it prepares a
// replacement. The supervisor can acquire the lock after the controller exits.
type ReviewLifetime struct{ file *os.File }

func HoldReviewLifetime(directory string) (*ReviewLifetime, error) {
	if err := privateDirectory(directory); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(directory, reviewLifetimeFile), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, err
	}
	return &ReviewLifetime{file: file}, nil
}

func (r *ReviewLifetime) Close() error { return r.file.Close() }

// BeginPublication records the boundary before the controller attempts its
// ownership transaction. A nonempty record conservatively retains the worker.
func (r *ReviewLifetime) BeginPublication() error {
	if _, err := r.file.WriteAt([]byte{1}, 0); err != nil {
		return err
	}
	return r.file.Sync()
}

func observeReviewLifetime(root *os.Root) (*os.File, error) {
	file, err := root.OpenFile(reviewLifetimeFile, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() == 0 {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if ok && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1 {
			if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
				return file, nil
			}
		}
	}
	file.Close()
	return nil, ErrRetained
}
