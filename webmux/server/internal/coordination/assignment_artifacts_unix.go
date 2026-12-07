//go:build !windows

package coordination

import (
	"os"
	"syscall"
)

func openWorkInput(root *os.Root, name string) (*os.File, error) {
	// A racing replacement with a FIFO must fail without waiting for a writer.
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
