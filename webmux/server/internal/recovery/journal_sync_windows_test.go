//go:build windows

package recovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsNativeJournalPublicationRequiresAncestorsWithLiveWriter(t *testing.T) {
	ancestor := t.TempDir()
	rootPath := filepath.Join(ancestor, "sessions")
	name := filepath.Join("2026", "12", "09", "rollout.jsonl")
	path := filepath.Join(rootPath, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	const line = "{\"type\":\"session_meta\"}\n"
	if _, err := writer.WriteString(line); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("denied ancestor", func(t *testing.T) {
		denyTestDirectoryAppend(t, ancestor)
		if err := syncNativeJournal(t.Context(), root, name, file, info); !errors.Is(err, windows.STATUS_ACCESS_DENIED) {
			t.Fatalf("publication with a denied ancestor: %v", err)
		}
	})
	if err := syncNativeJournal(t.Context(), root, name, file, info); err != nil {
		t.Fatalf("publication with a live journal writer: %v", err)
	}
	if contents, err := os.ReadFile(path); err != nil || string(contents) != line {
		t.Fatalf("publication changed the native journal: %q, %v", contents, err)
	}
}
