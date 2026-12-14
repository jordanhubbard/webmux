package storage

import (
	"errors"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestServerHomeRejectsAnotherControllerUntilClose(t *testing.T) {
	home := filepath.Join(t.TempDir(), "state")
	defaults := fstest.MapFS{"app.yaml": {Data: []byte("app: {}\n")}}
	_, owner, err := OpenServerFS(home, defaults)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close() })
	if _, second, err := OpenServerFS(home, defaults); !errors.Is(err, ErrServerHomeInUse) {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("same home opened concurrently: %v", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	_, next, err := OpenServerFS(home, defaults)
	if err != nil {
		t.Fatal(err)
	}
	_ = next.Close()
}
