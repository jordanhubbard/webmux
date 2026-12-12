package coordination

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/gitobserve"
)

// InspectWorkContext identifies committed source inputs on the execution host.
// It refuses dirty/untracked source and never fetches, checks out, invokes hooks,
// installs dependencies or treats ignored build artifacts as transferred input.
// 'local' and 'input' come from broker observation, never availability JSON.
func InspectWorkContext(parent context.Context, input MemberInput, home string, local bool) (WorkerContext, error) {
	return inspectWorkContext(parent, input, home, local, true)
}

// InspectSourceWorkContext rechecks a previously retained committed input. The
// original source may keep editing; those dirty/staged/untracked bytes are not
// delegated. Callers must compare the digest with the frozen proposal. Workers
// always use InspectWorkContext and still require a clean execution worktree.
func InspectSourceWorkContext(parent context.Context, input MemberInput, home string, local bool) (WorkerContext, error) {
	return inspectWorkContext(parent, input, home, local, false)
}

func inspectWorkContext(parent context.Context, input MemberInput, home string, local, clean bool) (WorkerContext, error) {
	var out WorkerContext
	if !local || !input.Active || !validRef(input.Ref) || input.Project == nil || input.Project.Source != "verified-git" || !filepath.IsAbs(input.Project.Worktree) {
		return out, ErrRepository
	}
	// This witness includes several Git subprocesses and declared artifact reads.
	// Native Windows traces show valid local Git commands taking 0.5–0.8s each;
	// a two-second total budget can expire before the final identity check.
	// Keep the entire witness bounded and honor any shorter caller deadline.
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	ctx = gitobserve.EnsureCommandScope(ctx)
	binding := *input.Project
	if !validBinding(&binding) {
		return out, ErrRepository
	}
	before, err := os.Stat(binding.Worktree)
	if err != nil || !before.IsDir() {
		return out, ErrRepository
	}
	env := []string{}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			env = append(env, entry)
		}
	}
	null := "/dev/null"
	if os.PathSeparator == '\\' {
		null = "NUL"
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+null, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ATTR_NOSYSTEM=1")
	run := func(phase string, args ...string) (string, error) {
		fixed := []string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + null, "-C", binding.Worktree}
		command, prepared := gitobserve.CommandContext(ctx, append(fixed, args...)...)
		command.Env = env
		command.WaitDelay = 200 * time.Millisecond
		var stdout, stderr bytes.Buffer
		limit := 1 << 20
		if phase == "assignment.context-artifact-manifest" {
			limit = 32 << 10
		}
		command.Stdout = &assignmentContextOutput{buffer: &stdout, limit: limit}
		command.Stderr = &assignmentContextOutput{buffer: &stderr}
		err := gitobserve.Run(ctx, phase, time.Now(), command, prepared)
		// No matching config entry is the one expected exit-1 result.
		if err != nil {
			if phase == "assignment.context-filters" && ctx.Err() == nil && stdout.Len() == 0 && command.ProcessState != nil && command.ProcessState.ExitCode() == 1 {
				return "", nil
			}
			return "", ErrRepository
		}
		if phase == "assignment.context-artifact-manifest" {
			return stdout.String(), nil
		}
		return strings.TrimSpace(stdout.String()), nil
	}
	// Status can invoke configured clean/process filters or recurse into a
	// submodule. Refuse these source shapes before any content inspection.
	filters, e := run("assignment.context-filters", "config", "--includes", "--null", "--get-regexp", `^(filter\.|remote\..*\.promisor$|extensions\.partialclone$|core\.sparsecheckout$)`)
	if e != nil || filters != "" {
		return out, ErrRepository
	}
	freshBinding, verifyErr := InspectRepository(ctx, binding.Worktree)
	if verifyErr != nil {
		return out, verifyErr
	}
	if freshBinding.ID != binding.ID || freshBinding.Repository != binding.Repository || freshBinding.Worktree != binding.Worktree {
		return out, ErrRepository
	}
	modes, e := run("assignment.context-modes", "ls-files", "--format=%(objectmode)")
	if e != nil {
		return out, ErrRepository
	}
	for _, mode := range strings.Fields(modes) {
		if mode == "160000" {
			return out, ErrRepository
		}
	}
	first, err := run("assignment.context-before", "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || (!validHex(first, 20) && !validHex(first, 32)) {
		return out, ErrRepository
	}
	if clean {
		status, err := run("assignment.context-clean", "status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=all")
		if err != nil || status != "" {
			return out, ErrRepository
		}
	}
	artifactBlob, err := inspectWorkArtifacts(ctx, binding.Worktree, first, clean, before, run)
	if err != nil {
		return out, fmt.Errorf("%w: declared work inputs could not be verified; check committed .webmux/work-inputs.json and its local files", ErrRepository)
	}
	last, err := run("assignment.context-after", "rev-parse", "--verify", "HEAD^{commit}")
	after, statErr := os.Stat(binding.Worktree)
	if err != nil || statErr != nil || !os.SameFile(before, after) || first != last || ctx.Err() != nil {
		return out, ErrRepository
	}
	now := time.Now().UTC()
	identity := "webmux-committed-input/v1\n" + binding.ID + "\n" + first
	if artifactBlob != "" {
		// Older inspectors do not verify declared artifacts. Their v1 proof
		// cannot match an artifact-bearing proposal or execution offer.
		identity = "webmux-declared-input/v2\n" + binding.ID + "\n" + first + "\n" + artifactBlob
	}
	out = WorkerContext{ObservedAt: now, ExpiresAt: now.Add(10 * time.Second), Local: true, ExecutionHost: input.ExecutionHost, Ref: input.Ref, Project: binding.ID, Worktree: binding.Worktree, ContextDigest: digest([]byte(identity)), HomeFilesystem: sameWorkFilesystem(binding.Worktree, home)}
	return out, nil
}

// Metadata/content witnesses are capped independently of repository size. Large
// unsupported contexts fail explicitly rather than silently omitting inputs.
type assignmentContextOutput struct {
	buffer *bytes.Buffer
	limit  int
}

func (w *assignmentContextOutput) Write(p []byte) (int, error) {
	limit := w.limit
	if limit == 0 {
		limit = 1 << 20
	}
	if w.buffer.Len()+len(p) > limit {
		return 0, errors.Join(ErrRepository, io.ErrShortBuffer)
	}
	return w.buffer.Write(p)
}
