//go:build linux || darwin

package recovery

import (
	"context"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type openCodePublicationFile struct {
	file *os.File
	info os.FileInfo
	name string
}

type openCodePublication struct {
	root  *os.Root
	files []openCodePublicationFile
}

func openOpenCodePublication(store string, before os.FileInfo, walPresent bool) (*openCodePublication, error) {
	root, err := os.OpenRoot(filepath.Dir(store))
	if err != nil {
		return nil, err
	}
	barrier := &openCodePublication{root: root}
	name := filepath.Base(store)
	names := []string{name}
	if walPresent {
		// Flush SQLite's persistent WAL before the database it supplements.
		names = []string{name + "-wal", name}
	}
	for _, entry := range names {
		file, err := root.OpenFile(entry, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			barrier.close()
			return nil, err
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || entry == name && !os.SameFile(before, info) {
			_ = file.Close()
			barrier.close()
			return nil, errOpenCodeStorePublication
		}
		barrier.files = append(barrier.files, openCodePublicationFile{file, info, entry})
	}
	return barrier, nil
}

func (b *openCodePublication) close() {
	for _, entry := range b.files {
		_ = entry.file.Close()
	}
	_ = b.root.Close()
}

func (b *openCodePublication) sync(ctx context.Context) error {
	// This runs within the SQLite read transaction. Keep its snapshot pinned
	// until the named database and WAL are durable, and reject changed files.
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := b.checkFiles(); err != nil {
		return err
	}
	for _, entry := range b.files {
		if err := entry.file.Sync(); err != nil {
			return err
		}
	}
	if err := syncRecoveryDirectories(b.root); err != nil {
		return err
	}
	for _, entry := range b.files {
		if err := syncPublicationFileDevice(entry.file); err != nil {
			return err
		}
	}
	if err := b.checkFiles(); err != nil {
		return err
	}
	return ctx.Err()
}

func (b *openCodePublication) checkFiles() error {
	directory, err := b.root.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Stat(b.root.Name())
	if err != nil || !os.SameFile(directory, current) {
		return errOpenCodeStorePublication
	}
	for _, entry := range b.files {
		info, err := b.root.Lstat(entry.name)
		if err != nil || !os.SameFile(entry.info, info) || info.Size() != entry.info.Size() || !info.ModTime().Equal(entry.info.ModTime()) {
			return errOpenCodeStorePublication
		}
	}
	// A newly created WAL may contain part of this snapshot. A rollback
	// journal is outside the publication witness, so defer while it exists.
	name := b.files[len(b.files)-1].name
	absent := []string{name + "-journal"}
	if len(b.files) == 1 {
		absent = append(absent, name+"-wal")
	}
	for _, sidecar := range absent {
		if _, err := b.root.Lstat(sidecar); !os.IsNotExist(err) {
			return errOpenCodeStorePublication
		}
	}
	return nil
}
