//go:build windows

package recovery

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func syncHostPublication(root *os.Root) error {
	// Preserve root-relative rename. Flush the published file's data/metadata
	// through a GENERIC_WRITE handle after that rename, including unchanged reads
	// after a failed barrier. File.Sync uses FlushFileBuffers on Windows.
	file, err := root.OpenFile("state.json", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	return syncWindowsPublicationDirectory(root)
}

func syncWindowsPublicationDirectory(root *os.Root) error {
	directory, err := root.Open(".")
	if err != nil {
		return fmt.Errorf("open recovery publication directory: %w", err)
	}
	defer directory.Close()
	pinned := windows.Handle(directory.Fd())

	// MS-FSA 2.1.5.7 and Appendix A note 80 describe directory metadata
	// persistence for NTFS. Keep the existing file flush on other filesystems.
	var filesystem [32]uint16
	if err := windows.GetVolumeInformationByHandle(pinned, nil, 0, nil, nil, nil,
		&filesystem[0], uint32(len(filesystem))); err != nil {
		return fmt.Errorf("identify recovery filesystem: %w", err)
	}
	if windows.UTF16ToString(filesystem[:]) != "NTFS" {
		return nil
	}

	// Reopen the directory itself by handle. Go's Root.OpenFile rejects O_RDWR
	// on a directory, and resolving root.Name again would lose the pinned path.
	name := windows.NTUnicodeString{}
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: pinned, ObjectName: &name}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	// FILE_WRITE_DATA is FILE_ADD_FILE when opening directories.
	const access = windows.FILE_READ_ATTRIBUTES | windows.FILE_WRITE_DATA | windows.SYNCHRONIZE
	const options = windows.FILE_DIRECTORY_FILE | windows.FILE_OPEN_REPARSE_POINT | windows.FILE_SYNCHRONOUS_IO_NONALERT
	var writable windows.Handle
	var status windows.IO_STATUS_BLOCK
	if err := windows.NtCreateFile(&writable, access, &attributes, &status, nil, 0, share, windows.FILE_OPEN, options, 0, 0); err != nil {
		return fmt.Errorf("reopen recovery publication directory: %w", err)
	}
	flushErr := windows.FlushFileBuffers(writable)
	closeErr := windows.CloseHandle(writable)
	if err := errors.Join(flushErr, closeErr); err != nil {
		return fmt.Errorf("persist recovery publication directory: %w", err)
	}
	return nil
}
