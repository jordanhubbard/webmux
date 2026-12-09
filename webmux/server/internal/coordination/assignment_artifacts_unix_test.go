//go:build !windows

package coordination

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWorkArtifactRefusesSymlinkComponentsAndFIFO(t *testing.T) {
	directory := t.TempDir()
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	data := []byte("same expected bytes")
	size := int64(len(data))
	if err := os.WriteFile(filepath.Join(directory, "actual"), data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"direct", "parent"} {
		target := "actual"
		if name == "parent" {
			target = directory
		}
		if err := os.Symlink(target, filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"direct", "parent/actual"} {
		if err := verifyWorkInput(context.Background(), root, declaredWorkInput{Path: name, Bytes: &size, SHA256: digest(data)}); err == nil {
			t.Fatal("symlink input accepted", name)
		}
	}
	if err := syscall.Mkfifo(filepath.Join(directory, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	if err := verifyWorkInput(context.Background(), root, declaredWorkInput{Path: "fifo", Bytes: &zero, SHA256: digest(nil)}); err == nil {
		t.Fatal("FIFO accepted as empty file")
	}
	// Exercise the open itself: a racing FIFO replacement must not wait for a
	// writer between the inspector's preflight and descriptor validation.
	f, err := openWorkInput(root, "fifo")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}
