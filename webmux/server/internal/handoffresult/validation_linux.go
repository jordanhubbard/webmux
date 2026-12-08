//go:build linux

package handoffresult

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

var ErrValidation = errors.New("required original-task validation did not pass")
var ErrValidationRetained = errors.New("validation attempt retained; reconcile its receipt without replay")

type Check struct {
	Command      []string `json:"command"`
	BinarySHA256 string   `json:"binary_sha256"`
}

// Policy is selected by the owner/validation adapter BEFORE handoff and bound to
// the original scope. It is never inferred from the completing agent's report.
type Policy struct {
	Contract string  `json:"contract"`
	Scope    string  `json:"scope_sha256"`
	Seconds  int     `json:"timeout_seconds"`
	Checks   []Check `json:"checks"`
}

const PolicyContract = "webmux-handoff-validation-policy/v1"

func (p Policy) Digest() string { return sum(p) }
func hex32(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
func (p Policy) valid() bool {
	if p.Contract != PolicyContract || !hex32(p.Scope) || p.Seconds < 1 || p.Seconds > 600 || len(p.Checks) < 1 || len(p.Checks) > 16 {
		return false
	}
	for _, c := range p.Checks {
		if len(c.Command) < 1 || len(c.Command) > 128 || !filepath.IsAbs(c.Command[0]) || filepath.Clean(c.Command[0]) != c.Command[0] || !hex32(c.BinarySHA256) {
			return false
		}
		for _, arg := range c.Command {
			if len(arg) > 32<<10 || strings.ContainsRune(arg, '\x00') {
				return false
			}
		}
	}
	return true
}

type CheckReceipt struct {
	Command string `json:"command_sha256"`
	Binary  string `json:"binary_sha256"`
	Exit    int    `json:"exit_code"`
	Output  string `json:"output_sha256"`
}
type Validation struct {
	Contract  string         `json:"contract"`
	Task      string         `json:"task"`
	Scope     string         `json:"scope_sha256"`
	Result    string         `json:"result_sha256"`
	Policy    string         `json:"policy_sha256"`
	Checks    []CheckReceipt `json:"checks"`
	Completed time.Time      `json:"completed_at"`
}

func (v Validation) Digest() string { return sum(v) }
func (v Validation) matches(task plane.CoordinatorTask, p Policy) bool {
	if v.Contract != "webmux-handoff-validation/v1" || v.Task != task.ID || v.Scope != task.Spec.NativeRevision || v.Result != task.Handoff.Result.Digest() || v.Policy != p.Digest() || v.Completed.IsZero() || len(v.Checks) != len(p.Checks) {
		return false
	}
	for i, c := range v.Checks {
		if c.Exit != 0 || c.Command != sum(p.Checks[i].Command) || c.Binary != p.Checks[i].BinarySHA256 || !hex32(c.Output) {
			return false
		}
	}
	return true
}

type boundedOutput struct {
	mu       sync.Mutex
	bytes    []byte
	overflow bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if len(b.bytes)+n > 1<<20 {
		b.overflow = true
		p = p[:max(0, (1<<20)-len(b.bytes))]
	}
	b.bytes = append(b.bytes, p...)
	return n, nil
}
func binaryDigest(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > 512<<20 {
		return "", ErrValidation
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, before.Size()+1))
	after, se := f.Stat()
	if e != nil || se != nil || n != before.Size() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return "", ErrValidation
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func privateRun(dir string) bool {
	real, e := filepath.EvalSymlinks(dir)
	if e != nil || real != dir {
		return false
	}
	first := true
	for {
		i, e := os.Lstat(dir)
		if e != nil || !i.IsDir() {
			return false
		}
		st, ok := i.Sys().(*syscall.Stat_t)
		if !ok || (st.Uid != 0 && st.Uid != uint32(os.Geteuid())) || first && (st.Uid != uint32(os.Geteuid()) || i.Mode().Perm() != 0700) || i.Mode().Perm()&0022 != 0 && !(st.Uid == 0 && i.Mode()&os.ModeSticky != 0) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return true
		}
		first = false
		dir = parent
	}
}

// Validate runs only an owner-pinned command policy against an independently
// imported final result AFTER verified coding-worker termination. No source or
// destination live workspace is executed or overwritten. Journaling prevents an
// unknown validation attempt being silently replayed after controller restart.
func Validate(ctx context.Context, task plane.CoordinatorTask, final Finalized, imported checkpoint.Imported, p Policy, run string, assert func() error) (Validation, error) {
	var out Validation
	h := task.Handoff
	if h == nil || h.State != "result-ready" || h.Result == nil || h.Result.Digest() != final.Result.Digest() || final.Capsule.Receipt.Binding.Purpose != checkpoint.ResultPurpose || final.Capsule.Receipt.SHA256 != h.Result.Checkpoint || final.Capsule.Receipt.AccountingSHA256 != h.Result.Accounting || imported.Receipt != final.Capsule.Receipt || !p.valid() || p.Scope != task.Spec.NativeRevision || p.Digest() != h.AcceptancePolicy || !privateRun(run) || assert == nil || assert() != nil {
		return out, ErrValidation
	}
	root, e := os.OpenRoot(run)
	if e != nil {
		return out, e
	}
	defer root.Close()
	// Completed positive validation can be reconciled without importing or
	// verifying a workspace which the validation itself may have changed.
	if v, ok, err := ReadValidation(task, p, run, assert); err != nil || ok {
		return v, err
	}
	// Exact pre-execution readiness is checked only before this attempt starts.
	verified, e := checkpoint.VerifyImported(ctx, filepath.Dir(imported.Directory), imported.Receipt, checkpoint.Limits{}, assert)
	if e != nil {
		return out, e
	}
	if verified != imported {
		return out, ErrValidation
	}
	marker, e := root.OpenFile("validation-started", os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return out, ErrValidationRetained
	}
	_, e = marker.Write([]byte(p.Digest() + "\n" + final.Result.Digest()))
	if e == nil {
		e = marker.Sync()
	}
	marker.Close()
	if e != nil {
		return out, e
	}
	if e = syncRun(root); e != nil {
		return out, e
	}
	for _, dir := range []string{"home", "tmp"} {
		if e = root.Mkdir(dir, 0700); e != nil {
			return out, e
		}
	}
	deadline, cancel := context.WithTimeout(ctx, time.Duration(p.Seconds)*time.Second)
	defer cancel()
	out = Validation{Contract: "webmux-handoff-validation/v1", Task: task.ID, Scope: task.Spec.NativeRevision, Result: final.Result.Digest(), Policy: p.Digest(), Checks: []CheckReceipt{}}
	for _, check := range p.Checks {
		if assert() != nil || deadline.Err() != nil {
			return out, ErrValidationRetained
		}
		actual, e := binaryDigest(check.Command[0])
		if e != nil || actual != check.BinarySHA256 {
			return out, ErrValidation
		}
		output := &boundedOutput{}
		cmd := exec.CommandContext(deadline, check.Command[0], check.Command[1:]...)
		cmd.Dir = imported.Workspace
		cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + filepath.Join(run, "home"), "TMPDIR=" + filepath.Join(run, "tmp"), "LANG=C.UTF-8"}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Stdout = output
		cmd.Stderr = output
		cmd.WaitDelay = 2 * time.Second
		cmd.Cancel = func() error {
			if cmd.Process != nil {
				return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			return os.ErrProcessDone
		}
		e = cmd.Run()
		if cmd.Process != nil {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		exit := 0
		if e != nil {
			exit = -1
			var code *exec.ExitError
			if errors.As(e, &code) {
				exit = code.ExitCode()
			}
		}
		hash := sha256.Sum256(output.bytes)
		out.Checks = append(out.Checks, CheckReceipt{Command: sum(check.Command), Binary: actual, Exit: exit, Output: hex.EncodeToString(hash[:])})
		if e != nil || output.overflow || assert() != nil {
			return out, ErrValidation
		}
	}
	out.Completed = time.Now().UTC()
	raw, _ := json.Marshal(out)
	f, e := root.OpenFile("validation.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return out, e
	}
	if _, e = f.Write(raw); e == nil {
		e = f.Sync()
	}
	f.Close()
	if e != nil {
		return out, e
	}
	if e = syncRun(root); e != nil {
		return out, e
	}
	if !out.matches(task, p) {
		return out, fmt.Errorf("validation receipt mismatch: %w", ErrValidation)
	}
	return out, nil
}
func syncRun(root *os.Root) error {
	f, e := root.Open(".")
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

// ReadValidation reconciles only a completed positive receipt. Absence permits
// the normal import/Validate path; an invalid receipt never permits replay.
func ReadValidation(task plane.CoordinatorTask, p Policy, run string, assert func() error) (Validation, bool, error) {
	var out Validation
	h := task.Handoff
	if h == nil || h.State != "result-ready" || h.Result == nil || !p.valid() || p.Scope != task.Spec.NativeRevision || p.Digest() != h.AcceptancePolicy || !privateRun(run) || assert == nil || assert() != nil {
		return out, false, ErrValidation
	}
	root, err := os.OpenRoot(run)
	if err != nil {
		return out, false, err
	}
	defer root.Close()
	f, err := root.OpenFile("validation.json", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return out, false, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) || info.Size() > 32<<10 {
		return out, false, ErrValidationRetained
	}
	raw, err := io.ReadAll(io.LimitReader(f, (32<<10)+1))
	if err != nil || len(raw) > 32<<10 || json.Unmarshal(raw, &out) != nil || !out.matches(task, p) || f.Sync() != nil || syncRun(root) != nil || assert() != nil {
		return Validation{}, false, ErrValidationRetained
	}
	return out, true, nil
}
