//go:build !linux

package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"os"
)

func (*Server) observeHandoffReceiver(context.Context, string, plane.DestinationHandoff, func() error) (plane.HandoffReceiverSnapshot, error) {
	return plane.HandoffReceiverSnapshot{}, errCodexUnavailable
}

func (*Server) localHandoffResultExport(context.Context, string, plane.DestinationHandoff, func() error) (plane.HandoffFinalSnapshot, *os.File, error) {
	return plane.HandoffFinalSnapshot{}, nil, errCodexUnavailable
}
