package recovery

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOpenCodeSnapshotLaunchSealsTheCapturedBytes(t *testing.T) {
	const settings = "verified snapshot settings"
	file, err := openCodeSealedFile([]byte(settings))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if seals, err := unix.FcntlInt(file.Fd(), unix.F_GET_SEALS, 0); err != nil || seals != openCodeSnapshotSeals {
		t.Fatalf("unexpected seals %x: %v", seals, err)
	}
	if _, err := file.WriteAt([]byte("new"), 0); !errors.Is(err, unix.EPERM) {
		t.Fatalf("unexpected write result: %v", err)
	}
	data, err := io.ReadAll(file)
	if err != nil || string(data) != settings {
		t.Fatalf("unexpected sealed contents %q: %v", data, err)
	}
}

func TestOpenCodeSnapshotGitDirectory(t *testing.T) {
	data := t.TempDir()
	root := filepath.Join(data, "snapshot")
	original := filepath.Join(root, "project", "worktree")
	if err := os.MkdirAll(original, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(data, "linked-snapshot")
	if err := os.Symlink(original, link); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, inherited, expected string
		args                      []string
		refuse                    bool
	}{
		{name: "native", args: []string{"--git-dir", original, "write-tree"}, expected: original},
		{name: "another global option", args: []string{"--no-optional-locks", "--git-dir=" + original, "status"}, expected: original},
		{name: "relative directory", args: []string{"-C", root, "--git-dir", "project/worktree", "write-tree"}, expected: original},
		{name: "inherited directory", inherited: original, args: []string{"write-tree"}, expected: original},
		{name: "ordinary project", args: []string{"-C", data, "status"}},
		{name: "argument after subcommand", args: []string{"config", "--git-dir", original}},
		{name: "two selectors", args: []string{"--git-dir", original, "--git-dir", data, "status"}, refuse: true},
		{name: "implicit snapshot directory", args: []string{"-C", original, "status"}, refuse: true},
		{name: "symlink route", args: []string{"--git-dir", link, "status"}, refuse: true},
		{name: "missing option value", args: []string{"--git-dir"}, refuse: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("GIT_DIR", test.inherited)
			got, err := openCodeSnapshotGitDirectory(test.args, root)
			if test.refuse != errors.Is(err, errOpenCodeSnapshotIsolation) || !test.refuse && err != nil || got != test.expected {
				t.Fatalf("directory %q, error %v", got, err)
			}
		})
	}
}
