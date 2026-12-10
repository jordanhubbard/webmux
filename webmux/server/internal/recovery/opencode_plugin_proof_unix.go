//go:build darwin || linux

package recovery

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
)

// openCodePluginProof covers conventional startup files, discovered plugin
// trees and the original workspace-local configured plugin directories.
func openCodePluginProof(cwd, key string, configured []string) (string, error) {
	if key == "" || !filepath.IsAbs(cwd) {
		return "", ErrOpenCodeNotDispatched
	}
	if err := verifyOpenCodeLoaderEnvironment(); err != nil {
		return "", err
	}
	configRoot := os.Getenv("OPENCODE_CONFIG_DIR")
	if configRoot == "" {
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			xdg = filepath.Join(home, ".config")
		}
		configRoot = filepath.Join(xdg, "opencode")
	}
	if !filepath.IsAbs(configRoot) {
		return "", ErrOpenCodeNotDispatched
	}
	systemRoot := "/etc/opencode"
	if runtime.GOOS == "darwin" {
		systemRoot = "/Library/Application Support/opencode"
	}
	digest := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(digest, "webmux-opencode-startup/v11\n")
	inputs := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest)}
	// Native launch settings can change which files run during startup even
	// when all of those files are unchanged.
	for _, name := range []string{"OPENCODE_CHANNEL", "OPENCODE_TUI_CHANNEL", "OPENCODE_FLAGS"} {
		if err := inputs.addEnvironment(name, os.Getenv(name)); err != nil {
			return "", err
		}
	}
	// OpenCode 2.4.1 gives the newer name precedence even when it is empty.
	projectDisable, set := os.LookupEnv("OPENCODE_CONFIG_PROJECT_DISABLE")
	if !set {
		projectDisable = os.Getenv("OPENCODE_DISABLE_PROJECT_CONFIG")
	}
	if err := inputs.encoder.Encode(projectDisable == "1" || strings.EqualFold(projectDisable, "true")); err != nil {
		return "", err
	}
	// OpenCode's native HTTP client can route a model request through an
	// inherited proxy that does not appear in /api/config. Bind the transport
	// inputs without persisting endpoints, credentials, or exclusion lists.
	for _, name := range []string{
		"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy",
		"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy",
	} {
		if err := inputs.addEnvironment(name, os.Getenv(name)); err != nil {
			return "", err
		}
	}
	// The native catalog can supply a provider endpoint without changing the
	// project config or selected model name. Refuse an override that would
	// fall back to a different catalog because the file cannot be read.
	if catalogPath := os.Getenv("OPENCODE_MODELS_PATH"); catalogPath != "" {
		if err := inputs.addEnvironment("OPENCODE_MODELS_PATH", catalogPath); err != nil {
			return "", err
		}
		if !filepath.IsAbs(catalogPath) {
			// Resolve symlinks before cleaning a relative parent component.
			catalogPath = cwd + string(filepath.Separator) + catalogPath
		}
		resolved, err := filepath.EvalSymlinks(catalogPath)
		if err != nil {
			return "", err
		}
		var catalog bytes.Buffer
		if err := inputs.addStandaloneFile(resolved, &catalog); err != nil {
			return "", err
		}
		data := bytes.TrimLeft(catalog.Bytes(), " \t\r\n")
		if len(data) == 0 || data[0] != '{' || !json.Valid(data) {
			return "", ErrOpenCodeNotDispatched
		}
	}
	if err := inputs.addProjectIdentity(cwd); err != nil {
		return "", err
	}
	tuiRoots, err := inputs.addTUIConfiguration(configRoot, cwd)
	if err != nil {
		return "", err
	}
	configured = append(slices.Clone(configured), tuiRoots...)
	slices.Sort(configured)
	configured = slices.Compact(configured)
	if err := inputs.addPersonalProjectOverlays(filepath.Join(configRoot, "project")); err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		account, err := user.Current()
		if err != nil || account.Username == "" || filepath.Base(account.Username) != account.Username {
			return "", ErrOpenCodeNotDispatched
		}
		const preferences = "/Library/Managed Preferences"
		const profile = "ai.opencode.managed.plist"
		for _, directory := range []string{filepath.Join(preferences, account.Username), preferences} {
			if err := inputs.addManagedPreferences(filepath.Join(directory, profile)); err != nil {
				return "", err
			}
		}
	}
	configDirs := []string{configRoot, systemRoot}
	pluginDirs := make([]string, 0, len(configDirs))
	pluginDirs = append(pluginDirs, configDirs...)
	for directory := cwd; ; directory = filepath.Dir(directory) {
		pluginRoot := filepath.Join(directory, ".opencode")
		configDirs = append(configDirs, directory, pluginRoot)
		pluginDirs = append(pluginDirs, pluginRoot)
		if filepath.Dir(directory) == directory {
			break
		}
	}
	for _, dir := range configDirs {
		for _, name := range []string{"opencode.json", "opencode.jsonc"} {
			if err := inputs.addConfig(filepath.Join(dir, name)); err != nil {
				return "", err
			}
		}
	}
	if explicit := os.Getenv("OPENCODE_CONFIG"); explicit != "" {
		if !filepath.IsAbs(explicit) {
			explicit = filepath.Join(cwd, explicit)
		}
		if err := inputs.addConfig(explicit); err != nil {
			return "", err
		}
	}
	for _, dir := range pluginDirs {
		for _, name := range []string{"plugin", "plugins"} {
			if err := inputs.addTree(filepath.Join(dir, name), false); err != nil {
				return "", err
			}
		}
	}
	if len(configured) != 0 {
		base, err := filepath.EvalSymlinks(cwd)
		if err != nil {
			return "", err
		}
		for _, path := range configured {
			if !validOpenCodePluginRoot(path) {
				return "", ErrOpenCodeNotDispatched
			}
			root, err := filepath.EvalSymlinks(filepath.Join(base, path))
			if err != nil || root != filepath.Join(base, path) {
				return "", ErrOpenCodeNotDispatched
			}
			if err := inputs.addTree(root, true); err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

type openCodeInputProof struct {
	digest  hash.Hash
	encoder *json.Encoder
	entries int
	bytes   int64
}

func (p *openCodeInputProof) addConfig(path string) error {
	var text bytes.Buffer
	if err := p.addStandaloneFile(path, &text); err != nil {
		return err
	}
	return p.addConfigReferences(filepath.Dir(path), text.String())
}

// A cached OpenCode project ID can choose a directory under the global
// project's overlay root. Prove that it cannot address a different root.
func (p *openCodeInputProof) addProjectIdentity(cwd string) error {
	if os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "" {
		return ErrOpenCodeNotDispatched
	}
	base, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	for dir := base; ; dir = filepath.Dir(dir) {
		for _, marker := range []string{".git", ".hg"} {
			path := filepath.Join(dir, marker)
			info, err := os.Lstat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if marker == ".git" {
				path, err = p.openCodeGitCommonDirectory(path, info)
				if err != nil {
					return err
				}
			} else if !info.IsDir() {
				return ErrOpenCodeNotDispatched
			}
			cached, err := p.startupInputText(filepath.Join(path, "opencode"))
			if err != nil || !openCodeOverlayLeaf(strings.TrimSpace(cached)) {
				return ErrOpenCodeNotDispatched
			}
			return nil
		}
		if filepath.Dir(dir) == dir {
			return p.encoder.Encode(nil)
		}
	}
}

func openCodeOverlayLeaf(id string) bool {
	return id != "." && id != ".." && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_')
	}) < 0
}

func (p *openCodeInputProof) openCodeGitCommonDirectory(dotGit string, info fs.FileInfo) (string, error) {
	gitDir := dotGit
	if info.Mode().IsRegular() {
		pointer, err := p.startupInputText(dotGit)
		target, ok := strings.CutPrefix(strings.TrimRight(pointer, "\r\n"), "gitdir: ")
		if err != nil || !ok || target == "" || strings.ContainsAny(target, "\r\n\x00") {
			return "", ErrOpenCodeNotDispatched
		}
		gitDir = openCodeRelativePath(filepath.Dir(dotGit), target)
	} else if !info.IsDir() {
		return "", ErrOpenCodeNotDispatched
	}
	canonical, err := filepath.EvalSymlinks(gitDir)
	if err != nil || canonical != gitDir {
		return "", ErrOpenCodeNotDispatched
	}
	if common := os.Getenv("GIT_COMMON_DIR"); common != "" {
		if !filepath.IsAbs(common) {
			return "", ErrOpenCodeNotDispatched
		}
		if err := p.addEnvironment("GIT_COMMON_DIR", common); err != nil {
			return "", err
		}
		return filepath.Clean(common), nil
	}
	common, err := p.startupInputText(filepath.Join(gitDir, "commondir"))
	common = strings.TrimRight(common, "\r\n")
	if err != nil || common == "" {
		return gitDir, err
	}
	if strings.ContainsAny(common, "\r\n\x00") {
		return "", ErrOpenCodeNotDispatched
	}
	return openCodeRelativePath(gitDir, common), nil
}

func openCodeRelativePath(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

func (p *openCodeInputProof) startupInputText(path string) (string, error) {
	var text bytes.Buffer
	err := p.addStandaloneFile(path, &text)
	return text.String(), err
}

// The selected ID can change with Git origin or history, so cover every
// eligible personal overlay inside the verified root.
func (p *openCodeInputProof) addPersonalProjectOverlays(path string) error {
	directory, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if os.IsNotExist(err) {
		return p.encoder.Encode([]any{path, nil})
	}
	if err != nil {
		return err
	}
	defer directory.Close()
	const maxDirectories = 256
	entries, err := directory.ReadDir(maxDirectories + 1)
	if err != nil && err != io.EOF || len(entries) > maxDirectories {
		return ErrOpenCodeNotDispatched
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	_ = p.encoder.Encode([]any{path, len(entries)})
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			return ErrOpenCodeNotDispatched
		}
		if !entry.IsDir() {
			continue
		}
		root := filepath.Join(path, entry.Name())
		for _, name := range []string{"opencode.json", "opencode.jsonc"} {
			if err := p.addConfig(filepath.Join(root, name)); err != nil {
				return err
			}
		}
		for _, name := range []string{"plugin", "plugins"} {
			if err := p.addTree(filepath.Join(root, name), false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *openCodeInputProof) addStandaloneFile(path string, content io.Writer) error {
	_ = p.encoder.Encode(path)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return p.encoder.Encode(nil)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrOpenCodeNotDispatched
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	return p.addFile(parent, filepath.Base(path), content)
}

func (p *openCodeInputProof) addTree(path string, required bool) error {
	_ = p.encoder.Encode(path)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) && !required {
		return p.encoder.Encode(nil)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrOpenCodeNotDispatched
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			p.entries++
			if p.entries > 256 {
				return ErrOpenCodeNotDispatched
			}
			_ = p.encoder.Encode(path)
			return p.encoder.Encode("directory")
		}
		if !entry.Type().IsRegular() {
			return ErrOpenCodeNotDispatched
		}
		return p.addFile(root, path, nil)
	})
}

const maxOpenCodeProofBytes = 16 << 20

func (p *openCodeInputProof) addFile(root *os.Root, path string, content io.Writer) error {
	p.entries++
	if p.entries > 256 {
		return ErrOpenCodeNotDispatched
	}
	_ = p.encoder.Encode(path)
	file, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil || !current.Mode().IsRegular() || current.Size() > maxOpenCodeProofBytes-p.bytes {
		return ErrOpenCodeNotDispatched
	}
	_ = p.encoder.Encode(current.Size())
	writer := io.Writer(p.digest)
	if content != nil {
		writer = io.MultiWriter(writer, content)
	}
	n, err := io.Copy(writer, io.LimitReader(file, current.Size()+1))
	if err != nil || n != current.Size() {
		return ErrOpenCodeNotDispatched
	}
	p.bytes += n
	return nil
}
