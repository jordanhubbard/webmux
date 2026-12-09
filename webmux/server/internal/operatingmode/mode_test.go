package operatingmode

import (
	"errors"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestDefaultTerminalPersistenceAndConcurrentEditGuard(t *testing.T) {
	store, err := storage.OpenFS(t.TempDir(), fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(store)
	if err != nil || c.Mode != Terminal {
		t.Fatal("new installation enabled coordinator", err)
	}
	if _, err = os.Stat(store.ConfigPath(Filename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created mode state")
	}
	if _, err = os.Stat(filepath.Join(store.Home, "data", "coordination")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read initialized agent ledger")
	}
	saved, err := Save(store, Coordinator, &c.Revision)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(store)
	if err != nil || loaded != saved {
		t.Fatal("mode did not survive reload", err)
	}
	if _, err = Save(store, Terminal, &c.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("stale edit admitted")
	}
	if _, err = Save(store, Mode("automatic"), nil); err == nil {
		t.Fatal("unknown major mode admitted")
	}
}
