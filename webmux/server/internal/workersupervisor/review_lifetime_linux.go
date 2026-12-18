//go:build linux

package workersupervisor

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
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

func emptyReviewLifetime(file *os.File) bool {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1
}

func observeReviewLifetime(root *os.Root) (*os.File, error) {
	file, err := root.OpenFile(reviewLifetimeFile, os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if emptyReviewLifetime(file) {
		if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
			return file, nil
		}
	}
	file.Close()
	return nil, ErrRetained
}

// VerifyDiscardedNativeReview reads the exact retained review launch and its
// durable positive stop receipt. No process or socket absence proves discard.
// It confers no authority to stop, resume, or publish anything.
func VerifyDiscardedNativeReview(directory string, spec executiondomain.Spec, binary string) (Ticket, error) {
	if privateDirectory(directory) != nil || !hexadecimal(binary, 32) || nativeTarget(spec) != filepath.Join(directory, "native.sock") {
		return Ticket{}, ErrRetained
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return Ticket{}, ErrRetained
	}
	defer root.Close()
	file, err := root.OpenFile(reviewLifetimeFile, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return Ticket{}, ErrRetained
	}
	defer file.Close()
	// Read the marker under the lock. Never qualify a review that still has
	// a controller, or one that crossed its publication boundary.
	if unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil || !emptyReviewLifetime(file) {
		return Ticket{}, ErrRetained
	}
	config, err := readRetainedLaunch(root, spec, binary)
	if err != nil || config.InputSocket == "" || !hexadecimal(config.ReviewDiscardSHA, 32) {
		return Ticket{}, ErrRetained
	}
	ticket := Ticket{ID: config.ID, Directory: directory}
	// As with a handoff stop, a rename may have succeeded even when the
	// supervisor could not confirm the directory write. Sync before relying
	// on disk-only readback.
	dir, err := root.Open(".")
	if err != nil {
		return Ticket{}, ErrRetained
	}
	defer dir.Close()
	var state State
	if readPrivate(root, "state.json", &state) != nil || dir.Sync() != nil || !state.verifiedStop(ticket) ||
		state.Phase != "review-discarded" || state.Receipt.Frozen || state.Binding != nil ||
		state.Checkpoint != "" || state.Accounting != "" || !state.InputProxy || state.InputFenced || state.InputDrained {
		return Ticket{}, ErrRetained
	}
	return ticket, nil
}
