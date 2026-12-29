//go:build !linux

package recovery

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

var errOpenCodeSnapshotIsolation = errors.New("OpenCode snapshot Git protection is unavailable on this platform")

func sealOpenCodeSnapshotLaunch(*openCodeSnapshotLaunch) (*os.File, error) {
	return nil, errOpenCodeSnapshotIsolation
}

func protectOpenCodeLaunch(*exec.Cmd, *os.File) (*exec.Cmd, func(), *openCodeSnapshotAdmission, error) {
	return nil, nil, nil, errOpenCodeSnapshotIsolation
}

func startVerifiedOpenCodeViewer(*exec.Cmd, *os.File, *openCodeSnapshotLaunch, func() error) (*exec.Cmd, <-chan error, func(), error) {
	return nil, nil, nil, errOpenCodeSnapshotIsolation
}

func RunOpenCodeViewerStart(string, []string) error { return errOpenCodeSnapshotIsolation }

func sealOpenCodeExecutable(context.Context, *NativeExecutable) (*os.File, error) {
	return nil, nil
}

func readSealedOpenCodeExecutable(uintptr) (*os.File, error) {
	return nil, errOpenCodeSnapshotIsolation
}

func RunOpenCodeSnapshotGit([]string) error { return errOpenCodeSnapshotIsolation }

func RunOpenCodeSnapshotStart(string, []string) error { return errOpenCodeSnapshotIsolation }

func RunOpenCodeGitView() error { return errOpenCodeSnapshotIsolation }

func recoverOpenCodeGitTransactions(string, string) error { return nil }
