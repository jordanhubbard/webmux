//go:build !linux

package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func (*Server) observeHandoffReceiver(context.Context, string, plane.DestinationHandoff, func() error) (plane.HandoffReceiverSnapshot, error) {
	return plane.HandoffReceiverSnapshot{}, errCodexUnavailable
}
