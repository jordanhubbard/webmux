package recovery

import (
	"context"
	"errors"
	"os"
)

type codexGoalPublication struct {
	root  *os.Root
	files []codexGoalFile
}

type codexGoalFile struct {
	name string
	file *os.File
	info os.FileInfo
}

// Pin the database and its WAL before opening the SQLite snapshot. Shared
// memory is a SQLite index, not committed goal evidence. A rollback journal
// means the store is outside the WAL or clean database cases we can publish.
func pinCodexGoalPublication(home string, database os.FileInfo) (*codexGoalPublication, error) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	store := &codexGoalPublication{root: root}
	for _, name := range []string{"goals_1.sqlite", "goals_1.sqlite-wal", "goals_1.sqlite-journal"} {
		info, err := root.Lstat(name)
		if os.IsNotExist(err) && name != "goals_1.sqlite" {
			store.files = append(store.files, codexGoalFile{name: name})
			continue
		}
		if err != nil || !info.Mode().IsRegular() || name == "goals_1.sqlite-journal" ||
			name == "goals_1.sqlite" && !os.SameFile(database, info) {
			store.close()
			return nil, errors.New("native goal store cannot be pinned for publication")
		}
		file, err := root.Open(name)
		if err != nil {
			store.close()
			return nil, err
		}
		store.files = append(store.files, codexGoalFile{name, file, info})
		pinned, err := file.Stat()
		if err != nil || !sameGoalFile(info, pinned) {
			store.close()
			return nil, errors.New("native goal file changed while opening it")
		}
	}
	return store, nil
}

func (s *codexGoalPublication) close() {
	for _, entry := range s.files {
		if entry.file != nil {
			_ = entry.file.Close()
		}
	}
	_ = s.root.Close()
}

func (s *codexGoalPublication) sync(ctx context.Context) error {
	for _, entry := range s.files {
		if entry.file != nil {
			if err := syncNativeJournal(ctx, s.root, entry.name, entry.file, entry.info); err != nil {
				return err
			}
		}
	}
	return s.verify()
}

func (s *codexGoalPublication) verify() error {
	current, err := os.OpenRoot(s.root.Name())
	if err != nil {
		return err
	}
	defer current.Close()
	pinned, err := s.root.Stat(".")
	if err != nil {
		return err
	}
	linked, err := current.Stat(".")
	if err != nil || !os.SameFile(pinned, linked) {
		return errors.New("native goal store directory changed during publication")
	}
	for _, entry := range s.files {
		info, err := current.Lstat(entry.name)
		if entry.file == nil && os.IsNotExist(err) {
			continue
		}
		if err != nil || entry.file == nil || !sameGoalFile(entry.info, info) {
			return errors.New("native goal files changed during publication")
		}
	}
	return nil
}

func sameGoalFile(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}
