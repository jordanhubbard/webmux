//go:build !windows

package storage

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestStartupRepairsLegacyModesAndPreservesPrivateOperatorLinks(t *testing.T) {
	home := t.TempDir()
	os.Chmod(home, 0755)
	os.MkdirAll(filepath.Join(home, "config"), 0775)
	os.Chmod(filepath.Join(home, "config"), 0775)
	path := filepath.Join(home, "config", "auth.yaml")
	os.WriteFile(path, []byte("existing secret"), 0664)
	os.Chmod(path, 0664)
	if _, err := OpenFS(home, fstest.MapFS{}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{home: 0700, filepath.Dir(path): 0700, path: 0600, filepath.Join(home, "logs"): 0700, filepath.Join(home, "data", "evaluator"): 0700} {
		info, err := os.Stat(name)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: %v %v", name, info, err)
		}
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "existing secret" {
		t.Fatal("config changed")
	}
	external := filepath.Join(t.TempDir(), "external")
	if err := os.WriteFile(external, []byte("operator"), 0600); err != nil {
		t.Fatal(err)
	}
	// Set the public mode explicitly because the process umask filters creation.
	if err := os.Chmod(external, 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "config", "operator.yaml")
	if err := os.Symlink(external, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFS(home, fstest.MapFS{}); err == nil {
		t.Fatal("unsafe external symlink accepted")
	}
	info, err := os.Stat(external)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0644 {
		t.Fatal("external target modified")
	}
	if err := os.Chmod(external, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenFS(home, fstest.MapFS{}); err != nil {
		t.Fatal(err)
	}
}
func TestPrivatePathRefusesDirectorySymlink(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(target, link)
	if err := PrivatePath(link, 0700); err == nil {
		t.Fatal("directory link followed")
	}
}
