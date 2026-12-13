package recovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const claudePluginManifest = ".claude-plugin/marketplace.json"

type claudeMarketplace struct {
	Source   json.RawMessage `json:"source"`
	Location string          `json:"installLocation"`
}

// Include the ordered inline paths because an inline plugin can shadow an
// installed plugin with the same name. Archive bytes are sampled without extraction.
func claudePluginInputDigest(config, home, cwd string, explicit []string) string {
	installed := claudeInstalledPluginDigest(config)
	if installed == "" {
		return ""
	}
	inline := os.Getenv("CLAUDE_CODE_PLUGIN_DIRS")
	environment := filepath.SplitList(inline)
	paths := append(environment, explicit...)
	if len(paths) > 128 {
		return ""
	}
	files := make(map[string]claudePluginFile)
	var budget int64 = 16 << 20
	entriesLeft := 1024
	for i, path := range paths {
		if i < len(environment) && !filepath.IsAbs(path) && path != "~" && !strings.HasPrefix(path, "~/") {
			return ""
		}
		path = claudePluginPath(path, home, cwd)
		if !filepath.IsAbs(path) || filepath.Dir(path) == path {
			return ""
		}
		info, err := os.Lstat(path)
		if err != nil {
			return ""
		}
		if info.IsDir() {
			if !collectClaudePluginFiles(path, files, &entriesLeft, &budget, true) {
				return ""
			}
			continue
		}
		if !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".zip") {
			return ""
		}
		data, ok := readClaudeSettingsFile(path, budget)
		if !ok || data == nil {
			return ""
		}
		named, err := os.Lstat(path)
		if err != nil || !os.SameFile(info, named) || info.Mode() != named.Mode() ||
			info.Size() != named.Size() || !info.ModTime().Equal(named.ModTime()) {
			return ""
		}
		budget -= int64(len(data))
		files[path] = claudePluginFile{Mode: info.Mode(), Digest: sumClaudePluginFile(data)}
	}
	data, _ := json.Marshal(struct {
		Installed string
		Inline    string
		Explicit  []string
		Files     map[string]claudePluginFile
	}{installed, inline, explicit, files})
	return sumClaudePluginFile(data)
}

func claudePluginPath(path, home, cwd string) string {
	if path == "~" {
		return home
	}
	if relative, found := strings.CutPrefix(path, "~/"); found {
		return filepath.Join(home, relative)
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

// Sample the installed plugin files that a new Claude process can read.
// Programs and files outside the plugin roots remain outside this fingerprint.
func claudeInstalledPluginDigest(config string) string {
	root := os.Getenv("CLAUDE_CODE_PLUGIN_CACHE_DIR")
	if root == "" {
		root = filepath.Join(config, "plugins")
	}
	if !filepath.IsAbs(root) {
		return ""
	}
	data, ok := readClaudeSettingsFile(filepath.Join(root, "installed_plugins.json"), 2<<20)
	if !ok {
		return ""
	}
	files := make(map[string]claudePluginFile)
	dirs := make(map[string]bool)
	// Native hooks can execute dependencies from the shared plugin data root.
	// It may exist for an inline plugin even when there is no install registry.
	persistent := filepath.Join(root, "data")
	if _, err := os.Lstat(persistent); err == nil {
		// Claude provisions empty data directories at startup. An empty
		// directory contributes no dependency files to the proof.
		dirs[persistent] = false
	} else if !os.IsNotExist(err) {
		return ""
	}
	if data == nil {
		return digestClaudePluginDirectories(dirs, files)
	}
	var registry struct {
		Version int `json:"version"`
		Plugins map[string][]struct {
			Path string `json:"installPath"`
		} `json:"plugins"`
	}
	if json.Unmarshal(data, &registry) != nil || registry.Version != 2 || len(registry.Plugins) > 128 {
		return ""
	}
	files["installed_plugins.json"] = claudePluginFile{Digest: sumClaudePluginFile(data)}
	data, ok = readClaudeSettingsFile(filepath.Join(root, "known_marketplaces.json"), 2<<20)
	if !ok {
		return ""
	}
	var markets map[string]claudeMarketplace
	if data != nil && json.Unmarshal(data, &markets) != nil {
		return ""
	}
	for id, installs := range registry.Plugins {
		name, marketplace, separated := strings.Cut(id, "@")
		market, known := markets[marketplace]
		if !separated || !known || name == "" || len(installs) == 0 || len(installs) > 128 {
			return ""
		}
		var source struct {
			Kind string `json:"source"`
		}
		if json.Unmarshal(market.Source, &source) != nil || source.Kind == "" {
			return ""
		}
		marketIdentity, _ := json.Marshal(market)
		files["marketplace:"+marketplace] = claudePluginFile{Digest: sumClaudePluginFile(marketIdentity)}
		if source.Kind == "directory" || source.Kind == "file" {
			location, manifest, ok := claudeLocalPluginPath(market, source.Kind, name)
			if !ok {
				return ""
			}
			files[manifest.Path] = claudePluginFile{Digest: manifest.Digest}
			if location != "" {
				dirs[location] = true
				if len(dirs) > 128 {
					return ""
				}
				// Claude loads a relative local marketplace entry in place,
				// even when its installation record also names a cache path.
				continue
			}
		}
		for _, installed := range installs {
			relative, err := filepath.Rel(filepath.Join(root, "cache"), installed.Path)
			if err != nil || relative == "." || !filepath.IsLocal(relative) {
				return ""
			}
			dirs[installed.Path] = true
			if len(dirs) > 128 {
				return ""
			}
		}
	}
	return digestClaudePluginDirectories(dirs, files)
}

func digestClaudePluginDirectories(dirs map[string]bool, files map[string]claudePluginFile) string {
	var budget int64 = 16 << 20
	entriesLeft := 1024
	for directory, includeDirectories := range dirs {
		if !collectClaudePluginFiles(directory, files, &entriesLeft, &budget, includeDirectories) {
			return ""
		}
	}
	return digestClaudePluginFiles(files)
}

func claudeLocalPluginPath(market claudeMarketplace, kind, name string) (string, struct{ Path, Digest string }, bool) {
	manifest := struct{ Path, Digest string }{Path: market.Location}
	if !filepath.IsAbs(manifest.Path) {
		return "", manifest, false
	}
	if kind == "directory" {
		manifest.Path = filepath.Join(manifest.Path, claudePluginManifest)
	}
	data, ok := readClaudeSettingsFile(manifest.Path, 2<<20)
	if !ok || data == nil {
		return "", manifest, false
	}
	manifest.Digest = sumClaudePluginFile(data)
	var document struct {
		Plugins []struct {
			Name   string          `json:"name"`
			Source json.RawMessage `json:"source"`
		} `json:"plugins"`
	}
	if json.Unmarshal(data, &document) != nil {
		return "", manifest, false
	}
	for _, plugin := range document.Plugins {
		if plugin.Name != name {
			continue
		}
		if len(plugin.Source) == 0 {
			return "", manifest, false
		}
		if plugin.Source[0] == '{' {
			return "", manifest, true
		}
		var directory string
		if json.Unmarshal(plugin.Source, &directory) != nil || !filepath.IsLocal(directory) || directory == "." {
			return "", manifest, false
		}
		base := market.Location
		if kind == "file" {
			base = filepath.Dir(base)
		}
		return filepath.Join(base, directory), manifest, true
	}
	return "", manifest, false
}

type claudePluginFile struct {
	Mode   os.FileMode
	Digest string
}

func collectClaudePluginFiles(directory string, files map[string]claudePluginFile, entriesLeft *int, budget *int64, includeDirectories bool) bool {
	pending := []string{directory}
	for len(pending) != 0 {
		path := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return false
		}
		dir, err := os.Open(path)
		if err != nil {
			return false
		}
		opened, openErr := dir.Stat()
		children, readErr := dir.ReadDir(*entriesLeft + 1)
		dir.Close()
		if openErr != nil || !os.SameFile(info, opened) ||
			(readErr != nil && readErr != io.EOF) || len(children) > *entriesLeft {
			return false
		}
		*entriesLeft -= len(children)
		if includeDirectories {
			files[path] = claudePluginFile{Mode: info.Mode()}
		}
		for _, child := range children {
			childPath := filepath.Join(path, child.Name())
			if child.IsDir() {
				pending = append(pending, childPath)
				continue
			}
			before, err := child.Info()
			if err != nil || !before.Mode().IsRegular() {
				return false
			}
			data, ok := readClaudeSettingsFile(childPath, *budget)
			if !ok || data == nil {
				return false
			}
			after, err := os.Lstat(childPath)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() ||
				before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				return false
			}
			*budget -= int64(len(data))
			files[childPath] = claudePluginFile{Mode: before.Mode(), Digest: sumClaudePluginFile(data)}
		}
		current, err := os.Lstat(path)
		if err != nil || !os.SameFile(info, current) || info.Mode() != current.Mode() ||
			!info.ModTime().Equal(current.ModTime()) {
			return false
		}
	}
	return true
}

func digestClaudePluginFiles(files map[string]claudePluginFile) string {
	data, _ := json.Marshal(files)
	return sumClaudePluginFile(data)
}

func sumClaudePluginFile(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
