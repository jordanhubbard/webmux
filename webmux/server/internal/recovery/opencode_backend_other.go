//go:build !linux && !darwin

package recovery

import (
	"context"
	"errors"
	"io"
	"os"
)

var errOpenCodeBackendUnavailable = errors.New("private OpenCode backend is unavailable on this platform")

func launchOpenCodeBackend(string, string, []string, io.Writer, *openCodeBackendLaunch) (*os.File, *os.File, <-chan struct{}, error) {
	return nil, nil, nil, errOpenCodeBackendUnavailable
}

func RunOpenCodeBackend(string, bool, bool) error { return errOpenCodeBackendUnavailable }

func RunOpenCodeSnapshotGuard() error { return errOpenCodeBackendUnavailable }

func reserveOpenCodeWake(Activity, string) error { return errOpenCodeBackendUnavailable }

func openCodePluginProof(string, string, []string, *openCodeGitSystemSelection, ...string) (string, error) {
	return "", errOpenCodeBackendUnavailable
}

func readOpenCodeSnapshotConfig(context.Context, string, bool, map[string]openCodeSnapshotFiles) error {
	return errOpenCodeBackendUnavailable
}

func verifyOpenCodeSnapshotConfig(context.Context, string, bool) error {
	return errOpenCodeBackendUnavailable
}
