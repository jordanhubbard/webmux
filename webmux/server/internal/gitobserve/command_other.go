//go:build !windows

package gitobserve

import (
	"context"
	"os/exec"
)

func startCommand(_ context.Context, command *exec.Cmd, _ bool, _ *Event) (func() error, error) {
	return command.Wait, command.Start()
}
