//go:build linux

package handoffsource

import (
	"context"
	"os"
	"syscall"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

// OpenExport selects only locally retained source provenance. It never pauses,
// seals, stops, launches or reconstructs a stop witness. The ledger already
// contains the independently verified source-stop receipt. The receiver must
// verify the streamed archive against the authenticated snapshot before import.
func OpenExport(ctx context.Context, ledger *plane.Service, node, owner, id string, assert func() error) (plane.HandoffSnapshot, *os.File, error) {
	var out plane.HandoffSnapshot
	if ledger == nil || assert == nil || assert() != nil || ctx.Err() != nil {
		return out, nil, plane.ErrUnauthorized
	}
	task, err := ledger.NativeHandoffTask(node, owner, id)
	if err != nil {
		return out, nil, err
	}
	claims, err := ledger.ManagedExecutions(owner)
	if err != nil {
		return out, nil, err
	}
	var claim plane.ManagedExecution
	for _, c := range claims {
		if c.Thread == task.Spec.NativeSession {
			claim = c
			break
		}
	}
	if task.Handoff == nil || claim.SupervisorID == "" || claim.Domain != task.Handoff.Domain || claim.NativeInstance != task.Spec.NativeIncarnation {
		return out, nil, plane.ErrTaskConflict
	}
	receipt, err := readReceipt(claim.SupervisorDirectory)
	if err != nil {
		return out, nil, err
	}
	out = plane.HandoffSnapshot{Contract: plane.HandoffSnapshotContract, Task: task, Checkpoint: receipt}
	if !out.Valid(node, owner, task.Handoff.Destination.Node, task.Handoff.Destination.Owner) || receipt.Bytes <= 0 || receipt.Bytes > 2<<30 {
		return plane.HandoffSnapshot{}, nil, checkpoint.ErrInvalid
	}
	root, err := os.OpenRoot(claim.SupervisorDirectory)
	if err != nil {
		return out, nil, err
	}
	defer root.Close()
	file, err := root.OpenFile("capsules/"+receipt.SHA256+".tar", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return out, nil, err
	}
	fail := func(e error) (plane.HandoffSnapshot, *os.File, error) {
		file.Close()
		return plane.HandoffSnapshot{}, nil, e
	}
	info, err := file.Stat()
	if err != nil {
		return fail(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) || info.Size() != receipt.Bytes {
		return fail(checkpoint.ErrInvalid)
	}
	if assert() != nil || ctx.Err() != nil {
		return fail(plane.ErrUnauthorized)
	}
	return out, file, nil
}
