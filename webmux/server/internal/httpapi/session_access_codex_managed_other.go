//go:build !linux

package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

func (*Server) restoreManagedCodex(context.Context, plane.ManagedExecution, string, func() error) (*codexManagedBinding, error) {
	return nil, errCodexUnavailable
}
