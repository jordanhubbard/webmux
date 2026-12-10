//go:build darwin || linux

package recovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenCodeDiscoveredPluginProofDetectsAddedAndReplacedCode(t *testing.T) {
	cwd := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil)
		if err != nil || !validBootDigest(got) {
			t.Fatalf("plugin proof: %v", err)
		}
		return got
	}
	absent := proof()
	plugins := filepath.Join(cwd, ".opencode", "plugins")
	if err := os.MkdirAll(plugins, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(plugins, "fixture.js")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	present := proof()
	if present == absent || present != proof() {
		t.Fatal("plugin addition was missed or unchanged files produced different proofs")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if proof() == present {
		t.Fatal("replacing code at the same path, size, and mtime retained the proof")
	}
	if err := os.Symlink(path, filepath.Join(plugins, "linked.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := openCodePluginProof(cwd, "fixture-key", nil); err == nil {
		t.Fatal("a symlinked plugin was attested")
	}
}

func TestOpenCodeConfiguredPluginRootsStayInOriginalWorkspace(t *testing.T) {
	cwd := t.TempDir()
	entry := map[string]any{"path": filepath.Join(cwd, "opencode.json")}
	root := map[string]any{"plugins": []any{"./extension", map[string]any{"package": "./extension"}, "-*"}}
	entry["info"] = root
	configured, err := openCodeWorkspacePluginRoots([]any{entry}, cwd)
	if err != nil || len(configured) != 1 || configured[0] != "extension" {
		t.Fatalf("plugin roots = %v, %v", configured, err)
	}
	for _, target := range []string{"../outer", "published-package", "./"} {
		root["plugins"] = []any{target}
		if _, err := openCodeWorkspacePluginRoots([]any{entry}, cwd); err == nil {
			t.Errorf("unverified configured target admitted: %q", target)
		}
	}
}
