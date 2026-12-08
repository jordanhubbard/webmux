//go:build linux

// Package handoffadmission provisions receiver-local configuration before source
// shutdown. Its receipt is not native readiness, execution custody or stop proof.
package handoffadmission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

type entry struct {
	Name  string `json:"name"`
	SHA   string `json:"sha256"`
	Bytes int    `json:"bytes"`
}
type receipt struct {
	Contract      string  `json:"contract"`
	Admission     string  `json:"admission"`
	Configuration string  `json:"configuration"`
	Files         []entry `json:"files"`
}

func digest(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func bytesDigest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func verifyNames(root *os.Root, files []entry) error {
	expected := map[string]bool{"handoff-context.json": true}
	for i, e := range files {
		if i == 0 && e.Name != "config.toml" || i == 1 && e.Name != "auth.json" || i > 1 {
			return plane.ErrTaskConflict
		}
		expected[e.Name] = true
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !expected[e.Name()] {
			return plane.ErrTaskConflict
		}
	}
	return nil
}
func private(dir string) bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return false
	}
	for {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return false
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (st.Uid != 0 && st.Uid != uint32(os.Geteuid())) || (info.Mode().Perm()&0022 != 0 && !(st.Uid == 0 && info.Mode()&os.ModeSticky != 0)) {
			return false
		}
		next := filepath.Dir(dir)
		if next == dir {
			return true
		}
		dir = next
	}
}
func read(root *os.Root, name string, max int64) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || info.Mode().Perm()&0077 != 0 || info.Size() < 1 || info.Size() > max {
		return nil, plane.ErrUnauthorized
	}
	raw, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(raw)) > max || int64(len(raw)) != info.Size() {
		return nil, plane.ErrTaskConflict
	}
	return raw, nil
}
func create(root *os.Root, name string, raw []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if os.IsExist(err) {
		old, e := read(root, name, 256<<10)
		if e != nil {
			return e
		}
		if !reflect.DeepEqual(old, raw) {
			return plane.ErrTaskConflict
		}
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func Paths(w handoffpolicy.Worker, id string, source plane.HandoffSourceRoute) plane.DestinationLaunch {
	base := filepath.Join(w.WorkRoot, "migration-"+id)
	return plane.DestinationLaunch{SourceRoute: source, Binary: w.Binary, BinarySHA256: w.BinarySHA256, AccountHome: w.AccountHome, NativeHome: filepath.Join(base, "native"), RuntimeBase: w.RuntimeRoot, SupervisorDirectory: filepath.Join(base, "supervisor"), ImportStore: filepath.Join(base, "imports")}
}

// Prepare copies only local config/auth, never another host's auth or any
// sessions/goals/history. Exclusive writes reconcile identical partial copies.
func Prepare(ctx context.Context, r plane.MigrationAdmission, w handoffpolicy.Worker, assert func() error) (string, error) {
	if !r.Valid() || assert == nil || ctx.Err() != nil || assert() != nil || r.Launch != Paths(w, r.Proposal.ID, r.SourceRoute) || !private(w.WorkRoot) || !private(w.RuntimeRoot) || !private(w.TemplateHome) {
		return "", plane.ErrUnauthorized
	}
	for _, dir := range []string{filepath.Dir(r.Launch.NativeHome), r.Launch.NativeHome, r.Launch.SupervisorDirectory, r.Launch.ImportStore} {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if !private(dir) {
			return "", plane.ErrUnauthorized
		}
		info, err := os.Stat(dir)
		if err != nil || info.Mode().Perm() != 0700 {
			return "", plane.ErrUnauthorized
		}
	}
	if err := native.QualifyManagedLaunch(native.ManagedLaunch{Binary: w.Binary, BinarySHA256: w.BinarySHA256, AccountHome: w.AccountHome, NativeHome: r.Launch.NativeHome, Directory: r.Launch.ImportStore, RuntimeBase: w.RuntimeRoot}); err != nil {
		return "", err
	}
	template, err := os.OpenRoot(w.TemplateHome)
	if err != nil {
		return "", err
	}
	defer template.Close()
	target, err := os.OpenRoot(r.Launch.NativeHome)
	if err != nil {
		return "", err
	}
	defer target.Close()
	// These allocations have never hosted a native worker at preflight. Existing
	// supervisor/import data requires the admitted lifecycle, not a new preflight.
	for _, dir := range []string{r.Launch.SupervisorDirectory, r.Launch.ImportStore} {
		rows, err := os.ReadDir(dir)
		if err != nil || len(rows) != 0 {
			return "", plane.ErrTaskConflict
		}
	}
	if err := verifyNames(target, []entry{{Name: "config.toml"}, {Name: "auth.json"}}); err != nil {
		return "", err
	}
	// Once recorded, reconcile the captured private configuration, not a changed
	// template. Native credential refresh after actual admission is not re-copied.
	if raw, err := read(target, "handoff-context.json", 16<<10); err == nil {
		var saved receipt
		if json.Unmarshal(raw, &saved) != nil || saved.Contract != "webmux-native-home/v1" || saved.Admission != r.Proposal.ID || saved.Configuration != r.Configuration || len(saved.Files) < 1 || len(saved.Files) > 2 {
			return "", plane.ErrTaskConflict
		}
		if err := verifyNames(target, saved.Files); err != nil {
			return "", err
		}
		for i, e := range saved.Files {
			if (i == 0 && e.Name != "config.toml") || (i == 1 && e.Name != "auth.json") {
				return "", plane.ErrTaskConflict
			}
			raw, err := read(target, e.Name, 256<<10)
			if err != nil || len(raw) != e.Bytes || bytesDigest(raw) != e.SHA {
				return "", plane.ErrTaskConflict
			}
		}
		if assert() != nil || ctx.Err() != nil {
			return "", plane.ErrUnauthorized
		}
		return digest(saved), nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	saved := receipt{Contract: "webmux-native-home/v1", Admission: r.Proposal.ID, Configuration: r.Configuration, Files: []entry{}}
	for _, name := range []string{"config.toml", "auth.json"} {
		raw, err := read(template, name, 256<<10)
		if os.IsNotExist(err) && name == "auth.json" {
			continue
		}
		if err != nil {
			return "", err
		}
		if assert() != nil || ctx.Err() != nil {
			return "", plane.ErrUnauthorized
		}
		if err = create(target, name, raw); err != nil {
			return "", err
		}
		saved.Files = append(saved.Files, entry{Name: name, SHA: bytesDigest(raw), Bytes: len(raw)})
	}
	if err := verifyNames(target, saved.Files); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(saved)
	if err = create(target, "handoff-context.json", raw); err != nil {
		return "", err
	}
	if assert() != nil || ctx.Err() != nil {
		return "", plane.ErrUnauthorized
	}
	return digest(saved), nil
}
