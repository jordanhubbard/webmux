//go:build linux

package httpapi

import (
	"context"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffsource"
	"os"
)

func (s *Server) localHandoffExport(ctx context.Context, node, owner, id string, assert func() error) (plane.HandoffSnapshot, *os.File, error) {
	return handoffsource.OpenExport(ctx, s.sessionCoord.service, node, owner, id, assert)
}
