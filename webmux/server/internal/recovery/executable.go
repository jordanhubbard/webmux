package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"
)

// NativeExecutable binds the program selected on the original terminal's PATH.
// It records no PATH contents, environment credentials or provider transcripts.
// This identifies the entrypoint, not its interpreter or every runtime dependency.
type NativeExecutable struct {
	Path   string `json:"path" yaml:"path"`
	SHA256 string `json:"sha256" yaml:"sha256"`
}

func (e *NativeExecutable) validate() error {
	if e == nil || !filepath.IsAbs(e.Path) || len(e.Path) > 4096 || strings.ContainsFunc(e.Path, unicode.IsControl) || len(e.SHA256) != 64 {
		return errors.New("invalid native executable identity")
	}
	decoded, err := hex.DecodeString(e.SHA256)
	if err != nil || len(decoded) != sha256.Size || strings.ToLower(e.SHA256) != e.SHA256 {
		return errors.New("invalid native executable digest")
	}
	return nil
}

func readNativeExecutable(ctx context.Context, path string) (*NativeExecutable, error) {
	return readNativeExecutableInto(ctx, path, nil)
}

// Hash and optionally copy the same bytes from an open executable.
func readNativeExecutableInto(ctx context.Context, path string, destination io.Writer) (*NativeExecutable, error) {
	// A cold read of a stock Windows Codex executable can exceed two seconds.
	// Bound the full digest read and honor any earlier caller deadline.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("native executable is unavailable or non-regular")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	before, err := f.Stat()
	const limit = 1 << 30
	if err != nil || !before.Mode().IsRegular() || before.Size() > limit || (runtime.GOOS != "windows" && before.Mode()&0111 == 0) {
		return nil, errors.New("native executable is unavailable or too large")
	}
	hash := sha256.New()
	var output io.Writer = hash
	if destination != nil {
		output = io.MultiWriter(hash, destination)
	}
	// Larger reads reduce the cost of verifying stock binaries on compressed
	// Windows volumes. Keep smaller allocations for small executables.
	buf := make([]byte, min(1<<20, max(64<<10, before.Size())))
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, readErr := f.Read(buf)
		total += int64(n)
		if total > limit {
			return nil, errors.New("native executable is too large")
		}
		if _, err := output.Write(buf[:n]); err != nil {
			return nil, err
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
	}
	after, err := f.Stat()
	current, pathErr := os.Stat(path)
	if err != nil || pathErr != nil || !os.SameFile(before, current) || before.Size() != total || before.Size() != after.Size() || before.ModTime() != after.ModTime() || before.Mode() != after.Mode() {
		return nil, errors.New("native executable changed while being observed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	identity := &NativeExecutable{Path: path, SHA256: hex.EncodeToString(hash.Sum(nil))}
	if err := identity.validate(); err != nil {
		return nil, err
	}
	return identity, nil
}

func bindNativeExecutable(c *NativeConfiguration, binary string) {
	identity, err := readNativeExecutable(context.Background(), binary)
	if err != nil {
		if c.ManualReason == "" {
			c.ManualReason = "The original coding CLI executable could not be verified. Restore this invocation manually."
		}
		return
	}
	c.Version, c.Executable = 2, identity
}

// Legacy snapshots retain their existing PATH resolution. A v2 binding only
// admits the original executable bytes.
func configuredNativeCLI(ctx context.Context, name string, c *NativeConfiguration) (string, error) {
	if c == nil {
		return OriginalCLI(name)
	}
	if err := c.Validate(CLIName(name)); err != nil {
		return "", err
	}
	if c.Executable == nil {
		return OriginalCLI(name)
	}
	identity, err := readNativeExecutable(ctx, c.Executable.Path)
	if err == nil && *identity == *c.Executable {
		return identity.Path, nil
	}
	if CLIName(name) == "claude" && runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		if path := retainedClaudeExecutable(ctx, c.Executable.SHA256); path != "" {
			return path, nil
		}
	}
	return "", errors.New("the original coding CLI executable is missing or changed; recover manually after verifying the provider upgrade")
}

// A prior stock runtime can be placed in the execution account's private cache
// without replacing its current Claude installation. The saved digest selects
// the candidate and must match the file on every preflight and launch.
func retainedClaudeExecutable(ctx context.Context, digest string) string {
	cache, err := HostCacheRoot()
	if err != nil {
		return ""
	}
	cache, err = filepath.EvalSymlinks(cache)
	if err != nil {
		return ""
	}
	releases := filepath.Join(cache, "webmux", "recovery", "claude-runtimes")
	release := filepath.Join(releases, digest)
	for _, directory := range []string{filepath.Dir(releases), releases, release} {
		info, err := os.Lstat(directory)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return ""
		}
	}
	path := filepath.Join(release, "claude")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return ""
	}
	identity, err := readNativeExecutable(ctx, path)
	if err != nil || identity.Path != path || identity.SHA256 != digest {
		return ""
	}
	return path
}
