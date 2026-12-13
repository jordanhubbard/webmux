package recovery

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestOpenCodeSnapshotLaunchPinsVerifiedGitExecutable(t *testing.T) {
	const original = "original fixture executable"
	path := filepath.Join(t.TempDir(), "git")
	if err := os.WriteFile(path, []byte(original), 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := readNativeExecutable(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := sealOpenCodeGitExecutable(identity)
	if err != nil {
		t.Fatal(err)
	}
	defer sealed.Close()
	replacement := path + ".replacement"
	if err := os.WriteFile(replacement, []byte("replacement fixture executable"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(sealed)
	if err != nil || string(data) != original {
		t.Fatalf("sealed executable changed after replacement: %q, %v", data, err)
	}
	if _, err := sealed.WriteAt([]byte("changed"), 0); !errors.Is(err, unix.EPERM) {
		t.Fatalf("sealed executable remained writable: %v", err)
	}
	if file, err := sealOpenCodeGitExecutable(identity); !errors.Is(err, errOpenCodeSnapshotIsolation) {
		if file != nil {
			file.Close()
		}
		t.Fatalf("replacement executable was admitted: %v", err)
	}
}

func TestOpenCodeSnapshotLaunchAcceptsProjectGitWithoutSnapshots(t *testing.T) {
	plan := &openCodeSnapshotLaunch{
		Root: t.TempDir(),
		Git: openCodeGitConfigFiles{
			Executable: &NativeExecutable{Path: "/usr/bin/git", SHA256: strings.Repeat("a", 64)},
			Global:     []string{""},
		},
	}
	file, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, err := readOpenCodeSnapshotLaunch(file)
	if err != nil {
		t.Fatalf("read verified Git plan without snapshot repositories: %v", err)
	}
	if got.Root != plan.Root || len(got.Files) != 0 || got.Git.Executable == nil || *got.Git.Executable != *plan.Git.Executable {
		t.Fatalf("unexpected plan after reopening: %+v", got)
	}
}

func TestOpenCodeSnapshotLaunchAcceptsCatalogWithoutGit(t *testing.T) {
	const catalog = `{"fixture":{}}`
	plan := &openCodeSnapshotLaunch{Root: t.TempDir(), ModelCatalog: []byte(catalog)}
	file, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	got, err := readOpenCodeSnapshotLaunch(file)
	if err != nil || string(got.ModelCatalog) != catalog || got.Git.Executable != nil {
		t.Fatal("catalog-only launch lost the verified input", err)
	}
	plan.ModelCatalog = []byte(`[]`)
	if plan.validInputs() {
		t.Fatal("an invalid model catalog was accepted")
	}
	plan.ModelCatalog = []byte(openCodeBundledCatalog)
	bundled, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		t.Fatal(err)
	}
	defer bundled.Close()
	got, err = readOpenCodeSnapshotLaunch(bundled)
	if err != nil || string(got.ModelCatalog) != openCodeBundledCatalog {
		t.Fatal("bundled catalog selection was lost", err)
	}
}

func TestOpenCodeRecoveryRunsTheSealedExecutableAfterPathReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := readNativeExecutable(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	executable, err := sealOpenCodeExecutable(t.Context(), identity)
	if err != nil {
		t.Fatal(err)
	}
	defer executable.Close()
	replacement := path + ".new"
	if err := os.WriteFile(replacement, []byte("#!/bin/sh\necho path-replacement\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	const argument = "--test-opencode-sealed-image"
	if output, err := cliTextContext(t.Context(), "", path, false, argument); err != nil || output != "path-replacement" {
		t.Fatalf("replacement path control: %q, %v", output, err)
	}
	if output, err := cliTextWithExecutable(t.Context(), "", path, executable, false, argument); err != nil || output != "original-executable" {
		t.Fatalf("verified executable: %q, %v", output, err)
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
			got, _, err := openCodeSnapshotGitDirectory(test.args, root)
			if test.refuse != errors.Is(err, errOpenCodeSnapshotIsolation) || !test.refuse && err != nil || got != test.expected {
				t.Fatalf("directory %q, error %v", got, err)
			}
		})
	}
}

func TestOpenCodeSnapshotGitUsesCapturedConfigForProjectDiscovery(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("native Git is required")
	}
	root := t.TempDir()
	writeConfig := func(name, value string) string {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte("[fixture]\n source = "+value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	routes := openCodeSnapshotGitRoutes{
		Root: filepath.Join(root, "snapshots"), Git: git, GitArg0: git,
		Global: writeConfig("captured-global", "captured-global"),
		System: writeConfig("captured-system", "captured-system"),
	}
	path := filepath.Join(root, "routes.json")
	data, err := json.Marshal(routes)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), self, "--test-opencode-snapshot-git", "config", "--includes", "--get-all", "fixture.source")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, openCodeSnapshotGitRoutesEnv + "=" + path, "GIT_CONFIG_NOSYSTEM=0",
		"GIT_CONFIG_GLOBAL=" + writeConfig("live-global", "live-global"),
		"GIT_CONFIG_SYSTEM=" + writeConfig("live-system", "live-system")}
	output, err := cmd.CombinedOutput()
	if err != nil || string(output) != "captured-system\ncaptured-global\n" {
		t.Fatalf("ordinary Git command did not use captured configuration: %q %v", output, err)
	}
}
