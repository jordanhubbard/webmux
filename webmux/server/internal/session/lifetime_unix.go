//go:build !windows

package session

import (
	"errors"
	"os"
	"syscall"
)

func processID() int { return os.Getpid() }

func currentProcessStarted() string { return processStartTicks(os.Getpid()) }

func observeProcess(pid int) ProcessObservation {
	observed := ProcessObservation{BootID: currentBootID()}
	if pid <= 0 {
		return observed
	}
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return observed
	}
	observed.Alive = true
	observed.StartedAt = processStartTicks(pid)
	return observed
}
