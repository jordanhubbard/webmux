//go:build linux

package handoffresult

import (
	"context"
	"os"
	"reflect"
	"syscall"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

// OpenExport requires a journaled result and independently retained final-stop
// evidence. This read path cannot start capture, seal, stop or native inference.
func OpenExport(ctx context.Context, r plane.DestinationHandoff, assert func() error) (plane.HandoffFinalSnapshot, *os.File, error) {
	var empty plane.HandoffFinalSnapshot
	if r.Final == nil || r.Claim == nil || (r.State != "result-sealed" && r.State != "closed") || !r.Final.Valid(r.Source) {
		return empty, nil, plane.ErrTaskConflict
	}
	final, err := Observe(ctx, workersupervisor.Ticket{ID: r.Claim.SupervisorID, Directory: r.Claim.SupervisorDirectory}, r.Source, assert)
	if err != nil {
		return empty, nil, err
	}
	if !reflect.DeepEqual(final.Result, r.Final.Result) || final.Capsule.Receipt != r.Final.Capsule {
		return empty, nil, plane.ErrTaskConflict
	}
	root, err := os.OpenRoot(r.Claim.SupervisorDirectory)
	if err != nil {
		return empty, nil, err
	}
	defer root.Close()
	file, err := root.OpenFile("capsules/"+final.Capsule.Receipt.SHA256+".tar", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return empty, nil, err
	}
	fail := func(err error) (plane.HandoffFinalSnapshot, *os.File, error) { file.Close(); return empty, nil, err }
	info, err := file.Stat()
	if err != nil {
		return fail(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) || info.Size() != final.Capsule.Receipt.Bytes {
		return fail(checkpoint.ErrInvalid)
	}
	if assert() != nil || ctx.Err() != nil {
		return fail(plane.ErrUnauthorized)
	}
	return *r.Final, file, nil
}
