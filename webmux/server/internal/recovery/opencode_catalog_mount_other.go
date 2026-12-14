//go:build !darwin

package recovery

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

var errOpenCodeCatalogMount = errors.New("read-only OpenCode catalog mounts are unavailable on this platform")

func mountOpenCodeCatalog([]byte) (string, func(), error) {
	return "", nil, errOpenCodeCatalogMount
}

func RunOpenCodeCatalogGuard(...string) error { return errOpenCodeCatalogMount }

func prepareOpenCodeExecutable(ctx context.Context, expected *NativeExecutable) (*os.File, func(), error) {
	file, err := sealOpenCodeExecutable(ctx, expected)
	return file, func() {
		if file != nil {
			_ = file.Close()
		}
	}, err
}

func pinMountedOpenCodeCommand(*exec.Cmd, *os.File) error { return errOpenCodeCatalogMount }

func RunMountedOpenCodeCommand([]string) error { return errOpenCodeCatalogMount }

func openCodeExecutableVolume(*os.File) bool { return false }
