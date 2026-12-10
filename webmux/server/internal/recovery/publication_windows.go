//go:build windows

package recovery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func recoveryDirectoryIsNTFS(directory *os.File) (bool, error) {
	var filesystem [32]uint16
	if err := windows.GetVolumeInformationByHandle(windows.Handle(directory.Fd()), nil, 0, nil, nil, nil,
		&filesystem[0], uint32(len(filesystem))); err != nil {
		return false, fmt.Errorf("identify recovery filesystem: %w", err)
	}
	return windows.UTF16ToString(filesystem[:]) == "NTFS", nil
}

func requireAutomaticHostPublication(root *os.Root) error {
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	ntfs, err := recoveryDirectoryIsNTFS(directory)
	if err := errors.Join(err, directory.Close()); err != nil {
		return err
	}
	if !ntfs {
		return errors.New("automatic task recovery requires an NTFS recovery cache on Windows")
	}
	return nil
}

func syncHostPublication(root *os.Root, cachePath, id string, taskPublication bool) (func() error, error) {
	// Preserve root-relative rename. Flush the published file's data/metadata
	// through a GENERIC_WRITE handle after that rename, including unchanged reads
	// after a failed barrier. File.Sync uses FlushFileBuffers on Windows.
	file, err := root.OpenFile("state.json", os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return nil, err
	}
	// Ordinary shell capture keeps its file barrier. Task evidence and
	// consumed actions also require durable directory publication.
	if !taskPublication {
		return nil, nil
	}
	directory, err := root.Open(".")
	if err != nil {
		return nil, fmt.Errorf("open recovery publication directory: %w", err)
	}
	defer directory.Close()
	pinned := windows.Handle(directory.Fd())

	// MS-FSA 2.1.5.7 and Appendix A note 80 describe directory metadata
	// persistence for NTFS. Keep the existing file flush on other filesystems.
	ntfs, err := recoveryDirectoryIsNTFS(directory)
	if err != nil {
		return nil, err
	}
	if !ntfs {
		return nil, nil
	}

	// FILE_WRITE_DATA is FILE_ADD_FILE when opening directories.
	if err := syncWindowsPublicationDirectory(pinned, windows.FILE_WRITE_DATA); err != nil {
		return nil, err
	}
	published, err := directory.Stat()
	if err != nil {
		return nil, fmt.Errorf("verify pinned recovery publication directory: %w", err)
	}
	return func() error {
		return syncWindowsPublicationParents(published, cachePath, id)
	}, nil
}

func syncWindowsPublicationParents(published os.FileInfo, cachePath, id string) error {
	if !filepath.IsAbs(cachePath) {
		return errors.New("invalid recovery cache directory")
	}

	// Windows provisions these folders for the account independently of
	// WebMux. A caller can override the cache path and MkdirAll can create
	// every intermediate directory, so do not stop at the cache itself.
	anchor := filepath.VolumeName(cachePath) + string(filepath.Separator)
	for _, folder := range []*windows.KNOWNFOLDERID{windows.FOLDERID_LocalAppData, windows.FOLDERID_Profile} {
		known, err := windows.KnownFolderPath(folder, 0)
		if err != nil {
			continue
		}
		relative, err := filepath.Rel(known, cachePath)
		if err == nil && filepath.IsLocal(relative) {
			anchor = known
			break
		}
	}
	relative, err := filepath.Rel(anchor, cachePath)
	if err != nil || !filepath.IsLocal(relative) {
		return errors.New("recovery cache is outside the publication anchor")
	}
	root, err := os.OpenRoot(anchor)
	if err != nil {
		return fmt.Errorf("open recovery publication anchor: %w", err)
	}
	ancestors := []*os.Root{root}
	defer func() {
		for i := len(ancestors) - 1; i >= 0; i-- {
			_ = ancestors[i].Close()
		}
	}()
	for _, component := range strings.Split(filepath.Join(relative, "webmux", "recovery"), string(filepath.Separator)) {
		root, err = root.OpenRoot(component)
		if err != nil {
			return fmt.Errorf("open recovery publication ancestor: %w", err)
		}
		ancestors = append(ancestors, root)
	}

	// Each parent is pinned before comparing the leaf reached from that chain
	// with the directory in which the state was just published.
	leaf, err := root.Stat(id)
	if err != nil {
		return fmt.Errorf("verify recovery publication ancestry: %w", err)
	}
	if !os.SameFile(leaf, published) {
		return errors.New("recovery publication directory changed")
	}
	for i := len(ancestors) - 1; i >= 0; i-- {
		parent, err := ancestors[i].Open(".")
		if err != nil {
			return fmt.Errorf("open recovery publication ancestor: %w", err)
		}
		// FILE_APPEND_DATA is FILE_ADD_SUBDIRECTORY on directories.
		flushErr := syncWindowsPublicationDirectory(windows.Handle(parent.Fd()), windows.FILE_APPEND_DATA)
		if err := errors.Join(flushErr, parent.Close()); err != nil {
			return fmt.Errorf("persist recovery publication ancestry: %w", err)
		}
	}
	return nil
}

func syncWindowsPublicationDirectory(pinned windows.Handle, writeAccess uint32) error {
	// Reopen the directory itself by handle. Go's Root.OpenFile rejects O_RDWR
	// on a directory, and resolving root.Name again would lose the pinned path.
	name := windows.NTUnicodeString{}
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: pinned, ObjectName: &name}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	access := windows.FILE_READ_ATTRIBUTES | writeAccess | windows.SYNCHRONIZE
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
