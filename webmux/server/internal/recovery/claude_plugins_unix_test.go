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
