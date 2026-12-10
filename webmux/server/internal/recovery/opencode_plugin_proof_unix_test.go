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

func TestOpenCodeStartupProofBindsConfigSubstitutions(t *testing.T) {
	cwd := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("WEBMUX_FIXTURE_INPUT", "{file:selector}")
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cwd, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("opencode.jsonc", "// {file:ignored}\n{\"plugins\":[\"{env:WEBMUX_FIXTURE_INPUT}\"]}")
	write("selector", "./original\n")
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	original := proof()
	write("ignored", "comments have no file expansion")
	if proof() != original {
		t.Fatal("a file mentioned only in a config comment changed the proof")
	}
	write("selector", "./replacement\n")
	if proof() == original {
		t.Fatal("changed contents selected by a file reference retained the proof")
	}
	write("selector", "./original\n")
	t.Setenv("WEBMUX_FIXTURE_INPUT", "./new-selector")
	if proof() == original {
		t.Fatal("changed environment expansion retained the proof")
	}
}

func TestOpenCodeStartupProofBindsNativeFlagSelectors(t *testing.T) {
	cwd := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_FLAGS", "")
	t.Setenv("OPENCODE_CHANNEL", "")
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil)
		if err != nil || !validBootDigest(got) {
			t.Fatalf("startup proof: %q, %v", got, err)
		}
		return got
	}
	original := proof()
	for _, selector := range []struct{ name, value string }{
		{"OPENCODE_FLAGS", "project_overlay"},
		{"OPENCODE_CHANNEL", "dev"},
	} {
		t.Setenv(selector.name, selector.value)
		if current := proof(); current == original || proof() != current {
			t.Errorf("%s did not produce a distinct, stable proof", selector.name)
		}
		t.Setenv(selector.name, "")
		if proof() != original {
			t.Fatalf("restoring %s did not restore the original proof", selector.name)
		}
	}
}
