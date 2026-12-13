//go:build linux

package recovery

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type openCodeGitMount struct {
	source string
	target string
	view   *openCodeGitView
}

func openCodeGitMountRoots(inputs []openCodeLocalInput) []string {
	var parents []string
	for _, input := range inputs {
		parents = append(parents, filepath.Dir(input.Path))
	}
	slices.Sort(parents)
	var roots []string
	for _, parent := range parents {
		if !slices.ContainsFunc(roots, func(root string) bool { return gitMountContains(root, parent) }) {
			roots = append(roots, parent)
		}
	}
	return roots
}

// Project views must not absorb a nested Git mount. The latter holds
// its own descriptor so replacing a project directory cannot retarget Git.
func (plan *openCodeSnapshotLaunch) localMountRoots() []string {
	startup := slices.DeleteFunc(slices.Clone(plan.StartupInputs), openCodeRootInput)
	roots := append(openCodeGitMountRoots(startup), openCodeGitMountRoots(plan.Git.Local)...)
	slices.Sort(roots)
	return slices.Compact(roots)
}

func openCodeRootInput(input openCodeLocalInput) bool {
	return filepath.Dir(input.Path) == "/"
}

func openCodeLocalMountIndex(roots []string, path string) int {
	for i := len(roots) - 1; i >= 0; i-- {
		if gitMountContains(roots[i], path) {
			return i
		}
	}
	return -1
}

func gitMountContains(root, path string) bool {
	name, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(name)
}

func startOpenCodeGitMounts(ctx context.Context, roots []string, inputs []openCodeLocalInput, key, staging string) ([]openCodeGitMount, error) {
	var mounts []openCodeGitMount
	for i, source := range roots {
		if err := ctx.Err(); err != nil {
			return mounts, err
		}
		if source == "/" {
			return mounts, errOpenCodeSnapshotIsolation
		}
		var selected []openCodeLocalInput
		for _, input := range inputs {
			if openCodeLocalMountIndex(roots, input.Path) == i {
				selected = append(selected, input)
			}
		}
		target := filepath.Join(staging, strconv.Itoa(i))
		if err := os.Mkdir(target, 0700); err != nil {
			return mounts, err
		}
		view, err := newOpenCodeGitView(source, selected)
		if err != nil {
			return mounts, err
		}
		view.configKey = key
		_, err = view.mount(target)
		if err != nil {
			view.backing.Close()
			return mounts, err
		}
		mounts = append(mounts, openCodeGitMount{source: source, target: target, view: view})
	}
	return mounts, nil
}

func closeOpenCodeGitMounts(mounts []openCodeGitMount) error {
	var result error
	for _, mount := range mounts {
		mounted, err := isOpenCodeGitMounted(mount.target)
		if err == nil && mounted {
			err = detachOpenCodeGitMount(mount.target)
		}
		if err != nil {
			result = errors.Join(result, err)
		}
		// The mount helper exits directly after this call. Namespace copies
		// can outlive the parent briefly while the backend guard shuts down.
		if mount.view.watch != nil {
			mount.view.watch.close()
		}
		mount.view.backing.Close()
	}
	return result
}

func isOpenCodeGitMounted(path string) (bool, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false, err
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		options, fsType, ok := strings.Cut(scan.Text(), " - ")
		fields := strings.Fields(options)
		if ok && len(fields) >= 6 && fields[4] == path && strings.HasPrefix(fsType, "fuse.webmux-opencode ") {
			return true, nil
		}
	}
	return false, scan.Err()
}

func detachOpenCodeGitMount(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/fusermount3", "-u", "-z", "--", path)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("detach temporary OpenCode view: %w (%s)", err, strings.TrimSpace(string(output)))
	}
	if mounted, err := isOpenCodeGitMounted(path); err != nil || mounted {
		return errOpenCodeSnapshotIsolation
	}
	return nil
}

type openCodeGitMountRoute struct {
	Destination string
	Mount       string
}

type openCodeGitMountState struct {
	Routes []openCodeGitMountRoute
	Inputs []openCodeLocalInput
}

// RunOpenCodeGitView owns the temporary mounts from creation through the
// supervisor's final close. The supervisor can detach the host copies once a
// private mount namespace holds its own references.
func RunOpenCodeGitView() (result error) {
	// Adopt the inherited pipes as pollable files so a signal can
	// interrupt a blocked transfer even while the owner is alive.
	for _, fd := range []int{3, 4} {
		if err := unix.SetNonblock(fd, true); err != nil {
			return errOpenCodeSnapshotIsolation
		}
	}
	owner := os.NewFile(3, "webmux-opencode-mount-owner")
	status := os.NewFile(4, "webmux-opencode-mount-status")
	manifest := os.NewFile(5, "webmux-opencode-mount-plan")
	if owner == nil || status == nil || manifest == nil {
		return errOpenCodeSnapshotIsolation
	}
	defer owner.Close()
	defer status.Close()
	defer manifest.Close()
	unix.CloseOnExec(3)
	unix.CloseOnExec(4)
	unix.CloseOnExec(5)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	stopReading := context.AfterFunc(ctx, func() {
		owner.Close()
		status.Close()
	})
	defer stopReading()
	for _, pipe := range []*os.File{owner, status} {
		info, err := pipe.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return errOpenCodeSnapshotIsolation
		}
	}
	plan, err := readOpenCodeSnapshotLaunch(manifest)
	if err != nil {
		return errOpenCodeSnapshotIsolation
	}
	inputs := slices.DeleteFunc(plan.localInputs(), openCodeRootInput)
	if len(inputs) == 0 {
		return errOpenCodeSnapshotIsolation
	}
	staging, err := os.MkdirTemp("/tmp", "webmux-opencode-view-")
	if err != nil {
		return err
	}
	defer os.Remove(staging)
	roots := plan.localMountRoots()
	mounts, err := startOpenCodeGitMounts(ctx, roots, inputs, plan.Git.ConfigWriteKey, staging)
	for i := range roots {
		defer os.Remove(filepath.Join(staging, strconv.Itoa(i)))
	}
	defer func() {
		if err := closeOpenCodeGitMounts(mounts); err != nil {
			result = errors.Join(result, err)
		}
	}()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	state := openCodeGitMountState{Inputs: inputs}
	for index, mount := range mounts {
		state.Routes = append(state.Routes, openCodeGitMountRoute{Destination: mount.source, Mount: mount.target})
		for i, input := range state.Inputs {
			if openCodeLocalMountIndex(roots, input.Path) != index {
				continue
			}
			relative, err := filepath.Rel(mount.source, filepath.Dir(input.Path))
			if err != nil {
				return err
			}
			var st unix.Stat_t
			if err := unix.Stat(filepath.Join(mount.target, relative), &st); err != nil {
				return err
			}
			state.Inputs[i].ParentDevice = uint64(st.Dev)
			state.Inputs[i].ParentInode = st.Ino
		}
	}
	writer := json.NewEncoder(status)
	if err := writer.Encode(state); err != nil {
		return err
	}
	var request [1]byte
	if _, err := io.ReadFull(owner, request[:]); err != nil || request[0] != openCodeSnapshotReady {
		return nil
	}
	for _, mount := range mounts {
		if err := detachOpenCodeGitMount(mount.target); err != nil {
			return err
		}
	}
	if err := writer.Encode(true); err != nil {
		return err
	}
	if _, err := io.ReadFull(owner, request[:]); err != nil {
		return nil
	}
	if request[0] != openCodeConfigWriteGrant || plan.Git.ConfigWriteKey == "" {
		return errOpenCodeSnapshotIsolation
	}
	for _, mount := range mounts {
		mount.view.configMu.Lock()
		mount.view.configWritable = true
		mount.view.configMu.Unlock()
	}
	if err := writer.Encode(true); err != nil {
		return err
	}
	if _, err := io.Copy(io.Discard, owner); err != nil && ctx.Err() == nil {
		return fmt.Errorf("wait for OpenCode Git view owner: %w", err)
	}
	return nil
}

type openCodeGitViewProcess struct {
	owner   *os.File
	status  *os.File
	reply   *json.Decoder
	state   openCodeGitMountState
	done    chan struct{}
	process *os.Process
}

func startOwnedOpenCodeGitView(plan *openCodeSnapshotLaunch) (*openCodeGitViewProcess, error) {
	manifest, err := sealOpenCodeSnapshotLaunch(plan)
	if err != nil {
		return nil, err
	}
	defer manifest.Close()
	reader, owner, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	status, writer, err := os.Pipe()
	if err != nil {
		owner.Close()
		return nil, err
	}
	defer writer.Close()
	view := &openCodeGitViewProcess{
		owner: owner, status: status, reply: json.NewDecoder(io.LimitReader(status, openCodeSnapshotPlanLimit+4096)),
		done: make(chan struct{}),
	}
	cmd := exec.Command("/proc/self/exe", "--recovery-opencode-git-view")
	cmd.Args[0] = "webmux"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{reader, writer, manifest}
	// Stay outside the backend group so abrupt group death still closes
	// the mount lease before this helper shuts down.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		view.close()
		return nil, err
	}
	view.process = cmd.Process
	go func() {
		_ = cmd.Wait()
		close(view.done)
	}()
	writer.Close()
	if err := status.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
		view.close()
		return nil, err
	}
	if err := view.reply.Decode(&view.state); err != nil || len(view.state.Routes) == 0 {
		view.close()
		return nil, errOpenCodeSnapshotIsolation
	}
	return view, nil
}

func (p *openCodeGitViewProcess) detach() error {
	return p.request(openCodeSnapshotReady)
}

func (p *openCodeGitViewProcess) grantConfigWrites() error {
	return p.request(openCodeConfigWriteGrant)
}

func (p *openCodeGitViewProcess) request(command byte) error {
	if err := p.status.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	if _, err := p.owner.Write([]byte{command}); err != nil {
		return err
	}
	var detached bool
	if err := p.reply.Decode(&detached); err != nil {
		return fmt.Errorf("read OpenCode view command result: %w", err)
	}
	if !detached {
		return errOpenCodeSnapshotIsolation
	}
	return nil
}

func (p *openCodeGitViewProcess) close() {
	p.owner.Close()
	p.status.Close()
}
