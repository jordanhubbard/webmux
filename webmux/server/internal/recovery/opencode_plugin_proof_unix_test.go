//go:build darwin || linux

package recovery

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOpenCodeAutomaticLaunchDoesNotProbeWithLoaderOverrides(t *testing.T) {
	cwd := t.TempDir()
	binary := filepath.Join(cwd, "opencode")
	marker := filepath.Join(cwd, "version-probed")
	if err := os.WriteFile(binary, []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\n", marker)), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LD_LIBRARY_PATH", cwd)
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); !errors.Is(err, errOpenCodeAutomaticLoader) {
		t.Fatalf("startup proof with an external loader search path: %v", err)
	}
	if err := runNativeCLI("opencode", nil, binary, true, &openCodeContinuation{}); !errors.Is(err, errOpenCodeAutomaticLoader) {
		t.Fatalf("automatic launch with an external loader search path: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("automatic launch probed an unverified runtime: %v", err)
	}
}

func TestOpenCodeStartupProofRefusesReplacedDiscoveredFile(t *testing.T) {
	dir := t.TempDir()
	const name = "opencode.json"
	path := filepath.Join(dir, name)
	original := []byte("{}")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	observed, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	read := func() ([]byte, error) {
		digest := sha256.New()
		proof := openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest)}
		var content bytes.Buffer
		err := proof.addFile(root, name, observed, &content)
		return content.Bytes(), err
	}
	if contents, err := read(); err != nil || !bytes.Equal(contents, original) {
		t.Fatalf("unchanged input: %q, %v", contents, err)
	}
	saved := filepath.Join(dir, "original.json")
	if err := os.Rename(path, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	if contents, err := read(); !errors.Is(err, ErrOpenCodeNotDispatched) || len(contents) != 0 {
		t.Fatalf("replacement inode: %q, %v", contents, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(saved), path); err != nil {
		t.Fatal(err)
	}
	if contents, err := read(); err == nil || len(contents) != 0 {
		t.Fatalf("symlink to original inode: %q, %v", contents, err)
	}
}

type openCodeProofMutation func([]byte) error

func (mutate openCodeProofMutation) Write(data []byte) (int, error) {
	if err := mutate(data); err != nil {
		return 0, err
	}
	return len(data), nil
}

func TestOpenCodeStartupProofRefusesChangesDuringRead(t *testing.T) {
	for _, change := range []string{"same-size write with restored modification time", "replaced parent"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			name := filepath.Join("startup", "opencode.json")
			path := filepath.Join(dir, name)
			if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(`{"model":"old"}`), 0600); err != nil {
				t.Fatal(err)
			}
			mtime := time.Unix(1_700_000_000, 0)
			if err := os.Chtimes(path, mtime, mtime); err != nil {
				t.Fatal(err)
			}
			observed, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()

			mutate := openCodeProofMutation(func([]byte) error {
				if change == "replaced parent" {
					if err := os.Rename(filepath.Dir(path), filepath.Join(dir, "old-startup")); err != nil {
						return err
					}
					if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
						return err
					}
				}
				if err := os.WriteFile(path, []byte(`{"model":"new"}`), 0600); err != nil {
					return err
				}
				return os.Chtimes(path, mtime, mtime)
			})
			digest := sha256.New()
			proof := openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest)}
			if err := proof.addFile(root, name, observed, mutate); !errors.Is(err, ErrOpenCodeNotDispatched) {
				t.Fatalf("startup proof accepted an input that changed during read: %v", err)
			}
		})
	}
}

func TestOpenCodeDiscoveredPluginProofDetectsAddedAndReplacedCode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil, nil)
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
	tuiOnly := filepath.Join(plugins, "tui-only")
	if err := os.Mkdir(tuiOnly, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); !errors.Is(err, errOpenCodeAutomaticPlugin) {
		t.Fatalf("a discovered TUI-only extension obtained a proof: %v", err)
	}
	if err := os.Remove(tuiOnly); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(plugins, "linked.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); err == nil {
		t.Fatal("a symlinked plugin was attested")
	}
}

func TestOpenCodeStartupProofRefusesChangingPluginTree(t *testing.T) {
	for _, change := range []string{"add sibling", "replace tree"} {
		t.Run(change, func(t *testing.T) {
			parent := t.TempDir()
			tree := filepath.Join(parent, "plugins")
			nested := filepath.Join(tree, "nested")
			if err := os.MkdirAll(nested, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(nested, "known.js"), []byte("approved"), 0600); err != nil {
				t.Fatal(err)
			}
			listed, _ := json.Marshal("nested/known.js")
			mutated := false
			mutate := openCodeProofMutation(func(encoded []byte) error {
				if mutated || !bytes.Equal(bytes.TrimSpace(encoded), listed) {
					return nil
				}
				mutated = true
				if change == "add sibling" {
					return os.WriteFile(filepath.Join(nested, "added.js"), []byte("new plugin"), 0600)
				}
				if err := os.Rename(tree, filepath.Join(parent, "original")); err != nil {
					return err
				}
				return os.Mkdir(tree, 0700)
			})
			digest := sha256.New()
			proof := openCodeInputProof{digest: digest, encoder: json.NewEncoder(io.MultiWriter(digest, mutate))}
			if err := proof.addTree(tree, false); !mutated || !errors.Is(err, ErrOpenCodeNotDispatched) {
				t.Fatalf("changed plugin tree captured: mutated=%t, err=%v", mutated, err)
			}
		})
	}
}

func TestOpenCodeStartupProofRechecksEarlierNamedInputs(t *testing.T) {
	for _, change := range []string{
		"unchanged", "late config", "late plugin directory", "replaced config",
		"same-stat config rewrite", "same-stat plugin tree expansion",
	} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			config := filepath.Join(dir, "opencode.json")
			optional := filepath.Join(dir, "opencode.jsonc")
			plugins := filepath.Join(dir, "plugins")
			optionalPlugins := filepath.Join(dir, "plugin")
			later := filepath.Join(dir, "later.json")
			for _, path := range []string{config, later} {
				if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(plugins, 0700); err != nil {
				t.Fatal(err)
			}
			digest := sha256.New()
			proof := openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest)}
			for _, path := range []string{config, optional} {
				if err := proof.addConfig(path); err != nil {
					t.Fatal(err)
				}
			}
			for _, path := range []string{plugins, optionalPlugins} {
				if err := proof.addTree(path, false); err != nil {
					t.Fatal(err)
				}
			}
			mutated := false
			write := openCodeProofMutation(func([]byte) error {
				mutated = true
				switch change {
				case "late config":
					return os.WriteFile(optional, []byte("{}"), 0600)
				case "late plugin directory":
					return os.Mkdir(optionalPlugins, 0700)
				case "replaced config":
					if err := os.Rename(config, config+".before"); err != nil {
						return err
					}
					return os.WriteFile(config, []byte("{}"), 0600)
				case "same-stat config rewrite":
					return os.WriteFile(config, []byte("[]"), 0600)
				case "same-stat plugin tree expansion":
					return os.WriteFile(filepath.Join(plugins, "late.js"), []byte("fixture"), 0600)
				}
				return nil
			})
			if err := proof.addStandaloneFile(later, write); err != nil || !mutated {
				t.Fatalf("later input read: mutated=%t, err=%v", mutated, err)
			}
			// Make the metadata comparison pass to exercise the independent
			// content and directory checks on coarse or projected filesystems.
			for _, input := range proof.namedInputs {
				if change == "same-stat config rewrite" && input.path == config ||
					change == "same-stat plugin tree expansion" && input.path == plugins {
					if err := unix.Lstat(input.path, input.stat); err != nil {
						t.Fatal(err)
					}
				}
			}
			err := proof.verifyNamedInputs()
			if change == "unchanged" {
				if err != nil {
					t.Fatalf("unchanged inputs refused: %v", err)
				}
			} else if !errors.Is(err, ErrOpenCodeNotDispatched) {
				t.Fatalf("changed earlier input accepted: %v", err)
			}
		})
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
	t.Setenv("HOME", t.TempDir())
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
		got, err := openCodePluginProof(cwd, "fixture-key", nil, nil)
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
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("OPENCODE_FLAGS", "")
	t.Setenv("OPENCODE_CHANNEL", "")
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")
	t.Setenv("OPENCODE_CONFIG_PROJECT_DISABLE", "")
	if err := os.Unsetenv("OPENCODE_CONFIG_PROJECT_DISABLE"); err != nil {
		t.Fatal(err)
	}
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil, nil)
		if err != nil || !validBootDigest(got) {
			t.Fatalf("startup proof: %q, %v", got, err)
		}
		return got
	}
	original := proof()
	for _, selector := range []struct{ name, value string }{
		{"OPENCODE_FLAGS", "project_overlay"},
		{"OPENCODE_CHANNEL", "dev"},
		{"OPENCODE_DISABLE_PROJECT_CONFIG", "1"},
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
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "1")
	disabled := proof()
	t.Setenv("OPENCODE_CONFIG_PROJECT_DISABLE", "")
	if proof() != original {
		t.Fatal("an empty primary setting must override a disabled legacy setting")
	}
	t.Setenv("OPENCODE_CONFIG_PROJECT_DISABLE", "TrUe")
	t.Setenv("OPENCODE_DISABLE_PROJECT_CONFIG", "")
	if proof() != disabled {
		t.Fatal("equivalent project discovery settings produced different proofs")
	}
}

func TestOpenCodeStartupProofBindsSimulationMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	cwd := t.TempDir()
	capture := func(value string) string {
		t.Helper()
		t.Setenv("OPENCODE_SIMULATE", value)
		proof, err := openCodePluginProof(cwd, "fixture", nil, nil)
		if err != nil || !validBootDigest(proof) {
			t.Fatal("invalid startup proof", err)
		}
		return proof
	}
	live, simulated := capture(""), capture("1")
	if live == simulated {
		t.Fatal("simulated execution inherited live recovery authority")
	}
	if capture("TrUe") != simulated || capture("false") != live {
		t.Fatal("equivalent native settings generated different recovery proofs")
	}
	configuration, store := openCodeStartupStoreFixture(t)
	configuration.OpenCodePluginProof = bindOpenCodeStoreProof("fixture", simulated, nil, currentOpenCodeStoreIdentity(store))
	if _, err := verifyOpenCodeStartupProof(cwd, "fixture", configuration, nil, nil); err == nil {
		t.Fatal("live execution inherited simulated recovery authority")
	}
}

func TestOpenCodeStartupProofBindsCachedModelCatalogSource(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("OPENCODE_MODELS_PATH", "")
	cwd := t.TempDir()
	capture := func(source string) string {
		t.Helper()
		t.Setenv("OPENCODE_MODELS_URL", source)
		proof, err := openCodePluginProof(cwd, "fixture", nil, nil)
		if err != nil || !validBootDigest(proof) {
			t.Fatal("invalid startup proof", err)
		}
		return proof
	}
	defaultProof := capture("")
	if capture("https://models.opencode.ai") != defaultProof {
		t.Fatal("equivalent native catalog sources produced different proofs")
	}
	t.Setenv("OPENCODE_DISABLE_MODELS_FETCH", "true")
	if capture("") != defaultProof {
		t.Fatal("the recovery-imposed refresh policy changed the source proof")
	}
	if capture("http://127.0.0.1:2345") == defaultProof {
		t.Fatal("a changed cache source retained the original proof")
	}
	configuration, store := openCodeStartupStoreFixture(t)
	configuration.OpenCodePluginProof = bindOpenCodeStoreProof("fixture", defaultProof, nil, currentOpenCodeStoreIdentity(store))
	if _, err := verifyOpenCodeStartupProof(cwd, "fixture", configuration, nil, nil); err == nil {
		t.Fatal("a changed cache source remained eligible for recovery")
	}

	catalog := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(catalog, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_MODELS_PATH", catalog)
	if capture("") != capture("http://127.0.0.1:2345") {
		t.Fatal("a cache source changed the proof for an explicit local catalog")
	}
}

func TestOpenCodeStartupProofBindsInheritedTransportRouting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	cwd := t.TempDir()
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil, nil)
		if err != nil || got == "" {
			t.Fatal("missing startup proof:", err)
		}
		return got
	}
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy",
		"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "first.webmux.invalid")
			before := proof()
			t.Setenv(name, "second.webmux.invalid")
			if proof() == before {
				t.Fatal("transport change retained its original startup proof")
			}
			t.Setenv(name, "first.webmux.invalid")
			if proof() != before {
				t.Fatal("identical transport did not restore the original startup proof")
			}
		})
	}
}

func TestOpenCodeStartupProofBindsModelCatalog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("OPENCODE_MODELS_PATH", "catalog.json")
	path := filepath.Join(cwd, "catalog.json")
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil, nil)
		if err != nil || len(got) != 64 {
			t.Fatalf("invalid startup proof: %v", err)
		}
		return got
	}
	const originalCatalog = `{"fixture":{"models":{"coder":{"api":{"chat-completions":{"base_url":"https://original.invalid"}}}}}}`
	write(originalCatalog)
	original := proof()
	configuration, storePath := openCodeStartupStoreFixture(t)
	configuration.OpenCodePluginProof = bindOpenCodeStoreProof("fixture-key", original, nil, currentOpenCodeStoreIdentity(storePath))
	var launch openCodeSnapshotLaunch
	if _, err := verifyOpenCodeStartupProof(cwd, "fixture-key", configuration, &launch, nil); err != nil {
		t.Fatal(err)
	}
	if proof() != original {
		t.Fatal("unchanged native catalog did not reproduce its proof")
	}
	write(`{"fixture":{"models":{"coder":{"api":{"chat-completions":{"base_url":"https://other.invalid"}}}}}}`)
	if proof() == original {
		t.Fatal("a catalog endpoint changed without invalidating the proof")
	}
	if string(launch.ModelCatalog) != originalCatalog {
		t.Fatal("replacing the catalog changed the previously verified launch input")
	}
	write(`{"fixture":`)
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); err == nil {
		t.Fatal("malformed override catalog was accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); err == nil {
		t.Fatal("missing override catalog was accepted")
	}
	t.Setenv("OPENCODE_MODELS_PATH", "")
	if proof() == original {
		t.Fatal("removing the override kept the original catalog proof")
	}
}

func openCodeStartupStoreFixture(t *testing.T) (*NativeConfiguration, string) {
	t.Helper()
	data := t.TempDir()
	configuration := &NativeConfiguration{Roots: map[string]string{"XDG_DATA_HOME": data}}
	if err := os.Mkdir(filepath.Join(data, "opencode"), 0700); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bindNativeExecutable(configuration, executable)
	path := recordedOpenCodeV2Store(configuration)
	if err := os.WriteFile(path, []byte("initial database contents"), 0600); err != nil {
		t.Fatal(err)
	}
	return configuration, path
}

func TestOpenCodeStartupProofRejectsSamePathDatabaseCopy(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	cwd := t.TempDir()
	configuration, database := openCodeStartupStoreFixture(t)
	const key = "fixture-key"
	proof, err := openCodePluginProof(cwd, key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	configuration.OpenCodePluginProof = proof
	if _, err := verifyOpenCodeStartupProof(cwd, key, configuration, nil, nil); !errors.Is(err, errOpenCodeStartupChanged) {
		t.Fatalf("a legacy proof without the database identity was not rejected: %v", err)
	}
	configuration.OpenCodePluginProof = bindOpenCodeStoreProof(key, proof, nil, currentOpenCodeStoreIdentity(database))
	contents := []byte("the source database received more work")
	if err := os.WriteFile(database, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyOpenCodeStartupProof(cwd, key, configuration, nil, nil); err != nil {
		t.Fatalf("writes to the original database invalidated its proof: %v", err)
	}
	if err := os.Rename(database, database+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(database, contents, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyOpenCodeStartupProof(cwd, key, configuration, nil, nil); !errors.Is(err, errOpenCodeStartupChanged) {
		t.Fatalf("an identical copy at the original path inherited its proof: %v", err)
	}
}

func TestOpenCodeStartupProofBindsTUIPlugins(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd, configRoot := t.TempDir(), t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", configRoot)
	t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", "")
	config, plugin := filepath.Join(configRoot, "cli.json"), filepath.Join(cwd, "tui-only")
	if err := os.Mkdir(plugin, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil, nil)
		if err != nil || !validBootDigest(got) {
			t.Fatalf("TUI startup proof: %v", err)
		}
		return got
	}
	write(config, `{}`)
	original := proof()
	write(config, `{"plugins":["-opencode.*"]}`)
	if proof() == original {
		t.Fatal("the configuration failed to bind the built-in TUI selector")
	}
	write(config, fmt.Sprintf("{ // native CLI configuration\n\"plugins\":[%q,],\n}", plugin))
	write(filepath.Join(plugin, "tui.ts"), `export const witness = "original";`)
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); !errors.Is(err, errOpenCodeAutomaticPlugin) {
		t.Fatalf("a configured TUI extension obtained a proof: %v", err)
	}
	if _, err := openCodePluginProof(cwd, "fixture-key", []string{"server-plugin"}, nil); !errors.Is(err, errOpenCodeAutomaticPlugin) {
		t.Fatalf("a configured server extension obtained a proof: %v", err)
	}
	t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", `{"plugins":["external-npm-plugin"]}`)
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); err == nil {
		t.Fatal("an unverified inline TUI package obtained a proof")
	}
}

func TestOpenCodeStartupProofBindsPersonalProjectOverlays(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", config)
	t.Setenv("OPENCODE_CONFIG", "")
	t.Setenv("GIT_DIR", "")
	t.Setenv("GIT_WORK_TREE", "")
	t.Setenv("GIT_COMMON_DIR", "")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof := func() string {
		t.Helper()
		got, err := openCodePluginProof(cwd, "fixture-key", nil, nil)
		if err != nil || !validBootDigest(got) {
			t.Fatalf("startup proof: %q, %v", got, err)
		}
		return got
	}
	common := filepath.Join(filepath.Dir(cwd), "main repo", ".git")
	worktree := filepath.Join(common, "worktrees", "fixture")
	write(filepath.Join(cwd, ".git"), "gitdir: "+worktree+"\n")
	write(filepath.Join(worktree, "commondir"), "../..\n")
	write(filepath.Join(common, "opencode"), "fixture\n")
	initial := proof()
	overlay := filepath.Join(config, "project", "fixture")
	plugin := filepath.Join(overlay, "plugins", "fixture.js")
	write(plugin, "original")
	added := proof()
	if added == initial || added != proof() {
		t.Fatal("overlay addition was missed or the unchanged overlay proof was unstable")
	}
	write(plugin, "replaced")
	if proof() == added {
		t.Fatal("replacement overlay code retained the original proof")
	}
	for _, location := range []string{config, filepath.Join(cwd, ".opencode"), overlay} {
		for _, name := range []string{"agent", "agents", "mode", "modes", "command", "commands"} {
			path := filepath.Join(location, name, "nested", "fixture.md")
			without := proof()
			write(path, "original")
			with := proof()
			if with == without || with != proof() {
				t.Fatalf("catalog addition was missed or unstable at %s", path)
			}
			write(path, "replaced")
			if proof() == with {
				t.Fatalf("catalog replacement retained the original proof at %s", path)
			}
		}
	}

	write(filepath.Join(overlay, "opencode.jsonc"), `{"shell":"{env:WEBMUX_FIXTURE_OVERLAY_SHELL}"}`)
	settings := proof()
	t.Setenv("WEBMUX_FIXTURE_OVERLAY_SHELL", "zsh")
	if proof() == settings {
		t.Fatal("changed overlay config substitution retained the proof")
	}
	write(filepath.Join(common, "opencode"), "../elsewhere\n")
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); err == nil {
		t.Fatal("out-of-tree cached identity from a linked worktree was attested")
	}
	alternate := t.TempDir()
	t.Setenv("GIT_COMMON_DIR", alternate)
	write(filepath.Join(alternate, "opencode"), "fixture\n")
	_ = proof()
	write(filepath.Join(alternate, "opencode"), "..\n")
	if _, err := openCodePluginProof(cwd, "fixture-key", nil, nil); err == nil {
		t.Fatal("out-of-tree cached identity from GIT_COMMON_DIR was attested")
	}
}

func TestOpenCodeStartupProofRefusesChangingOverlayDirectory(t *testing.T) {
	for _, change := range []string{"replace root after listing", "replace overlay with symlink", "add config during capture"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			root := filepath.Join(dir, "project")
			overlay := filepath.Join(root, "fixture")
			settings := filepath.Join(overlay, "opencode.json")
			if err := os.MkdirAll(overlay, 0700); err != nil {
				t.Fatal(err)
			}
			didChange := false
			mutate := openCodeProofMutation(func(encoded []byte) error {
				if didChange {
					return nil
				}
				if change == "add config during capture" {
					want, _ := json.Marshal(settings)
					if !bytes.Equal(bytes.TrimSpace(encoded), want) {
						return nil
					}
					didChange = true
					return os.WriteFile(settings, []byte("{}"), 0600)
				}
				didChange = true
				if change == "replace overlay with symlink" {
					old := filepath.Join(dir, "original-overlay")
					if err := os.Rename(overlay, old); err != nil {
						return err
					}
					return os.Symlink(old, overlay)
				}
				if err := os.Rename(root, filepath.Join(dir, "original-project")); err != nil {
					return err
				}
				return os.MkdirAll(overlay, 0700)
			})
			digest := sha256.New()
			proof := openCodeInputProof{digest: digest, encoder: json.NewEncoder(io.MultiWriter(digest, mutate))}
			err := proof.addPersonalProjectOverlays(root)
			if !didChange || !errors.Is(err, ErrOpenCodeNotDispatched) {
				t.Fatalf("changed directory captured: mutated=%t, err=%v", didChange, err)
			}
		})
	}
}

func TestOpenCodeStartupProofReadsOverlayThroughListedParent(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	overlay := filepath.Join(project, "fixture")
	settings := filepath.Join(overlay, "opencode.json")
	plugin := filepath.Join(overlay, "plugins", "fixture.js")
	reference := filepath.Join(overlay, "profiles", "model.txt")
	const config = `{"model":"{file:profiles/model.txt}"}`
	writeOverlay := func(model, extension string) error {
		if err := os.MkdirAll(filepath.Dir(plugin), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(settings, []byte(config), 0600); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(reference), 0700); err != nil {
			return err
		}
		if err := os.WriteFile(reference, []byte(model), 0600); err != nil {
			return err
		}
		return os.WriteFile(plugin, []byte(extension), 0600)
	}
	const originalModel = "original"
	const originalPlugin = "// original"
	if err := writeOverlay(originalModel, originalPlugin); err != nil {
		t.Fatal(err)
	}
	mutated := false
	mutate := openCodeProofMutation(func([]byte) error {
		if mutated {
			return nil
		}
		mutated = true
		if err := os.Rename(project, filepath.Join(dir, "previous-project")); err != nil {
			return err
		}
		return writeOverlay("replacement", "// replacement")
	})
	digest := sha256.New()
	proof := openCodeInputProof{digest: digest, encoder: json.NewEncoder(io.MultiWriter(digest, mutate))}
	if err := proof.addPersonalProjectOverlays(project); !mutated || !errors.Is(err, ErrOpenCodeNotDispatched) {
		t.Fatalf("overlay root replacement: mutated=%t, err=%v", mutated, err)
	}
	for path, contents := range map[string]string{settings: config, plugin: originalPlugin, reference: originalModel} {
		want := sha256.Sum256([]byte(contents))
		if !slices.ContainsFunc(proof.namedInputs, func(input openCodeNamedInput) bool {
			return input.path == path && bytes.Equal(input.fileDigest, want[:])
		}) {
			t.Errorf("did not read original %s through the retained parent", path)
		}
	}
}

func TestOpenCodeStartupProofRefusesChangedVCSHelper(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cwd := t.TempDir()
	bin := t.TempDir()
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	fixture, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(bin, "git")
	if err := os.Symlink(fixture, selected); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if proof, err := openCodePluginProof(cwd, "fixture", nil, nil); err != nil || !validBootDigest(proof) {
		t.Fatalf("native Git did not obtain a startup proof: %v", err)
	}
	if err := os.Remove(selected); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(bin, "ran")
	if err := os.WriteFile(selected, []byte(fmt.Sprintf("#!/bin/sh\ntouch %q\n", marker)), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := openCodePluginProof(cwd, "fixture", nil, nil); !errors.Is(err, ErrOpenCodeNotDispatched) {
		t.Fatalf("a script substituted for Git obtained a startup proof: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("startup proof executed the substituted helper: %v", err)
	}
}

func TestOpenCodeStartupProofBindsGitUserConfig(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "true")
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	if err := os.Unsetenv("GIT_CONFIG_GLOBAL"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	original, err := openCodePluginProof(cwd, "fixture", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".gitconfig")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("[user]\n\tname = Fixture\n")
	changed, err := openCodePluginProof(cwd, "fixture", nil, nil)
	if err != nil || changed == original {
		t.Fatalf("benign Git configuration did not change the proof: %v", err)
	}
	const xdg = "[user]\n name = XDG fixture\n"
	const homeConfig = "[user]\n name = Home fixture\n"
	xdgPath := filepath.Join(home, ".config", "git", "config")
	if err := os.MkdirAll(filepath.Dir(xdgPath), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xdgPath, []byte(xdg), 0600); err != nil {
		t.Fatal(err)
	}
	write(homeConfig)
	capture := func(t *testing.T) (string, openCodeGitConfigFiles) {
		t.Helper()
		var plan openCodeSnapshotLaunch
		digest, err := openCodePluginProof(cwd, "fixture", nil, &openCodeGitSystemSelection{capture: &plan})
		if err != nil {
			t.Fatal(err)
		}
		return digest, plan.Git
	}
	defaultProof, files := capture(t)
	if files.Executable.validate() != nil || !slices.Equal(files.Global, []string{xdg, homeConfig}) {
		t.Fatal("default Git configuration was not captured in native precedence order")
	}
	t.Run("explicit empty bypasses defaults", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_GLOBAL", "")
		emptyProof, files := capture(t)
		if emptyProof == defaultProof || !slices.Equal(files.Global, []string{""}) {
			t.Fatal("an explicitly empty override reused the default Git configuration")
		}
		if err := os.WriteFile(path, []byte(homeConfig+"# ignored\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if unchanged, _ := capture(t); unchanged != emptyProof {
			t.Fatal("the bypassed home file changed the explicitly empty proof")
		}
	})
	for _, section := range []string{`[FiLtEr "fixture"]`, `[filter.fixture]`, "[include]", `[includeIf "gitdir:fixture"]`} {
		write(section + "\n")
		if _, err := openCodePluginProof(cwd, "fixture", nil, nil); !errors.Is(err, errOpenCodeGitUserConfig) {
			t.Fatalf("external Git configuration %q was admitted: %v", section, err)
		}
	}
}

func TestOpenCodeStartupProofBindsGitSystemConfig(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "false")
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "system.gitconfig")
	t.Setenv("GIT_CONFIG_SYSTEM", path)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof := func() string {
		t.Helper()
		digest, err := openCodePluginProof(cwd, "fixture", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	missing := proof()
	const systemConfig = "[user]\n\tname = Fixture\n"
	write(systemConfig)
	configured := proof()
	var capture openCodeSnapshotLaunch
	digest, err := openCodePluginProof(cwd, "fixture", nil, &openCodeGitSystemSelection{capture: &capture})
	if err != nil || digest != configured || capture.Git.System != systemConfig {
		t.Fatalf("system config capture did not match the startup proof: %v", err)
	}
	if configured == missing || configured != proof() {
		t.Fatal("existing system settings must change the proof and then remain stable")
	}
	write("[user]\n\tname = Replacement\n")
	if proof() == configured {
		t.Fatal("changed system setting inherited the original startup proof")
	}
	for _, settings := range []string{
		"[include]\n\tpath = /fixture/unverified\n",
		"[includeIf \"gitdir:/fixture/\"]\n\tpath = /fixture/unverified\n",
		"[filter \"fixture\"]\n\tclean = /fixture/unverified\n",
		"\ufeff\t[FiLtEr.fixture]\n\tprocess = /fixture/unverified\n",
	} {
		write(settings)
		var rejected openCodeSnapshotLaunch
		if _, err := openCodePluginProof(cwd, "fixture", nil, &openCodeGitSystemSelection{capture: &rejected}); !errors.Is(err, errOpenCodeGitSystemConfig) {
			t.Fatalf("unverified Git system config %q was admitted: %v", settings, err)
		}
		if rejected.Git.System != "" {
			t.Fatal("unverified Git system config was retained for automatic launch")
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "yes")
	disabled := proof()
	write("[user]\n\tname = Unused\n")
	if disabled == missing || disabled != proof() {
		t.Fatal("disabling the system config must bind the disabled lookup, not the unused file")
	}
}

func TestOpenCodeStartupProofUsesRecordedDefaultGitSystemConfig(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "false")
	t.Setenv("GIT_CONFIG_SYSTEM", "")
	if err := os.Unsetenv("GIT_CONFIG_SYSTEM"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	launcher, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(launcher, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	// This executable cannot answer a Git query. Verification must use the
	// recorded path while independently binding the installed helper identity.
	t.Setenv("PATH", bin)
	path := filepath.Join(t.TempDir(), "system.gitconfig")
	if err := os.WriteFile(path, []byte("[core]\n\tfilemode = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	system := &openCodeGitSystemSelection{path: path}
	proof, err := openCodePluginProof(cwd, "fixture", nil, system)
	if err != nil {
		t.Fatal(err)
	}
	configuration, storePath := openCodeStartupStoreFixture(t)
	configuration.OpenCodePluginProof = bindOpenCodeStoreProof("fixture", proof, nil, currentOpenCodeStoreIdentity(storePath))
	configuration.OpenCodeGitSystemPath = path
	if _, err := verifyOpenCodeStartupProof(cwd, "fixture", configuration, nil, nil); err != nil {
		t.Fatalf("could not verify recorded Git system configuration: %v", err)
	}
	legacy := configuration.Clone()
	legacy.OpenCodeGitSystemPath = ""
	if _, err := verifyOpenCodeStartupProof(cwd, "fixture", legacy, nil, nil); err == nil {
		t.Fatal("a missing recorded system config path authorized continuation")
	}
	if err := os.WriteFile(path, []byte("[filter \"fixture\"]\n\tclean = /fixture/replacement\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyOpenCodeStartupProof(cwd, "fixture", configuration, nil, nil); err == nil {
		t.Fatal("a changed default system filter inherited the original proof")
	}
}

func TestOpenCodeStartupProofBindsSelectedDefaultInstructions(t *testing.T) {
	home := t.TempDir()
	config := t.TempDir()
	project := filepath.Join(home, "workspace")
	cwd := filepath.Join(project, "nested")
	t.Setenv("HOME", home)
	t.Setenv("OPENCODE_CONFIG_DIR", config)
	t.Setenv("OPENCODE_CONFIG_PROJECT_DISABLE", "false")
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE", "false")
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE_PROMPT", "false")
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE_SKILLS", "false")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof := func() string {
		t.Helper()
		value, err := openCodePluginProof(cwd, "fixture", nil, nil)
		if err != nil || value == "" {
			t.Fatalf("startup proof: %v", err)
		}
		return value
	}

	agents := filepath.Join(cwd, "AGENTS.md")
	fallback := filepath.Join(cwd, "CLAUDE.md")
	globalFallback := filepath.Join(home, ".claude", "CLAUDE.md")
	write(agents, "original project instructions")
	write(fallback, "shadowed project instructions")
	write(globalFallback, "original global fallback")
	original := proof()
	write(fallback, "changed shadowed project instructions")
	if got := proof(); got != original {
		t.Fatal("a shadowed CLAUDE.md changed the proof")
	}
	write(agents, "replacement project instructions")
	changed := proof()
	if changed == original {
		t.Fatal("changed AGENTS.md retained the original proof")
	}
	write(filepath.Join(home, "AGENTS.md"), "new selected ancestor file")
	if got := proof(); got == changed {
		t.Fatal("a newly discovered instruction file did not change the proof")
	}

	t.Setenv("OPENCODE_CONFIG_PROJECT_DISABLE", "true")
	globalOnly := proof()
	write(agents, "ignored with project discovery disabled")
	if got := proof(); got != globalOnly {
		t.Fatal("disabled project discovery still reads project instructions")
	}
	write(globalFallback, "changed global fallback")
	if got := proof(); got == globalOnly {
		t.Fatal("global fallback must remain active with project discovery disabled")
	}
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE_PROMPT", "true")
	promptDisabled := proof()
	write(globalFallback, "ignored with Claude prompt discovery disabled")
	if got := proof(); got != promptDisabled {
		t.Fatal("disabled Claude compatibility still reads global fallback")
	}
	t.Setenv("OPENCODE_DISABLE_CLAUDE_CODE_SKILLS", "true")
	if got := proof(); got == promptDisabled {
		t.Fatal("changed Claude skills discovery policy retained the original proof")
	}
}

func TestOpenCodeStartupProofBindsLocalGitConfiguration(t *testing.T) {
	for _, layout := range []string{"standalone", "linked"} {
		t.Run(layout, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
			t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
			t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cwd := filepath.Join(root, "worktree")
			common := filepath.Join(cwd, ".git")
			metadata := common
			if layout == "linked" {
				common = filepath.Join(root, "common")
				metadata = filepath.Join(common, "worktrees", "fixture")
			}
			if err := os.MkdirAll(cwd, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(metadata, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(path, contents string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if layout == "linked" {
				write(filepath.Join(cwd, ".git"), "gitdir: "+metadata+"\n")
				write(filepath.Join(metadata, "commondir"), "../..\n")
			}
			write(filepath.Join(common, "opencode"), "fixture\n")
			config := filepath.Join(common, "config")
			worktreeConfig := filepath.Join(metadata, "config.worktree")
			const original = "[extensions]\n worktreeConfig = true\n[core]\n bare = false\n"
			write(config, original)
			proof := func() string {
				t.Helper()
				digest, err := openCodePluginProof(cwd, "fixture", nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				return digest
			}
			initial := proof()
			var launch openCodeSnapshotLaunch
			if captured, err := openCodePluginProof(cwd, "fixture", nil, &openCodeGitSystemSelection{capture: &launch}); err != nil || captured != initial {
				t.Fatalf("launch proof: %q, %v", captured, err)
			}
			byPath := make(map[string]openCodeLocalInput)
			for _, input := range launch.Git.Local {
				if input.ParentInode == 0 {
					t.Fatalf("missing parent identity for %s", input.Path)
				}
				byPath[input.Path] = input
			}
			if bound := byPath[config]; !bound.Present || string(bound.Content) != original {
				t.Fatal("common config bytes did not reach the launch plan")
			}
			if bound, ok := byPath[worktreeConfig]; !ok || bound.Present {
				t.Fatal("absent worktree config did not reach the launch plan")
			}
			if layout == "linked" && (!byPath[filepath.Join(cwd, ".git")].Present ||
				!byPath[filepath.Join(metadata, "commondir")].Present) {
				t.Fatal("linked Git directory pointers did not reach the launch plan")
			}
			write(filepath.Join(metadata, "index"), "live workspace index")
			if proof() != initial {
				t.Fatal("ordinary index edits changed startup proof")
			}
			write(config, original+"[core]\n ignorecase = true\n")
			if proof() == initial {
				t.Fatal("changed repository configuration inherited its proof")
			}
			write(config, original)
			write(worktreeConfig, "[core]\n ignorecase = true\n")
			withWorktreeConfig := proof()
			if withWorktreeConfig == initial {
				t.Fatal("a new worktree configuration inherited the absent input's proof")
			}
			write(worktreeConfig, "[core]\n ignorecase = false\n")
			if proof() == withWorktreeConfig {
				t.Fatal("changed worktree configuration inherited its proof")
			}
			write(worktreeConfig, "[include]\n path = outside\n")
			if _, err := openCodePluginProof(cwd, "fixture", nil, nil); !errors.Is(err, errOpenCodeGitLocalConfig) {
				t.Fatalf("an unverified include was admitted: %v", err)
			}
		})
	}
}
