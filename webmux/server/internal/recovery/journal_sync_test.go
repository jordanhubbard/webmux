//go:build linux || darwin || windows

package recovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNativeJournalPublicationRejectsChangedEvidence(t *testing.T) {
	for _, change := range []string{"unchanged", "appended", "replaced", "relinked"} {
		t.Run(change, func(t *testing.T) {
			rootPath := t.TempDir()
			name := filepath.Join("2026", "12", "09", "rollout.jsonl")
			path := filepath.Join(rootPath, name)
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			original := []byte("{\"type\":\"session_meta\"}\n")
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(rootPath)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = root.Close() })
			file, err := root.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			info, err := file.Stat()
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "appended":
				if err := os.WriteFile(path, append(original, []byte("{}\n")...), 0600); err != nil {
					t.Fatal(err)
				}
			case "replaced", "relinked":
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if change == "relinked" {
					err = os.Symlink(filepath.Base(path+".old"), path)
				} else {
					err = os.WriteFile(path, original, 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			err = syncNativeJournal(t.Context(), root, name, file, info)
			if change == "unchanged" && err != nil {
				t.Fatalf("stable journal was not published: %v", err)
			}
			if change != "unchanged" && err == nil {
				t.Fatalf("published %s journal", change)
			}
		})
	}
}
