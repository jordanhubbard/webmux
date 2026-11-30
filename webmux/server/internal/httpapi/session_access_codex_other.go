//go:build !unix

package httpapi

import "context"

func openCodexCatalog(context.Context, codexRuntimeProfile) (codexCatalog, error) {
	return nil, errCodexUnavailable
}
