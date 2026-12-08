// Package handoffcheckpoint seals task context without copying native account
// homes, credentials, sockets or running-process state. Its callers establish
// task authority and a frozen execution domain before capture. Import never
// executes work or accepts a source-stop assertion from archive contents.
package handoffcheckpoint

import (
	"archive/tar"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const Contract = "webmux-handoff-checkpoint/v1"
const ResultPurpose = "result"
const maxManifest = 16 << 20
const maxGoal = 4 << 20

var (
	ErrInvalid     = errors.New("invalid handoff checkpoint")
	ErrChanged     = errors.New("checkpoint source changed or no longer matches its task")
	ErrLimit       = errors.New("checkpoint exceeds configured size or entry limits")
	ErrUnsupported = errors.New("checkpoint contains unsupported filesystem or native context")
)

type Limits struct {
	Bytes     int64
	FileBytes int64
	Entries   int
}

func (l Limits) normalized() (Limits, error) {
	if l.Bytes == 0 {
		l.Bytes = 256 << 20
	}
	if l.FileBytes == 0 {
		l.FileBytes = min(64<<20, l.Bytes)
	}
	if l.Entries == 0 {
		l.Entries = 16384
	}
	if l.Bytes < 1 || l.Bytes > 1<<30 || l.FileBytes < 1 || l.FileBytes > l.Bytes || l.Entries < 1 || l.Entries > 65536 {
		return l, ErrLimit
	}
	return l, nil
}

// Binding is supplied by the original task ledger and fresh native observation,
// never reconstructed from a task title, CWD or model-produced archive fields.
type Binding struct {
	Purpose           string `json:"purpose,omitempty"`
	Task              string `json:"original_task_id"`
	Owner             string `json:"owner"`
	SourceNode        string `json:"source_node_id"`
	Thread            string `json:"native_thread_id"`
	OriginalGoal      string `json:"original_goal_id"`
	CurrentGoal       string `json:"current_goal_id"`
	NativeRevision    string `json:"native_scope_revision"`
	NativeIncarnation string `json:"native_incarnation"`
	ScopeSHA256       string `json:"original_scope_sha256"`
}

func text(s string, max int) bool {
	return s != "" && len(s) <= max && utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}
func digest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func hexText(s string, bytes int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == bytes && s == strings.ToLower(s)
}
func (b Binding) valid() bool {
	return (b.Purpose == "" || b.Purpose == ResultPurpose) && hexText(b.Task, 32) && text(b.Owner, 256) && hexText(b.SourceNode, 16) && text(b.Thread, 192) && text(b.OriginalGoal, 192) && text(b.CurrentGoal, 192) && hexText(b.NativeRevision, 32) && hexText(b.NativeIncarnation, 32) && hexText(b.ScopeSHA256, 32)
}

// Goal is private capsule data, not the owner/status API projection. Original
// scope text is preserved explicitly; native rollout import omits this record.
type Goal struct {
	Thread    string `json:"threadId"`
	Created   int64  `json:"createdAt"`
	Objective string `json:"objective"`
	Status    string `json:"status"`
	Tokens    int64  `json:"tokensUsed"`
	Seconds   int64  `json:"timeUsedSeconds"`
	Budget    *int64 `json:"tokenBudget"`
}

func (g Goal) id() string { return "goal:" + strconv.FormatInt(g.Created, 10) }
func (g Goal) valid() bool {
	return text(g.Thread, 192) && g.Created > 0 && strings.TrimSpace(g.Objective) != "" && len(g.Objective) <= 256<<10 && utf8.ValidString(g.Objective) && (g.Status == "active" || g.Status == "paused" || g.Status == "complete") && g.Tokens >= 0 && g.Seconds >= 0 && (g.Budget == nil || *g.Budget >= 0)
}

// Accounting retains the canonical original goal and cumulative usage from
// earlier execution incarnations. It never resets an original budget when a
// destination creates its native continuation goal.
type Accounting struct {
	Generation         uint64 `json:"execution_generation"`
	PreviousCheckpoint string `json:"previous_checkpoint_sha256,omitempty"`
	Original           Goal   `json:"original"`
	Current            Goal   `json:"current"`
	PriorTokens        int64  `json:"prior_tokens_used"`
	PriorSeconds       int64  `json:"prior_time_used_seconds"`
}

func (a Accounting) valid(b Binding) bool {
	if !b.valid() || !a.Original.valid() || a.Original.Status == "complete" || !a.Current.valid() || (b.Purpose == "" && a.Current.Status != "paused") || (b.Purpose == ResultPurpose && a.Current.Status != "complete") || a.Original.Thread != b.Thread || a.Current.Thread != b.Thread || a.Original.id() != b.OriginalGoal || a.Current.id() != b.CurrentGoal || a.Original.Objective != a.Current.Objective || a.PriorTokens < 0 || a.PriorSeconds < 0 || a.PriorTokens > math.MaxInt64-a.Current.Tokens || a.PriorSeconds > math.MaxInt64-a.Current.Seconds {
		return false
	}
	raw, _ := json.Marshal([]any{b.Thread, b.CurrentGoal, digest([]byte(a.Current.Objective))})
	if digest(raw) != b.NativeRevision {
		return false
	}
	if a.Generation == 0 {
		return a.PreviousCheckpoint == "" && a.Original.Created == a.Current.Created && a.PriorTokens == 0 && a.PriorSeconds == 0 && a.Current.Tokens >= a.Original.Tokens && a.Current.Seconds >= a.Original.Seconds && reflect.DeepEqual(a.Original.Budget, a.Current.Budget)
	}
	// Native goal IDs contain wall-clock seconds, so a destination can create
	// the same ID in the same second (or an earlier timestamp on a skewed host).
	// Explicit lineage, not timestamp ordering, distinguishes continuations.
	if !hexText(a.PreviousCheckpoint, 32) || a.PriorTokens < a.Original.Tokens || a.PriorSeconds < a.Original.Seconds {
		return false
	}
	if a.Original.Budget == nil {
		return a.Current.Budget == nil
	}
	remaining := *a.Original.Budget - a.PriorTokens
	if remaining < 0 {
		remaining = 0
	}
	return a.Current.Budget != nil && *a.Current.Budget == remaining
}

// RemainingBudget reports the canonical remaining allowance, not a fresh
// native budget. A non-nil zero prohibits destination inference admission.
func (a Accounting) RemainingBudget() *int64 {
	if a.Original.Budget == nil {
		return nil
	}
	remaining := int64(0)
	if *a.Original.Budget >= 0 && a.PriorTokens >= 0 && a.Current.Tokens >= 0 && a.PriorTokens < *a.Original.Budget {
		available := *a.Original.Budget - a.PriorTokens
		if a.Current.Tokens < available {
			remaining = available - a.Current.Tokens
		}
	}
	return &remaining
}

type Entry struct {
	Name   string `json:"name"`
	Dir    bool   `json:"directory,omitempty"`
	Mode   uint32 `json:"mode"`
	Bytes  int64  `json:"bytes"`
	MTime  int64  `json:"mtime_unix_nano"`
	SHA256 string `json:"sha256,omitempty"`
	info   os.FileInfo
}
type Manifest struct {
	Contract         string  `json:"contract"`
	Binding          Binding `json:"binding"`
	AccountingSHA256 string  `json:"goal_accounting_sha256"`
	Rollout          string  `json:"native_rollout_relative_path"`
	WorkspaceMode    uint32  `json:"workspace_mode"`
	WorkspaceMTime   int64   `json:"workspace_mtime_unix_nano"`
	Entries          []Entry `json:"entries"`
}
type Receipt struct {
	Contract         string  `json:"contract"`
	SHA256           string  `json:"checkpoint_sha256"`
	ManifestSHA256   string  `json:"manifest_sha256"`
	AccountingSHA256 string  `json:"goal_accounting_sha256"`
	Binding          Binding `json:"binding"`
	Bytes            int64   `json:"bytes"`
	Entries          int     `json:"entries"`
}
type Source struct {
	Binding           Binding
	Accounting        Accounting
	Directory         string
	ExpectedDirectory os.FileInfo
	NativeHome        string
	Rollout           string // Canonical sessions/YYYY/MM/DD/rollout-...jsonl, never auth state.
	Limits            Limits
}
type Capsule struct {
	Receipt Receipt
	Path    string `json:"-"`
}
type Imported struct {
	Receipt   Receipt
	Directory string `json:"-"`
	Workspace string `json:"-"`
	Context   string `json:"-"`
}

func validName(name string) bool {
	return name != "." && fs.ValidPath(name) && path.Clean(name) == name && len(name) <= 2048 && utf8.ValidString(name) && !strings.ContainsAny(name, "\\:") && !strings.ContainsFunc(name, unicode.IsControl)
}
func validRollout(name string) bool {
	parts := strings.Split(name, "/")
	if len(parts) != 5 || parts[0] != "sessions" || !validName(name) || len(parts[1]) != 4 || len(parts[2]) != 2 || len(parts[3]) != 2 || !strings.HasPrefix(parts[4], "rollout-") || !strings.HasSuffix(parts[4], ".jsonl") {
		return false
	}
	for _, p := range parts[1:4] {
		if _, err := strconv.Atoi(p); err != nil {
			return false
		}
	}
	_, err := time.Parse("2006/01/02", strings.Join(parts[1:4], "/"))
	return err == nil
}
func guard(ctx context.Context, assert func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if assert == nil {
		return ErrInvalid
	}
	return assert()
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

// checkSourceMetadata is shared by preflight and the frozen capture. Preflight
// does not read file contents and cannot establish checkpoint consistency.
func checkSourceMetadata(info os.FileInfo, limit int64) error {
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || !info.ModTime().Equal(time.Unix(0, info.ModTime().UnixNano())) || !supportedFile(info) {
		return ErrUnsupported
	}
	if info.IsDir() {
		if info.Mode().Perm()&0500 != 0500 {
			return ErrUnsupported
		}
		return nil
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0400 == 0 {
		return ErrUnsupported
	}
	if info.Size() < 0 || info.Size() > limit {
		return ErrLimit
	}
	return nil
}

func hashSource(ctx context.Context, root *os.Root, name string, info os.FileInfo, limit int64) (Entry, error) {
	e := Entry{Name: name, Dir: info.IsDir(), Mode: uint32(info.Mode().Perm()), Bytes: info.Size(), MTime: info.ModTime().UnixNano(), info: info}
	if err := checkSourceMetadata(info, limit); err != nil {
		return e, err
	}
	if e.Dir {
		e.Bytes = 0
		return e, nil
	}
	file, err := openSource(root, filepath.FromSlash(name))
	if err != nil {
		return e, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(opened, info) {
		return e, ErrChanged
	}
	h := sha256.New()
	n, err := io.Copy(h, contextReader{ctx, io.LimitReader(file, info.Size()+1)})
	after, statErr := file.Stat()
	if err != nil {
		return e, err
	}
	if statErr != nil || n != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return e, ErrChanged
	}
	e.SHA256 = hex.EncodeToString(h.Sum(nil))
	return e, nil
}

func inventory(ctx context.Context, root *os.Root, l Limits, assert func() error) ([]Entry, int64, error) {
	var entries []Entry
	var total int64
	seen := map[string]bool{}
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if err = guard(ctx, assert); err != nil {
			return err
		}
		if !validName(name) || seen[strings.ToLower(name)] {
			return ErrUnsupported
		}
		seen[strings.ToLower(name)] = true
		info, err := d.Info()
		if err != nil {
			return err
		}
		// A linked .git file and external object alternates cannot be restored
		// as an independent checkout by a raw filesystem snapshot.
		if name == ".git" && !info.IsDir() || name == ".git/objects/info/alternates" {
			return ErrUnsupported
		}
		e, err := hashSource(ctx, root, name, info, l.FileBytes)
		if err != nil {
			return err
		}
		total += e.Bytes
		if len(entries) >= l.Entries || total > l.Bytes {
			return ErrLimit
		}
		entries = append(entries, e)
		return nil
	})
	return entries, total, err
}

// Capture includes all supported workspace files, including ignored, dirty,
// staged and untracked files; it never silently substitutes the clean commit.
// Links, devices, sockets, linked worktrees and external Git object stores are
// refused rather than partially copied. The caller keeps its source frozen.
func Capture(ctx context.Context, store string, in Source, assert func() error) (Capsule, error) {
	var result Capsule
	if !platformSupported {
		return result, ErrUnsupported
	}
	l, err := in.Limits.normalized()
	if err != nil {
		return result, err
	}
	if !in.Binding.valid() || !in.Accounting.valid(in.Binding) || !validRollout(in.Rollout) || !filepath.IsAbs(in.Directory) || !filepath.IsAbs(in.NativeHome) || in.ExpectedDirectory == nil {
		return result, ErrInvalid
	}
	workspacePath, err := filepath.EvalSymlinks(in.Directory)
	if err != nil {
		return result, err
	}
	nativePath, err := filepath.EvalSymlinks(in.NativeHome)
	if err != nil {
		return result, err
	}
	storePath, err := filepath.EvalSymlinks(store)
	if err != nil {
		return result, err
	}
	if containsPath(workspacePath, nativePath) || containsPath(nativePath, workspacePath) || containsPath(workspacePath, storePath) {
		return result, ErrUnsupported
	}
	if err = guard(ctx, assert); err != nil {
		return result, err
	}
	work, err := os.OpenRoot(in.Directory)
	if err != nil {
		return result, err
	}
	defer work.Close()
	info, err := work.Stat(".")
	if err != nil || !os.SameFile(info, in.ExpectedDirectory) {
		return result, ErrChanged
	}
	if info.Mode().Perm()&0500 != 0500 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || !info.ModTime().Equal(time.Unix(0, info.ModTime().UnixNano())) {
		return result, ErrUnsupported
	}
	entries, total, err := inventory(ctx, work, l, assert)
	if err != nil {
		return result, err
	}
	native, err := os.OpenRoot(in.NativeHome)
	if err != nil {
		return result, err
	}
	defer native.Close()
	rolloutInfo, err := native.Lstat(filepath.FromSlash(in.Rollout))
	if err != nil {
		return result, err
	}
	rollout, err := hashSource(ctx, native, in.Rollout, rolloutInfo, l.FileBytes)
	if err != nil {
		return result, err
	}
	if err = validateRolloutSource(native, in.Rollout, in.Binding.Thread, l.FileBytes); err != nil {
		return result, err
	}
	accounting, err := json.Marshal(in.Accounting)
	if err != nil || len(accounting) > maxGoal || int64(len(accounting)) > l.FileBytes {
		return result, ErrLimit
	}
	total += int64(len(accounting)) + rollout.Bytes
	if total > l.Bytes || len(entries)+2 > l.Entries {
		return result, ErrLimit
	}
	manifest := Manifest{Contract: Contract, Binding: in.Binding, AccountingSHA256: digest(accounting), Rollout: in.Rollout, WorkspaceMode: uint32(info.Mode().Perm()), WorkspaceMTime: info.ModTime().UnixNano(), Entries: []Entry{{Name: "context/accounting.json", Mode: 0600, Bytes: int64(len(accounting)), SHA256: digest(accounting)}, {Name: "context/rollout.jsonl", Mode: 0600, Bytes: rollout.Bytes, MTime: rollout.MTime, SHA256: rollout.SHA256, info: rollout.info}}}
	for _, entry := range entries {
		entry.Name = "workspace/" + entry.Name
		manifest.Entries = append(manifest.Entries, entry)
	}
	data, err := json.Marshal(manifest)
	if err != nil || len(data) > maxManifest {
		return result, ErrLimit
	}
	if err = privateStore(store); err != nil {
		return result, err
	}
	file, err := os.CreateTemp(store, ".capture-")
	if err != nil {
		return result, err
	}
	defer func() { file.Close(); os.Remove(file.Name()) }()
	hash := sha256.New()
	writer := tar.NewWriter(io.MultiWriter(file, hash))
	if err = writeBytes(writer, "manifest.json", data); err != nil {
		return result, err
	}
	if err = writeBytes(writer, "context/accounting.json", accounting); err != nil {
		return result, err
	}
	rollout.Name = "context/rollout.jsonl"
	rollout.Mode = 0600
	if err = writeSource(ctx, writer, native, in.Rollout, rollout); err != nil {
		return result, err
	}
	for _, entry := range manifest.Entries[2:] {
		if err = guard(ctx, assert); err != nil {
			return result, err
		}
		if err = writeSource(ctx, writer, work, strings.TrimPrefix(entry.Name, "workspace/"), entry); err != nil {
			return result, err
		}
	}
	// Detect additions/removals and external mutations while the copy was made.
	after, _, err := inventory(ctx, work, l, assert)
	if err != nil {
		return result, err
	}
	if !sameInventory(entries, after) {
		return result, ErrChanged
	}
	current, err := os.Stat(in.Directory)
	if err != nil || !os.SameFile(current, in.ExpectedDirectory) || current.Mode().Perm() != info.Mode().Perm() || !current.ModTime().Equal(info.ModTime()) {
		return result, ErrChanged
	}
	if err = guard(ctx, assert); err != nil {
		return result, err
	}
	if err = writer.Close(); err != nil {
		return result, err
	}
	if err = file.Sync(); err != nil {
		return result, err
	}
	stat, err := file.Stat()
	if err != nil {
		return result, err
	}
	result.Receipt = Receipt{Contract: Contract, SHA256: hex.EncodeToString(hash.Sum(nil)), ManifestSHA256: digest(data), AccountingSHA256: manifest.AccountingSHA256, Binding: in.Binding, Bytes: stat.Size(), Entries: len(manifest.Entries)}
	result.Path = filepath.Join(store, result.Receipt.SHA256+".tar")
	if err = file.Close(); err != nil {
		return Capsule{}, err
	}
	// Hard-link publication is atomic and never overwrites another capsule.
	if err = os.Link(file.Name(), result.Path); err != nil {
		if !errors.Is(err, fs.ErrExist) {
			return Capsule{}, err
		}
		info, e := os.Lstat(result.Path)
		if e != nil || !info.Mode().IsRegular() {
			return Capsule{}, ErrChanged
		}
		prior, e := os.Open(result.Path)
		if e != nil {
			return Capsule{}, e
		}
		h := sha256.New()
		n, e := io.Copy(h, io.LimitReader(prior, result.Receipt.Bytes+1))
		prior.Close()
		if e != nil || n != result.Receipt.Bytes || hex.EncodeToString(h.Sum(nil)) != result.Receipt.SHA256 {
			return Capsule{}, ErrChanged
		}
	}
	if err = syncDir(store); err != nil {
		return Capsule{}, err
	}
	return result, nil
}

func containsPath(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	return err == nil && (relative == "." || filepath.IsLocal(relative))
}

func sameInventory(a, b []Entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		x.info = nil
		y.info = nil
		if !reflect.DeepEqual(x, y) || !os.SameFile(a[i].info, b[i].info) {
			return false
		}
	}
	return true
}
func writeBytes(w *tar.Writer, name string, b []byte) error {
	if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}
func writeSource(ctx context.Context, w *tar.Writer, root *os.Root, name string, e Entry) error {
	kind := byte(tar.TypeReg)
	if e.Dir {
		kind = tar.TypeDir
	}
	if err := w.WriteHeader(&tar.Header{Name: e.Name, Typeflag: kind, Mode: int64(e.Mode), Size: e.Bytes}); err != nil {
		return err
	}
	current, err := root.Lstat(filepath.FromSlash(name))
	if err != nil || e.info == nil || !os.SameFile(current, e.info) || current.Mode().Perm() != e.info.Mode().Perm() {
		return ErrChanged
	}
	if e.Dir {
		return nil
	}
	file, err := openSource(root, filepath.FromSlash(name))
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(opened, e.info) {
		return ErrChanged
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, hash), contextReader{ctx, io.LimitReader(file, e.Bytes+1)})
	after, statErr := file.Stat()
	if err != nil {
		return err
	}
	if statErr != nil || n != e.Bytes || after.Size() != e.Bytes || after.ModTime().UnixNano() != e.MTime || hex.EncodeToString(hash.Sum(nil)) != e.SHA256 {
		return ErrChanged
	}
	return nil
}

func privateStore(dir string) error {
	if !filepath.IsAbs(dir) {
		return ErrInvalid
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || !secureStore(dir) {
		return ErrInvalid
	}
	return nil
}
func syncDir(dir string) error {
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

func validateRolloutSource(root *os.Root, name, thread string, limit int64) error {
	f, e := openSource(root, filepath.FromSlash(name))
	if e != nil {
		return e
	}
	defer f.Close()
	return validateRollout(io.LimitReader(f, limit+1), thread)
}
func validateRollout(reader io.Reader, thread string) error {
	// Validate a complete JSONL stream, including the native session anchor.
	// Native journal contents are opaque task context; no row is executed here.
	lines := bufio.NewReader(reader)
	first := true
	count := 0
	for {
		line, err := lines.ReadBytes('\n')
		if len(line) == 0 && err == io.EOF {
			if first {
				return ErrInvalid
			}
			return nil
		}
		if err != nil && err != io.EOF {
			return err
		}
		row := json.RawMessage(strings.TrimSpace(string(line)))
		if !json.Valid(row) || !utf8.Valid(row) {
			return ErrInvalid
		}
		count++
		if count > 1000000 {
			return ErrLimit
		}
		if first {
			var complete map[string]any
			if strictJSON(row, &complete) != nil {
				return ErrInvalid
			}
			var meta struct {
				Type    string `json:"type"`
				Payload struct {
					ID string `json:"id"`
				} `json:"payload"`
			}
			if json.Unmarshal(row, &meta) != nil || meta.Type != "session_meta" || meta.Payload.ID != thread {
				return ErrInvalid
			}
			first = false
		}
		if err == io.EOF {
			return nil
		}
	}
}

// Import restores into a new private staging directory and publishes it only
// after full archive, manifest, native-context and per-file digest validation.
// Existing workspaces are never selected as extraction destinations.
func Import(ctx context.Context, store string, expected Receipt, reader io.Reader, limits Limits, assert func() error) (Imported, error) {
	var result Imported
	if !platformSupported {
		return result, ErrUnsupported
	}
	l, err := limits.normalized()
	if err != nil {
		return result, err
	}
	maxArchive := l.Bytes + int64(l.Entries)*2048 + maxManifest + 1<<20
	if expected.Contract != Contract || !expected.Binding.valid() || !hexText(expected.SHA256, 32) || !hexText(expected.ManifestSHA256, 32) || !hexText(expected.AccountingSHA256, 32) || expected.Bytes < 1 || expected.Bytes > maxArchive || expected.Entries < 2 || expected.Entries > l.Entries {
		return result, ErrInvalid
	}
	if err = guard(ctx, assert); err != nil {
		return result, err
	}
	if err = privateStore(store); err != nil {
		return result, err
	}
	staging, err := os.MkdirTemp(store, ".import-")
	if err != nil {
		return result, err
	}
	defer removeStaging(staging)
	root, err := os.OpenRoot(staging)
	if err != nil {
		return result, err
	}
	defer root.Close()
	for _, dir := range []string{"workspace", "context"} {
		if err = root.Mkdir(dir, 0700); err != nil {
			return result, err
		}
	}
	hash := sha256.New()
	bounded := &io.LimitedReader{R: contextReader{ctx, reader}, N: expected.Bytes + 1}
	stream := io.TeeReader(bounded, hash)
	archive := tar.NewReader(stream)
	header, err := archive.Next()
	if err != nil || header.Name != "manifest.json" || header.Typeflag != tar.TypeReg || header.Size < 1 || header.Size > maxManifest {
		return result, ErrInvalid
	}
	data, err := io.ReadAll(archive)
	if err != nil || digest(data) != expected.ManifestSHA256 {
		return result, ErrInvalid
	}
	var manifest Manifest
	if err = strictJSON(data, &manifest); err != nil || manifest.Contract != Contract || manifest.Binding != expected.Binding || manifest.AccountingSHA256 != expected.AccountingSHA256 || len(manifest.Entries) != expected.Entries || !validRollout(manifest.Rollout) || manifest.WorkspaceMode&^0777 != 0 || manifest.WorkspaceMode&0500 != 0500 {
		return result, ErrInvalid
	}
	seen := map[string]bool{}
	dirs := map[string]bool{"context": true, "workspace": true}
	total := int64(0)
	for i, e := range manifest.Entries {
		if err = guard(ctx, assert); err != nil {
			return result, err
		}
		if !validName(e.Name) || seen[strings.ToLower(e.Name)] || !dirs[path.Dir(e.Name)] || e.Mode&^0777 != 0 || e.Bytes < 0 || e.Bytes > l.FileBytes || e.Dir && (e.Bytes != 0 || e.SHA256 != "" || e.Mode&0500 != 0500) || !e.Dir && (!hexText(e.SHA256, 32) || e.Mode&0400 == 0) {
			return result, ErrInvalid
		}
		if i == 0 && (e.Name != "context/accounting.json" || e.Bytes > maxGoal || e.Dir) || i == 1 && (e.Name != "context/rollout.jsonl" || e.Dir) || i > 1 && !strings.HasPrefix(e.Name, "workspace/") {
			return result, ErrInvalid
		}
		seen[strings.ToLower(e.Name)] = true
		total += e.Bytes
		if total > l.Bytes {
			return result, ErrLimit
		}
		h, err := archive.Next()
		if err != nil || h.Name != e.Name || h.Size != e.Bytes || h.Linkname != "" || h.Mode != int64(e.Mode) || h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir || (h.Typeflag == tar.TypeDir) != e.Dir {
			return result, ErrInvalid
		}
		if err = root.MkdirAll(filepath.FromSlash(path.Dir(e.Name)), 0700); err != nil {
			return result, err
		}
		if e.Dir {
			dirs[e.Name] = true
			if err = root.MkdirAll(filepath.FromSlash(e.Name), 0700); err != nil {
				return result, err
			}
			continue
		}
		file, err := root.OpenFile(filepath.FromSlash(e.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return result, err
		}
		fileHash := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(file, fileHash), archive)
		if copyErr == nil {
			copyErr = file.Sync()
		}
		closeErr := file.Close()
		if copyErr != nil {
			return result, copyErr
		}
		if closeErr != nil {
			return result, closeErr
		}
		if n != e.Bytes || hex.EncodeToString(fileHash.Sum(nil)) != e.SHA256 {
			return result, ErrInvalid
		}
	}
	if _, err = archive.Next(); err != io.EOF {
		return result, ErrInvalid
	}
	if _, err = io.Copy(io.Discard, stream); err != nil {
		return result, err
	}
	if bounded.N != 1 || hex.EncodeToString(hash.Sum(nil)) != expected.SHA256 {
		return result, ErrInvalid
	}
	accounting, err := root.ReadFile("context/accounting.json")
	if err != nil || digest(accounting) != expected.AccountingSHA256 {
		return result, ErrInvalid
	}
	var goal Accounting
	if strictJSON(accounting, &goal) != nil || !goal.valid(expected.Binding) {
		return result, ErrInvalid
	}
	if err = validateRolloutSource(root, "context/rollout.jsonl", expected.Binding.Thread, l.FileBytes); err != nil {
		return result, err
	}
	// Restore permissions only after extraction, so read-only parent directories
	// cannot prevent complete verification or leave a falsely published capsule.
	for i := len(manifest.Entries) - 1; i >= 0; i-- {
		e := manifest.Entries[i]
		mtime := time.Unix(0, e.MTime)
		if err = root.Chtimes(filepath.FromSlash(e.Name), mtime, mtime); err != nil {
			return result, err
		}
		if err = root.Chmod(filepath.FromSlash(e.Name), os.FileMode(e.Mode)); err != nil {
			return result, err
		}
	}
	rootTime := time.Unix(0, manifest.WorkspaceMTime)
	if err = root.Chtimes("workspace", rootTime, rootTime); err != nil {
		return result, err
	}
	if err = root.Chmod("workspace", os.FileMode(manifest.WorkspaceMode)); err != nil {
		return result, err
	}
	if err = guard(ctx, assert); err != nil {
		return result, err
	}
	ready, _ := json.Marshal(expected)
	manifestFile, err := root.OpenFile("manifest.json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return result, err
	}
	_, err = manifestFile.Write(data)
	if err == nil {
		err = manifestFile.Sync()
	}
	manifestCloseErr := manifestFile.Close()
	if err != nil {
		return result, err
	}
	if manifestCloseErr != nil {
		return result, manifestCloseErr
	}
	readyFile, err := root.OpenFile("receipt.json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return result, err
	}
	_, err = readyFile.Write(ready)
	if err == nil {
		err = readyFile.Sync()
	}
	closeErr := readyFile.Close()
	if err != nil {
		return result, err
	}
	if closeErr != nil {
		return result, closeErr
	}
	if err = syncTree(staging); err != nil {
		return result, err
	}
	final := filepath.Join(store, expected.SHA256)
	if _, err = os.Lstat(final); err == nil {
		return result, fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return result, err
	}
	if err = os.Rename(staging, final); err != nil {
		return result, err
	}
	if err = syncDir(store); err != nil {
		return result, err
	}
	return Imported{Receipt: expected, Directory: final, Workspace: filepath.Join(final, "workspace"), Context: filepath.Join(final, "context")}, nil
}

// VerifyImported reconciles a lost prepare reply or a server restart using the
// retained, sealed manifest. It is a pre-start data-readiness check, never a
// source-stop proof, start permit, completion receipt or permission to overwrite
// files after destination execution may have begun.
func VerifyImported(ctx context.Context, store string, expected Receipt, limits Limits, assert func() error) (Imported, error) {
	var result Imported
	if !platformSupported {
		return result, ErrUnsupported
	}
	l, err := limits.normalized()
	if err != nil {
		return result, err
	}
	if expected.Contract != Contract || !expected.Binding.valid() || !hexText(expected.SHA256, 32) || !hexText(expected.ManifestSHA256, 32) || !hexText(expected.AccountingSHA256, 32) || expected.Entries < 2 || expected.Entries > l.Entries {
		return result, ErrInvalid
	}
	if err = privateStore(store); err != nil {
		return result, err
	}
	if err = guard(ctx, assert); err != nil {
		return result, err
	}
	dir := filepath.Join(store, expected.SHA256)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return result, ErrChanged
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return result, err
	}
	defer root.Close()
	// Imported data has an exact layout. In particular, never follow a replaced
	// workspace/context root when reconciling a lost prepare acknowledgement.
	for name, names := range map[string][]string{
		".":       {"context", "manifest.json", "receipt.json", "workspace"},
		"context": {"accounting.json", "rollout.jsonl"},
	} {
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return result, ErrChanged
		}
		entries, err := fs.ReadDir(root.FS(), name)
		if err != nil || len(entries) != len(names) {
			return result, ErrChanged
		}
		for i, entry := range entries {
			if entry.Name() != names[i] || entry.Type()&os.ModeSymlink != 0 {
				return result, ErrChanged
			}
		}
	}
	info, err = root.Lstat("workspace")
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return result, ErrChanged
	}
	ready, err := readBounded(root, "receipt.json", 32<<10)
	if err != nil {
		return result, err
	}
	var receipt Receipt
	if strictJSON(ready, &receipt) != nil || receipt != expected {
		return result, ErrInvalid
	}
	data, err := readBounded(root, "manifest.json", maxManifest)
	if err != nil || digest(data) != expected.ManifestSHA256 {
		return result, ErrInvalid
	}
	var manifest Manifest
	if strictJSON(data, &manifest) != nil || manifest.Contract != Contract || manifest.Binding != expected.Binding || manifest.AccountingSHA256 != expected.AccountingSHA256 || len(manifest.Entries) != expected.Entries || !validRollout(manifest.Rollout) {
		return result, ErrInvalid
	}
	work, err := root.OpenRoot("workspace")
	if err != nil {
		return result, err
	}
	defer work.Close()
	actual, _, err := inventory(ctx, work, l, assert)
	if err != nil {
		return result, err
	}
	if len(actual) != len(manifest.Entries)-2 {
		return result, ErrChanged
	}
	for i, entry := range actual {
		expect := manifest.Entries[i+2]
		expect.Name = strings.TrimPrefix(expect.Name, "workspace/")
		entry.info = nil
		expect.info = nil
		if !reflect.DeepEqual(entry, expect) {
			return result, ErrChanged
		}
	}
	info, err = work.Stat(".")
	if err != nil || uint32(info.Mode().Perm()) != manifest.WorkspaceMode || info.ModTime().UnixNano() != manifest.WorkspaceMTime {
		return result, ErrChanged
	}
	for i, name := range []string{"context/accounting.json", "context/rollout.jsonl"} {
		entry := manifest.Entries[i]
		if entry.Name != name || entry.Dir || entry.Bytes < 0 || entry.Bytes > l.FileBytes {
			return result, ErrInvalid
		}
		info, err := root.Lstat(filepath.FromSlash(name))
		if err != nil {
			return result, err
		}
		actual, err := hashSource(ctx, root, name, info, l.FileBytes)
		if err != nil {
			return result, err
		}
		actual.info = nil
		entry.info = nil
		if !reflect.DeepEqual(actual, entry) {
			return result, ErrChanged
		}
	}
	accounting, err := readBounded(root, "context/accounting.json", maxGoal)
	if err != nil || digest(accounting) != expected.AccountingSHA256 {
		return result, ErrInvalid
	}
	var goal Accounting
	if strictJSON(accounting, &goal) != nil || !goal.valid(expected.Binding) {
		return result, ErrInvalid
	}
	if err = validateRolloutSource(root, "context/rollout.jsonl", expected.Binding.Thread, l.FileBytes); err != nil {
		return result, err
	}
	if err = guard(ctx, assert); err != nil {
		return result, err
	}
	if err = syncDir(store); err != nil {
		return result, err
	}
	return Imported{Receipt: expected, Directory: dir, Workspace: filepath.Join(dir, "workspace"), Context: filepath.Join(dir, "context")}, nil
}

func readBounded(root *os.Root, name string, max int64) ([]byte, error) {
	file, err := openSource(root, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > max {
		return nil, ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		return nil, err
	}
	if len(b) > int(max) {
		return nil, ErrLimit
	}
	return b, nil
}

func removeStaging(dir string) {
	// Only the private directory created by this Import call is traversed.
	// Restore owner access first so a refused read-only tree can be removed.
	_ = filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(name, 0700)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}

func syncTree(dir string) error {
	var dirs []string
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, name)
		} else {
			file, err := os.Open(name)
			if err != nil {
				return err
			}
			syncErr := file.Sync()
			closeErr := file.Close()
			if syncErr != nil {
				return syncErr
			}
			if closeErr != nil {
				return closeErr
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dirs)))
	for _, dir := range dirs {
		if err = syncDir(dir); err != nil {
			return err
		}
	}
	return nil
}

func strictJSON(raw []byte, dst any) error {
	if !utf8.Valid(raw) {
		return ErrInvalid
	}
	// Duplicate object keys are ambiguous even when encoding/json accepts them.
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 32 {
			return ErrInvalid
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		if delimiter, ok := token.(json.Delim); ok {
			switch delimiter {
			case '{':
				seen := map[string]bool{}
				for decoder.More() {
					key, err := decoder.Token()
					if err != nil {
						return err
					}
					s, ok := key.(string)
					if !ok || seen[s] {
						return ErrInvalid
					}
					seen[s] = true
					if err = walk(depth + 1); err != nil {
						return err
					}
				}
			case '[':
				for decoder.More() {
					if err = walk(depth + 1); err != nil {
						return err
					}
				}
			default:
				return ErrInvalid
			}
			_, err = decoder.Token()
			return err
		}
		return nil
	}
	if err := walk(0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ErrInvalid
	}
	decoder = json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	return nil
}
