//go:build !linux

package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func (*Server) observeHandoffSteeringNative(context.Context, string, plane.DestinationHandoff, func() error) (plane.HandoffNativeObservation, error) {
	return plane.HandoffNativeObservation{}, errCodexUnavailable
}
func (*Server) readHandoffSteeringReceipt(context.Context, string, plane.DestinationHandoff, handoffSteeringRequest, func() error) (nativeSteeringReadback, error) {
	return nativeSteeringReadback{}, errCodexUnavailable
}
