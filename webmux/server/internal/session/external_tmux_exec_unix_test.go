//go:build !windows

package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestExternalTmuxRefusesScriptBeforeNativeQuery(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "tmux")
	marker := filepath.Join(root, "executed")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf executed > "+tmuxArgument(marker)+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := inspectExternalTmux(context.Background(), Session{Transport: "exec", ExecArgv: []string{script, "attach", "-t", "kept"}, SavedFields: map[string]any{"source": map[string]any{"provider": "external-system", "target": "kept"}}})
	if err == nil {
		t.Fatal("script was qualified as native tmux")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unqualified script ran during observation")
	}
}

func TestExternalTmuxRelativeExecutableUsesRecordedDirectory(t *testing.T) {
	root := t.TempDir()
	image, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(image, filepath.Join(root, "tmux")); err != nil {
		t.Fatal(err)
	}
	resolved, err := externalTmuxExecutable("./tmux", root)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := filepath.EvalSymlinks(image)
	if err != nil || resolved != expected {
		t.Fatalf("wrong native executable: %s %s %v", resolved, expected, err)
	}
}
