package session

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestRetainedLogInventoryOwnershipPaginationAndConfinement(t *testing.T) {
	b, store, _ := fixture(t)
	s := create(t, b, "owner")
	other := create(t, b, "other")
	dir := filepath.Join(store.Home, "logs", "sessions")
	os.MkdirAll(dir, 0700)
	name := func(s Session, suffix string) string { return "session-" + s.ID + "-" + suffix + ".log" }
	payload := []byte{0, 0xff, '\r', '\n', 27, '[', 'm'}
	for _, suffix := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(dir, name(s, suffix)), payload, 0600); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, name(s, "empty")), nil, 0600)
	os.WriteFile(filepath.Join(dir, name(other, "foreign")), []byte("foreign-secret"), 0600)
	target := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(target, []byte("secret"), 0600)
	symlinkErr := os.Symlink(target, filepath.Join(dir, name(s, "link")))
	inv, err := b.Logs("owner", s.ID, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !inv.Exists || len(inv.Logs) != 2 || inv.Next != name(s, "b") {
		t.Fatalf("inventory %+v", inv)
	}
	inv, err = b.Logs("owner", s.ID, inv.Next, 2)
	if err != nil || len(inv.Logs) != 2 || inv.Next != "" {
		t.Fatalf("page %+v %v", inv, err)
	}
	if inv.Logs[1].Size != 0 || !inv.Logs[1].Readable || inv.Logs[1].Referenced {
		t.Fatal("empty unreferenced log missing")
	}
	f, err := b.OpenLog("owner", s.ID, name(s, "a"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, payload) {
		t.Fatal("binary log changed")
	}
	if _, err = b.Logs("other", s.ID, "", 10); !errors.Is(err, ErrNotFound) {
		t.Fatal("cross-owner inventory")
	}
	for _, bad := range []string{"../secret", name(other, "foreign"), "/tmp/secret"} {
		if f, err = b.OpenLog("owner", s.ID, bad); err == nil {
			f.Close()
			t.Fatal("invalid path accepted")
		}
	}
	if symlinkErr == nil {
		if f, err = b.OpenLog("owner", s.ID, name(s, "link")); !errors.Is(err, fs.ErrPermission) {
			if f != nil {
				f.Close()
			}
			t.Fatalf("symlink read: %v", err)
		}
	}
}
