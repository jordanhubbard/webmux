//go:build !linux

package recovery

import (
	"errors"
	"os"
	"os/exec"
)

var errOpenCodeSnapshotIsolation = errors.New("OpenCode snapshot Git protection is unavailable on this platform")

func sealOpenCodeSnapshotLaunch(*openCodeSnapshotLaunch) (*os.File, error) {
	return nil, errOpenCodeSnapshotIsolation
}

func protectOpenCodeSnapshotGit(*exec.Cmd) (*exec.Cmd, func(), error) {
	return nil, nil, errOpenCodeSnapshotIsolation
}

func RunOpenCodeSnapshotGit([]string) error { return errOpenCodeSnapshotIsolation }
