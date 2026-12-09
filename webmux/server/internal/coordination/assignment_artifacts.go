package coordination

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const workInputManifest = ".webmux/work-inputs.json"
const maxWorkInputBytes = 32 << 20

type declaredWorkInput struct {
	Path   string `json:"path"`
	Bytes  *int64 `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// The declaration belongs to the frozen commit, never the mutable working file.
// Source readback identifies the already-retained inputs without requiring local
// build artifacts to remain unchanged while the source continues its own work.
func inspectWorkArtifacts(ctx context.Context, directory, commit string, verify bool, expectedRoot os.FileInfo, run func(string, ...string) (string, error)) (string, error) {
	entry, err := run("assignment.context-artifact-entry", "ls-tree", commit, "--", workInputManifest)
	if err != nil {
		return "", ErrRepository
	}
	if entry == "" {
		return "", nil
	}
	fields := strings.Fields(entry)
	if len(fields) != 4 || fields[0] != "100644" && fields[0] != "100755" || fields[1] != "blob" || (!validHex(fields[2], 20) && !validHex(fields[2], 32)) || fields[3] != workInputManifest {
		return "", ErrRepository
	}
	raw, err := run("assignment.context-artifact-manifest", "show", commit+":"+workInputManifest)
	if err != nil || len(raw) > 32<<10 || !uniqueWorkInputJSON(raw) {
		return "", ErrRepository
	}
	var manifest struct {
		Contract string              `json:"contract"`
		Files    []declaredWorkInput `json:"files"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&manifest) != nil || manifest.Contract != "webmux-work-inputs/v1" || len(manifest.Files) == 0 || len(manifest.Files) > 32 {
		return "", ErrRepository
	}
	seen, total := map[string]bool{}, int64(0)
	for _, file := range manifest.Files {
		key := strings.ToLower(file.Path)
		if !validWorkInputPath(file.Path) || seen[key] || file.Bytes == nil || *file.Bytes < 0 || *file.Bytes > maxWorkInputBytes || !validHex(file.SHA256, 32) {
			return "", ErrRepository
		}
		seen[key] = true
		total += *file.Bytes
		if total > maxWorkInputBytes {
			return "", ErrRepository
		}
	}
	if verify {
		root, err := os.OpenRoot(directory)
		if err != nil {
			return "", ErrRepository
		}
		defer root.Close()
		openedRoot, err := root.Stat(".")
		if err != nil || expectedRoot == nil || !os.SameFile(expectedRoot, openedRoot) {
			return "", ErrRepository
		}
		for _, file := range manifest.Files {
			if err := verifyWorkInput(ctx, root, file); err != nil {
				return "", ErrRepository
			}
		}
	}
	return fields[2], ctx.Err()
}

func validWorkInputPath(name string) bool {
	if name == "" || len(name) > 1024 || name == workInputManifest || path.Clean(name) != name || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "." || part == ".." || strings.EqualFold(part, ".git") || strings.HasSuffix(part, ".") || len(part) > 128 {
			return false
		}
		for _, c := range part {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
				return false
			}
		}
	}
	return true
}

func verifyWorkInput(ctx context.Context, root *os.Root, file declaredWorkInput) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var before os.FileInfo
	parts := strings.Split(file.Path, "/")
	for i := range parts {
		info, err := root.Lstat(filepath.Join(parts[:i+1]...))
		if err != nil || info.Mode()&os.ModeSymlink != 0 || i < len(parts)-1 && !info.IsDir() {
			return ErrRepository
		}
		before = info
	}
	if !before.Mode().IsRegular() || before.Size() != *file.Bytes {
		return ErrRepository
	}
	f, err := openWorkInput(root, filepath.FromSlash(file.Path))
	if err != nil {
		return ErrRepository
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) || opened.Size() != *file.Bytes {
		return ErrRepository
	}
	hash := sha256.New()
	n, err := io.CopyBuffer(hash, &workInputReader{ctx: ctx, reader: io.LimitReader(f, *file.Bytes+1)}, make([]byte, 64<<10))
	after, statErr := f.Stat()
	current, pathErr := root.Lstat(filepath.FromSlash(file.Path))
	if err != nil || statErr != nil || pathErr != nil || n != *file.Bytes || !os.SameFile(opened, current) || !current.Mode().IsRegular() || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) || hex.EncodeToString(hash.Sum(nil)) != file.SHA256 || ctx.Err() != nil {
		return ErrRepository
	}
	return nil
}

type workInputReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *workInputReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// Duplicate keys and trailing JSON values must not create ambiguous declarations.
func uniqueWorkInputJSON(raw string) bool {
	d := json.NewDecoder(strings.NewReader(raw))
	var value func(int) bool
	value = func(depth int) bool {
		if depth > 4 {
			return false
		}
		token, err := d.Token()
		if err != nil {
			return false
		}
		delim, nested := token.(json.Delim)
		if !nested {
			return true
		}
		keys := map[string]bool{}
		for d.More() {
			if delim == '{' {
				token, err = d.Token()
				key, ok := token.(string)
				allowed := depth == 0 && (key == "contract" || key == "files") || depth == 2 && (key == "path" || key == "bytes" || key == "sha256")
				if err != nil || !ok || keys[key] || !allowed {
					return false
				}
				keys[key] = true
			}
			if !value(depth + 1) {
				return false
			}
		}
		end, err := d.Token()
		return err == nil && (delim == '{' && end == json.Delim('}') || delim == '[' && end == json.Delim(']'))
	}
	if !value(0) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}
