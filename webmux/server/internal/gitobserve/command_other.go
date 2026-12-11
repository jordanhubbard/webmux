//go:build !windows

package gitobserve

import (
	"context"
	"os/exec"
)

func startCommand(_ context.Context, command *exec.Cmd, _ bool) (func() error, error) {
	return command.Wait, command.Start()
}
