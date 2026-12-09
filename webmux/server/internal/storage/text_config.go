package storage

import (
	"errors"
	"io"
	"os"
)

// Names are fixed internal configuration filenames, never client-supplied paths.
func (s *Store) ReadTextConfig(name string, limit int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return readTextConfig(s.ConfigPath(name), limit)
}

func (s *Store) UpdateTextConfig(name string, limit int, initial string, change func(string) (string, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := readTextConfig(s.ConfigPath(name), limit)
	if errors.Is(err, os.ErrNotExist) {
		current, err = initial, nil
	}
	if err != nil {
		return err
	}
	next, err := change(current)
	if err != nil {
		return err
	}
	if len(next) > limit {
		return errors.New("text configuration exceeds its size limit")
	}
	if err = writeConfigBytes(s.ConfigPath(name), []byte(next)); err != nil {
		return err
	}
	s.advanceConfigSnapshotLocked(name)
	return nil
}

func readTextConfig(name string, limit int) (string, error) {
	if limit < 1 || limit > 1<<20 {
		return "", errors.New("invalid text configuration limit")
	}
	if err := PrivatePath(name, 0600); err != nil {
		return "", err
	}
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("text configuration must be a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return "", err
	}
	if len(raw) > limit {
		return "", errors.New("text configuration exceeds its size limit")
	}
	return string(raw), nil
}
