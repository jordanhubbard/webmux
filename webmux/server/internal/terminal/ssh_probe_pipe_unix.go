//go:build !windows

package terminal

import "os"

func sshProbePipe() (*os.File, *os.File, error) {
	return os.Pipe()
}
