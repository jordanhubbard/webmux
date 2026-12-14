//go:build linux || darwin

package recovery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeInstalledPluginDigestTracksInPlaceHooks(t *testing.T) {
	config := t.TempDir()
	market := t.TempDir()
	plugin := filepath.Join(market, "plugins", "sample")
	root := filepath.Join(config, "plugins")
	t.Setenv("CLAUDE_CODE_PLUGIN_CACHE_DIR", root)
	for _, directory := range []string{plugin, filepath.Join(market, ".claude-plugin"), root} {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string, document any) {
		t.Helper()
		data, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "installed_plugins.json"), map[string]any{
		"version": 2,
		"plugins": map[string]any{"sample@local": []map[string]string{{"installPath": filepath.Join(root, "cache", "sample")}}},
	})
	write(filepath.Join(root, "known_marketplaces.json"), map[string]any{
		"local": map[string]any{"source": map[string]string{"source": "directory"}, "installLocation": market},
	})
	write(filepath.Join(market, claudePluginManifest), map[string]any{
		"plugins": []map[string]string{{"name": "sample", "source": "./plugins/sample"}},
	})
	script := filepath.Join(plugin, "hook.sh")
	write(script, "original")
	baseline := claudeInstalledPluginDigest(config)
	if baseline == "" {
		t.Fatal("could not fingerprint the local marketplace install")
	}
	write(script, "replacement")
	if changed := claudeInstalledPluginDigest(config); changed == "" || changed == baseline {
		t.Fatal("plugin script replacement did not change the fingerprint")
	}
	write(script, "original")
	if restored := claudeInstalledPluginDigest(config); restored != baseline {
		t.Fatal("restoring the original file did not restore the fingerprint")
	}
	if err := os.Chmod(script, 0700); err != nil {
		t.Fatal(err)
	}
	if changed := claudeInstalledPluginDigest(config); changed == "" || changed == baseline {
		t.Fatal("plugin script mode change did not change the fingerprint")
	}
	if err := os.Symlink(script, filepath.Join(plugin, "alias.sh")); err != nil {
		t.Fatal(err)
	}
	if got := claudeInstalledPluginDigest(config); got != "" {
		t.Fatal("a symlinked plugin input was treated as verified")
	}
}

func TestClaudeInlinePluginDigestBindsPathOrderAndContents(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".claude")
	t.Setenv("CLAUDE_CODE_PLUGIN_CACHE_DIR", filepath.Join(config, "plugins"))
	plugin := filepath.Join(home, "inline")
	if err := os.Mkdir(plugin, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hook := filepath.Join(plugin, "hook.sh")
	archive := filepath.Join(home, "inline.zip")
	write(hook, "session setup")
	write(archive, "first archive bytes")
	t.Setenv("CLAUDE_CODE_PLUGIN_DIRS", "~/inline"+string(os.PathListSeparator)+archive)
	baseline := claudePluginInputDigest(config, home, home, nil)
	if baseline == "" {
		t.Fatal("the original inline sources were unavailable")
	}
	write(hook, "updated session setup")
	if changed := claudePluginInputDigest(config, home, home, nil); changed == "" || changed == baseline {
		t.Fatal("an inline script change did not change the fingerprint")
	}
	write(hook, "session setup")
	write(archive, "updated archive bytes")
	if changed := claudePluginInputDigest(config, home, home, nil); changed == "" || changed == baseline {
		t.Fatal("an inline archive change did not change the fingerprint")
	}
	write(archive, "first archive bytes")
	t.Setenv("CLAUDE_CODE_PLUGIN_DIRS", archive+string(os.PathListSeparator)+"~/inline")
	if changed := claudePluginInputDigest(config, home, home, nil); changed == "" || changed == baseline {
		t.Fatal("a change in inline precedence did not change the fingerprint")
	}
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	if unavailable := claudePluginInputDigest(config, home, home, nil); unavailable != "" {
		t.Fatal("a missing inline archive was treated as verified")
	}
}

func TestClaudePluginDataIsBoundWithoutAnInstallRegistry(t *testing.T) {
	config := t.TempDir()
	plugins := filepath.Join(config, "plugins")
	t.Setenv("CLAUDE_CODE_PLUGIN_CACHE_DIR", plugins)
	baseline := claudeInstalledPluginDigest(config)
	if baseline == "" {
		t.Fatal("could not fingerprint a profile without installed plugins")
	}
	data := filepath.Join(plugins, "data", "fixture-inline")
	if err := os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	if empty := claudeInstalledPluginDigest(config); empty != baseline {
		t.Fatal("empty native data directories changed the fingerprint")
	}
	dependency := filepath.Join(data, "startup.sh")
	if err := os.WriteFile(dependency, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	original := claudeInstalledPluginDigest(config)
	if original == "" || original == baseline {
		t.Fatal("the original persistent dependency did not change the fingerprint")
	}
	if err := os.WriteFile(dependency, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if changed := claudeInstalledPluginDigest(config); changed == "" || changed == original {
		t.Fatal("replacing the persistent dependency did not change the fingerprint")
	}
	if err := os.Symlink(dependency, filepath.Join(data, "redirect.sh")); err != nil {
		t.Fatal(err)
	}
	if unavailable := claudeInstalledPluginDigest(config); unavailable != "" {
		t.Fatal("a linked plugin dependency was treated as verified")
	}
}
