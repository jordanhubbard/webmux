//go:build !darwin

package recovery

import "errors"

var errOpenCodeCatalogMount = errors.New("read-only OpenCode catalog mounts are unavailable on this platform")

func mountOpenCodeCatalog([]byte) (string, func(), error) {
	return "", nil, errOpenCodeCatalogMount
}

func RunOpenCodeCatalogGuard() error { return errOpenCodeCatalogMount }
