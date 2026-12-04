//go:build windows

package recovery

import (
	"errors"
	"os"
)

func syncHostPublication(root *os.Root) error {
	// Preserve root-relative rename. Flush the published file's data/metadata
	// through a GENERIC_WRITE handle after that rename, including unchanged reads
	// after a failed barrier. File.Sync uses FlushFileBuffers on Windows.
	// This does not establish a directory/ancestor namespace durability contract
	// on Windows: native reboot/power-loss qualification remains required (#912).
	file, err := root.OpenFile("state.json", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
