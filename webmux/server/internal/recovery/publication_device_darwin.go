//go:build darwin

package recovery

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func syncPublicationDevice(root *os.Root) error {
	// Flush the drive cache after the directory barriers, including metadata.
	file, err := root.OpenFile("state.json", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	_, err = unix.FcntlInt(file.Fd(), unix.F_FULLFSYNC, 0)
	return errors.Join(err, file.Close())
}
