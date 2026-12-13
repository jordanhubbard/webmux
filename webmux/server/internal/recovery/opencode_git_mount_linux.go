//go:build linux

package recovery

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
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

func openCodeGitMountRoots(inputs []openCodeGitLocalInput) []string {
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

func gitMountContains(root, path string) bool {
	name, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(name)
}

func startOpenCodeGitMounts(inputs []openCodeGitLocalInput, staging string) ([]openCodeGitMount, error) {
	var mounts []openCodeGitMount
	for i, source := range openCodeGitMountRoots(inputs) {
		if source == "/" {
			closeOpenCodeGitMounts(mounts)
			return nil, errOpenCodeSnapshotIsolation
		}
		var selected []openCodeGitLocalInput
		for _, input := range inputs {
			if gitMountContains(source, input.Path) {
				selected = append(selected, input)
			}
		}
		target := filepath.Join(staging, strconv.Itoa(i))
		if err := os.Mkdir(target, 0700); err != nil {
			closeOpenCodeGitMounts(mounts)
			return nil, err
		}
		view, err := newOpenCodeGitView(source, selected)
		if err != nil {
			closeOpenCodeGitMounts(mounts)
			return nil, err
		}
		_, err = view.mount(target)
		if err != nil {
			view.backing.Close()
			closeOpenCodeGitMounts(mounts)
			return nil, err
		}
		mounts = append(mounts, openCodeGitMount{source: source, target: target, view: view})
	}
	return mounts, nil
}

func closeOpenCodeGitMounts(mounts []openCodeGitMount) {
	for _, mount := range mounts {
		if mounted, err := isOpenCodeGitMounted(mount.target); err == nil && mounted {
			_ = detachOpenCodeGitMount(mount.target)
		}
		// The mount helper exits directly after this call. Namespace copies
		// can outlive the parent briefly while the backend guard shuts down.
		mount.view.backing.Close()
	}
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
	cmd := exec.Command("/usr/bin/fusermount3", "-u", "-z", "--", path)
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
	Inputs []openCodeGitLocalInput
}

// RunOpenCodeGitView owns the temporary mounts from creation through the
// supervisor's final close. The supervisor can detach the host copies once a
// private mount namespace holds its own references.
func RunOpenCodeGitView() error {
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
	for _, pipe := range []*os.File{owner, status} {
		info, err := pipe.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return errOpenCodeSnapshotIsolation
		}
	}
	plan, err := readOpenCodeSnapshotLaunch(manifest)
	if err != nil || len(plan.Git.Local) == 0 {
		return errOpenCodeSnapshotIsolation
	}
	staging, err := os.MkdirTemp("/tmp", "webmux-opencode-view-")
	if err != nil {
		return err
	}
	defer os.Remove(staging)
	mounts, err := startOpenCodeGitMounts(plan.Git.Local, staging)
	for i := range openCodeGitMountRoots(plan.Git.Local) {
		defer os.Remove(filepath.Join(staging, strconv.Itoa(i)))
	}
	if err != nil {
		return err
	}
	defer closeOpenCodeGitMounts(mounts)
	state := openCodeGitMountState{Inputs: slices.Clone(plan.Git.Local)}
	for _, mount := range mounts {
		state.Routes = append(state.Routes, openCodeGitMountRoute{Destination: mount.source, Mount: mount.target})
		for i, input := range state.Inputs {
			if !gitMountContains(mount.source, input.Path) {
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
	if _, err := io.Copy(io.Discard, owner); err != nil {
		return fmt.Errorf("wait for OpenCode Git view owner: %w", err)
	}
	return nil
}

type openCodeGitViewProcess struct {
	owner  *os.File
	status *os.File
	reply  *json.Decoder
	state  openCodeGitMountState
	done   chan struct{}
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
	if err := p.status.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	if _, err := p.owner.Write([]byte{openCodeSnapshotReady}); err != nil {
		return err
	}
	var detached bool
	if err := p.reply.Decode(&detached); err != nil {
		return fmt.Errorf("read OpenCode view detach result: %w", err)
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
