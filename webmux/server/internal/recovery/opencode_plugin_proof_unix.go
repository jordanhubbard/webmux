//go:build darwin || linux

package recovery

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// openCodePluginProof covers the conventional discovered plugin directories
// before any native API call can import a module. Configured plugin targets
// and imports outside these trees require separate evidence.
func openCodePluginProof(cwd, key string) (string, error) {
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
	roots := []string{configRoot, systemRoot}
	for directory := cwd; ; directory = filepath.Dir(directory) {
		roots = append(roots, filepath.Join(directory, ".opencode"))
		if filepath.Dir(directory) == directory {
			break
		}
	}
	digest := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(digest, "webmux-opencode-discovered-plugins/v1\n")
	encoder := json.NewEncoder(digest)
	entries, bytes := 0, int64(0)
	for _, root := range roots {
		for _, name := range []string{"plugin", "plugins"} {
			directory := filepath.Join(root, name)
			_ = encoder.Encode(directory)
			err := func() error {
				info, err := os.Lstat(directory)
				if os.IsNotExist(err) {
					return encoder.Encode(nil)
				}
				if err != nil {
					return err
				}
				if !info.IsDir() {
					return ErrOpenCodeNotDispatched
				}
				files, err := os.OpenRoot(directory)
				if err != nil {
					return err
				}
				defer files.Close()
				return fs.WalkDir(files.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					entries++
					if entries > 256 {
						return ErrOpenCodeNotDispatched
					}
					_ = encoder.Encode(path)
					if entry.IsDir() {
						return encoder.Encode("directory")
					}
					if !entry.Type().IsRegular() {
						return ErrOpenCodeNotDispatched
					}
					file, err := files.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
					if err != nil {
						return err
					}
					defer file.Close()
					current, err := file.Stat()
					const maxBytes = 16 << 20
					if err != nil || !current.Mode().IsRegular() || current.Size() > maxBytes-bytes {
						return ErrOpenCodeNotDispatched
					}
					_ = encoder.Encode(current.Size())
					n, err := io.Copy(digest, io.LimitReader(file, current.Size()+1))
					if err != nil || n != current.Size() {
						return ErrOpenCodeNotDispatched
					}
					bytes += n
					return nil
				})
			}()
			if err != nil {
				return "", err
			}
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
