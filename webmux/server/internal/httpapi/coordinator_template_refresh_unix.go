//go:build unix

package httpapi

import (
	"context"
	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
)

func refreshManagedCoordinationTemplate(ctx context.Context, socket, home, directory, helper string, permit func() error) (bool, error) {
	return native.RefreshManagedCoordinationTemplate(ctx, socket, home, directory, helper, permit)
}
