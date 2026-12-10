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
	"syscall"
)

// openCodePluginProof covers conventional startup files, discovered plugin
// trees and the original workspace-local configured plugin directories.
func openCodePluginProof(cwd, key string, configured []string) (string, error) {
	if key == "" || !filepath.IsAbs(cwd) {
		return "", ErrOpenCodeNotDispatched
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
	_, _ = io.WriteString(digest, "webmux-opencode-startup/v4\n")
	inputs := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest)}
	// Native feature flags use the channel as a default and can be overridden
	// independently of the files that declare them.
	for _, name := range []string{"OPENCODE_CHANNEL", "OPENCODE_FLAGS"} {
		if err := inputs.addEnvironment(name, os.Getenv(name)); err != nil {
			return "", err
		}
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
