//go:build !linux

package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"os"
)

func (*Server) localHandoffExport(context.Context, string, string, string, func() error) (plane.HandoffSnapshot, *os.File, error) {
	return plane.HandoffSnapshot{}, nil, errCodexUnavailable
}
