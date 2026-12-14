package storage

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrServerHomeInUse = errors.New("another WebMux server is using this home")

// OpenServerFS acquires exclusive controller ownership before opening the store.
// Hold the returned closer until the API and all recovery workers have shut down.
func OpenServerFS(home string, defaults fs.FS) (*Store, io.Closer, error) {
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, nil, err
	}
	if err := PrivatePath(home, 0700); err != nil {
		return nil, nil, err
	}
	lock := filepath.Join(home, ".server.lock")
	if _, err := originalPrivateFile(lock, 0); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	file, err := os.OpenFile(lock, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, nil, err
	}
	store, err := openOwnedServerStore(home, defaults, lock, file)
	if err != nil {
		_ = file.Close()
		return nil, nil, err
	}
	return store, file, nil
}

func openOwnedServerStore(home string, defaults fs.FS, lock string, file *os.File) (*Store, error) {
	locked, err := tryLockStateFile(file)
	if err != nil {
		return nil, err
	}
	if !locked {
		return nil, ErrServerHomeInUse
	}
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	current, err := originalPrivateFile(lock, 0)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(opened, current) || !originalPrivate(opened) {
		return nil, errors.New("the WebMux server home lock changed while opening")
	}
	return OpenFS(home, defaults)
}
