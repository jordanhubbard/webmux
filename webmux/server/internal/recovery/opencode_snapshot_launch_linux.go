//go:build linux

package recovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	openCodeSnapshotSeals        = unix.F_SEAL_GROW | unix.F_SEAL_SHRINK | unix.F_SEAL_WRITE | unix.F_SEAL_SEAL
	openCodeSnapshotPlanLimit    = 64 << 20
	openCodeSnapshotGitRoutesEnv = "WEBMUX_OPENCODE_GIT_ROUTES"
)

var errOpenCodeSnapshotIsolation = errors.New("OpenCode continuation needs manual review: verified startup files could not be isolated")

type openCodeSnapshotGitRoutes struct {
	Root    string
	Git     string
	GitArg0 string
	Global  string
	System  string
	Common  map[string]string
}

func sealOpenCodeSnapshotLaunch(plan *openCodeSnapshotLaunch) (*os.File, error) {
	if !plan.validInputs() {
		return nil, errOpenCodeSnapshotIsolation
	}
	data, err := json.Marshal(plan)
	if err != nil || len(data) > openCodeSnapshotPlanLimit {
		return nil, errOpenCodeSnapshotIsolation
	}
	return openCodeSealedFile(data)
}

func openCodeSealedFile(data []byte) (*os.File, error) {
	return writeOpenCodeSealedFile(func(file *os.File) error {
		_, err := file.Write(data)
		return err
	})
}

func sealOpenCodeGitExecutable(expected *NativeExecutable) (*os.File, error) {
	file, err := sealOpenCodeExecutable(context.Background(), expected)
	if err != nil {
		return nil, errOpenCodeSnapshotIsolation
	}
	return file, nil
}

func sealOpenCodeExecutable(ctx context.Context, expected *NativeExecutable) (*os.File, error) {
	if err := expected.validate(); err != nil {
		return nil, err
	}
	return writeOpenCodeSealedFile(func(file *os.File) error {
		identity, err := readNativeExecutableInto(ctx, expected.Path, file)
		if err != nil || *identity != *expected {
			return errors.New("the original executable changed before OpenCode recovery")
		}
		return nil
	})
}

// Validate and forward the sealed executable through the backend supervisor.
func readSealedOpenCodeExecutable(fd uintptr) (*os.File, error) {
	file := os.NewFile(fd, "webmux-opencode-executable")
	if file != nil {
		seals, err := unix.FcntlInt(file.Fd(), unix.F_GET_SEALS, 0)
		if err == nil && seals&openCodeSnapshotSeals == openCodeSnapshotSeals {
			unix.CloseOnExec(int(fd))
			return file, nil
		}
		file.Close()
	}
	return nil, errors.New("OpenCode recovery requires a sealed executable")
}

func writeOpenCodeSealedFile(write func(*os.File) error) (*os.File, error) {
	fd, err := unix.MemfdCreate("webmux-opencode-snapshot", unix.MFD_ALLOW_SEALING|unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "webmux-opencode-snapshot")
	if err = write(file); err == nil {
		_, err = unix.FcntlInt(file.Fd(), unix.F_ADD_SEALS, openCodeSnapshotSeals)
	}
	if err == nil {
		_, err = file.Seek(0, io.SeekStart)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func readOpenCodeSnapshotLaunch(file *os.File) (openCodeSnapshotLaunch, error) {
	var plan openCodeSnapshotLaunch
	seals, err := unix.FcntlInt(file.Fd(), unix.F_GET_SEALS, 0)
	if err != nil || seals != openCodeSnapshotSeals {
		return plan, errOpenCodeSnapshotIsolation
	}
	data, err := io.ReadAll(io.LimitReader(file, openCodeSnapshotPlanLimit+1))
	if err != nil || len(data) > openCodeSnapshotPlanLimit || json.Unmarshal(data, &plan) != nil ||
		!filepath.IsAbs(plan.Root) || filepath.Clean(plan.Root) != plan.Root || len(plan.Files) > 1024 || !plan.validInputs() {
		return plan, errOpenCodeSnapshotIsolation
	}
	return plan, nil
}

func (plan *openCodeSnapshotLaunch) validInputs() bool {
	catalog := bytes.TrimSpace(plan.ModelCatalog)
	if len(plan.ModelCatalog) != 0 && string(plan.ModelCatalog) != openCodeBundledCatalog && (len(plan.ModelCatalog) > maxOpenCodeProofBytes ||
		len(catalog) == 0 || catalog[0] != '{' || !json.Valid(catalog)) {
		return false
	}
	for _, input := range plan.StartupInputs {
		if input.GitConfig {
			return false
		}
	}
	if !validOpenCodeLocalInputs(plan.localInputs()) {
		return false
	}
	if plan.Git.Executable == nil {
		return (len(catalog) > 0 || len(plan.StartupInputs) > 0) && len(plan.Files) == 0 && len(plan.Git.Global) == 0 &&
			plan.Git.System == "" && len(plan.Git.Local) == 0 && plan.Git.ConfigWriteKey == ""
	}
	return plan.Git.Executable.validate() == nil && len(plan.Git.Global) >= 1 && len(plan.Git.Global) <= 2 &&
		validOpenCodeGitLocalInputs(plan.Git.Local) &&
		(plan.Git.ConfigWriteKey == "" || len(plan.Git.Local) > 0 && validBootDigest(plan.Git.ConfigWriteKey))
}

func (plan *openCodeSnapshotLaunch) localInputs() []openCodeLocalInput {
	inputs := slices.Clone(plan.Git.Local)
	for i := range inputs {
		name := filepath.Base(inputs[i].Path)
		inputs[i].GitConfig = name == "config" || name == "config.worktree"
	}
	return append(inputs, plan.StartupInputs...)
}

func validOpenCodeLocalInputs(inputs []openCodeLocalInput) bool {
	if len(inputs) > 261 {
		return false
	}
	seen := make(map[string]bool, len(inputs))
	for _, input := range inputs {
		if !filepath.IsAbs(input.Path) || filepath.Clean(input.Path) != input.Path || input.ParentInode == 0 ||
			(!input.Present && (input.Directory || len(input.Content) != 0)) || input.Empty && !input.Directory ||
			(input.Directory && len(input.Content) != 0) || len(input.Content) > maxOpenCodeProofBytes || seen[input.Path] ||
			input.ExecuteMode != nil && (!input.Present || input.Directory || *input.ExecuteMode&^0111 != 0) {
			return false
		}
		seen[input.Path] = true
	}
	return true
}

func validOpenCodeGitLocalInputs(inputs []openCodeLocalInput) bool {
	if len(inputs) > 5 {
		return false
	}
	for _, input := range inputs {
		if input.Directory || !filepath.IsAbs(input.Path) || filepath.Clean(input.Path) != input.Path || input.ParentInode == 0 {
			return false
		}
		switch filepath.Base(input.Path) {
		case ".git", "commondir", "config", "config.worktree", "opencode":
		default:
			return false
		}
	}
	return true
}

type openCodeStartupVerification struct {
	openCodeLocalInput
	Size   int    `json:",omitempty"`
	SHA256 string `json:",omitempty"`
}

func openCodeVerificationData(inputs []openCodeLocalInput) []openCodeStartupVerification {
	verification := make([]openCodeStartupVerification, 0, len(inputs))
	for _, input := range inputs {
		record := openCodeStartupVerification{openCodeLocalInput: input}
		if input.Present && !input.Directory {
			sum := sha256.Sum256(input.Content)
			record.SHA256 = hex.EncodeToString(sum[:])
			record.Size = len(input.Content)
		}
		record.Content = nil
		verification = append(verification, record)
	}
	return verification
}

func (input openCodeLocalInput) matchesLaunchFiles() bool {
	return input.matchesLocalInput(false, len(input.Content), func(data []byte) bool {
		return bytes.Equal(data, input.Content)
	})
}

func (record openCodeStartupVerification) matchesSandboxFiles() bool {
	return record.matchesLocalInput(true, record.Size, func(data []byte) bool {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:]) == record.SHA256
	})
}

func (input openCodeLocalInput) matchesLocalInput(inPrivateNamespace bool, size int, matches func([]byte) bool) bool {
	parent, err := os.OpenRoot(filepath.Dir(input.Path))
	if err != nil {
		return false
	}
	defer parent.Close()
	directory, err := parent.Open(".")
	if err != nil {
		return false
	}
	defer directory.Close()
	var identity unix.Stat_t
	// Bubblewrap builds its root in a private filesystem. All other
	// parents must retain the device and inode used in the launch plan.
	root := inPrivateNamespace && filepath.Dir(input.Path) == "/"
	if err := unix.Fstat(int(directory.Fd()), &identity); err != nil ||
		!root && (uint64(identity.Dev) != input.ParentDevice || identity.Ino != input.ParentInode) {
		return false
	}
	name := filepath.Base(input.Path)
	if input.Present && input.Directory {
		child, err := parent.OpenFile(name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return false
		}
		if input.Empty {
			entries, err := child.ReadDir(1)
			child.Close()
			if !errors.Is(err, io.EOF) || len(entries) != 0 {
				return false
			}
		} else {
			child.Close()
		}
	} else if input.Present {
		if input.ExecuteMode != nil {
			info, err := parent.Lstat(name)
			if err != nil || !info.Mode().IsRegular() || uint32(info.Mode().Perm()&0111) != *input.ExecuteMode {
				return false
			}
		}
		data, err := readOpenCodeSnapshotFile(parent, name, false, size, nil)
		if err != nil || len(data) != size || !matches(data) {
			return false
		}
	} else if _, err := parent.Lstat(name); !os.IsNotExist(err) {
		return false
	}
	var current unix.Stat_t
	return unix.Stat(filepath.Dir(input.Path), &current) == nil &&
		current.Dev == identity.Dev && current.Ino == identity.Ino
}

// RunOpenCodeSnapshotStart verifies the private startup view before running the backend.
func RunOpenCodeSnapshotStart(planPath string, command []string) error {
	return runOpenCodeSnapshotStart(planPath, command, os.Stdin)
}

// RunOpenCodeViewerStart uses a separate admission socket so terminal input
// reaches the official viewer on its original descriptor.
func RunOpenCodeViewerStart(planPath string, command []string) error {
	gate := os.NewFile(3, "webmux-opencode-viewer-gate")
	defer gate.Close()
	syscall.CloseOnExec(int(gate.Fd()))
	return runOpenCodeSnapshotStart(planPath, command, gate)
}

func runOpenCodeSnapshotStart(planPath string, command []string, gate *os.File) error {
	gateConnect := len(command) != 0 && command[0] == "--gate-startup-connect"
	if gateConnect {
		if gate != os.Stdin {
			return errOpenCodeStartupConnect
		}
		command = command[1:]
	}
	if len(command) < 2 || !filepath.IsAbs(command[0]) {
		return fmt.Errorf("%w (native command)", errOpenCodeSnapshotIsolation)
	}
	file, err := os.Open(planPath)
	if err != nil {
		return fmt.Errorf("%w (open verification data)", errOpenCodeSnapshotIsolation)
	}
	data, err := io.ReadAll(io.LimitReader(file, openCodeSnapshotPlanLimit+1))
	file.Close()
	var records []openCodeStartupVerification
	if err != nil || len(data) > openCodeSnapshotPlanLimit || json.Unmarshal(data, &records) != nil || len(records) == 0 && !gateConnect {
		return fmt.Errorf("%w (invalid verification data)", errOpenCodeSnapshotIsolation)
	}
	inputs := make([]openCodeLocalInput, 0, len(records))
	for _, record := range records {
		file := record.Present && !record.Directory
		if len(record.Content) != 0 || record.Size < 0 || record.Size > maxOpenCodeProofBytes ||
			(file && !validBootDigest(record.SHA256)) || (!file && (record.Size != 0 || record.SHA256 != "")) {
			return fmt.Errorf("%w (invalid verification record)", errOpenCodeSnapshotIsolation)
		}
		inputs = append(inputs, record.openCodeLocalInput)
	}
	if !validOpenCodeLocalInputs(inputs) {
		return fmt.Errorf("%w (invalid verification paths)", errOpenCodeSnapshotIsolation)
	}
	for _, record := range records {
		if !record.matchesSandboxFiles() {
			return errOpenCodeStartupChanged
		}
	}
	// EOF means the supervisor abandoned the sandbox.
	if gateConnect {
		runtime.LockOSThread()
		// On failure leave this thread locked so the Go runtime retires it.
		if err := sendOpenCodeConnectGate(gate); err != nil {
			return err
		}
	} else if _, err := gate.Write([]byte{openCodeSnapshotReady}); err != nil {
		return fmt.Errorf("%w (signal sandbox ready)", errOpenCodeSnapshotIsolation)
	}
	var grant [1]byte
	if _, err := io.ReadFull(gate, grant[:]); err != nil || grant[0] != openCodeSnapshotReady {
		return fmt.Errorf("%w (read host admission)", errOpenCodeSnapshotIsolation)
	}
	if gate == os.Stdin {
		input, err := os.Open(os.DevNull)
		if err != nil {
			return err
		}
		defer input.Close()
		if err := unix.Dup3(int(input.Fd()), 0, 0); err != nil {
			return err
		}
	}
	return syscall.Exec(command[0], command[1:], os.Environ())
}

// Put the verified configuration behind the backend's private mount namespace.
// Git's index and objects still belong to the original snapshot repository.
func protectOpenCodeLaunch(native *exec.Cmd, executable *os.File) (*exec.Cmd, func(), *openCodeSnapshotAdmission, error) {
	planFile := os.NewFile(5, "webmux-opencode-snapshot")
	defer planFile.Close()
	plan, err := readOpenCodeSnapshotLaunch(planFile)
	if err != nil {
		return nil, nil, nil, err
	}
	return prepareOpenCodeNamespace(native, executable, &plan, false)
}

func startVerifiedOpenCodeViewer(native *exec.Cmd, executable *os.File, startup *openCodeSnapshotLaunch, continueTask func() error) (*exec.Cmd, <-chan error, func(), error) {
	if startup == nil || len(startup.StartupInputs) == 0 {
		return nil, nil, nil, errOpenCodeSnapshotIsolation
	}
	// The app server owns native snapshots. The viewer needs the same
	// startup configuration, without the server's Git write grant.
	view := &openCodeSnapshotLaunch{Root: startup.Root, StartupInputs: startup.StartupInputs}
	command, release, admission, err := prepareOpenCodeNamespace(native, executable, view, true)
	if err != nil {
		return nil, nil, nil, err
	}
	err = command.Start()
	release()
	if err != nil {
		admission.gate.Close()
		admission.close()
		return nil, nil, nil, err
	}
	exited := make(chan struct{})
	completed := make(chan error, 1)
	go func() {
		completed <- command.Wait()
		close(exited)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	var continuationErr error
	admission.beforeGrant = func() error {
		select {
		case <-exited:
			return errOpenCodeSnapshotIsolation
		case <-admission.exited:
			return errOpenCodeSnapshotIsolation
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		continuationErr = continueTask()
		return continuationErr
	}
	if admitOpenCodeSnapshotStartup(admission, ctx.Done(), exited, nil, nil) {
		return command, completed, admission.close, nil
	}
	_ = command.Process.Kill()
	<-exited
	admission.close()
	if continuationErr != nil {
		return nil, nil, nil, continuationErr
	}
	return nil, nil, nil, fmt.Errorf("%w (attached viewer)", errOpenCodeStartupChanged)
}

func prepareOpenCodeNamespace(native *exec.Cmd, executable *os.File, plan *openCodeSnapshotLaunch, viewer bool) (*exec.Cmd, func(), *openCodeSnapshotAdmission, error) {
	bwrap := "/usr/bin/bwrap"
	if _, err := os.Stat(bwrap); err != nil || plan.Git.Executable != nil && os.Getenv("GIT_OBJECT_DIRECTORY") != "" {
		return nil, nil, nil, errOpenCodeSnapshotIsolation
	}
	token, err := NewInstance()
	if err != nil {
		return nil, nil, nil, err
	}
	slot := "/webmux-opencode-" + token
	if _, err := os.Lstat(slot); !os.IsNotExist(err) {
		return nil, nil, nil, errOpenCodeSnapshotIsolation
	}
	currentDirectory := native.Dir
	if currentDirectory == "" {
		var err error
		currentDirectory, err = os.Getwd()
		if err != nil {
			return nil, nil, nil, err
		}
	}
	rootEntries, err := os.ReadDir("/")
	if err != nil {
		return nil, nil, nil, err
	}
	inputs := plan.localInputs()
	rootInputs := make(map[string]openCodeLocalInput)
	for _, input := range inputs {
		if !input.matchesLaunchFiles() {
			return nil, nil, nil, errOpenCodeStartupChanged
		}
		if filepath.Dir(input.Path) == "/" {
			rootInputs[input.Path] = input
		}
	}
	// The namespace init owns every descendant of the protected backend.
	args := []string{"--unshare-user", "--uid", strconv.Itoa(os.Getuid()), "--gid", strconv.Itoa(os.Getgid()),
		"--disable-userns", "--unshare-pid", "--die-with-parent"}
	for _, entry := range rootEntries {
		path := "/" + entry.Name()
		if _, captured := rootInputs[path]; captured {
			continue
		}
		switch {
		case path == "/proc":
			args = append(args, "--proc", path)
		case path == "/dev":
			args = append(args, "--dev-bind", path, path)
		case entry.Type()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return nil, nil, nil, err
			}
			args = append(args, "--symlink", target, path)
		case entry.IsDir() || entry.Type().IsRegular():
			args = append(args, "--bind-try", path, path)
		}
	}

	var extra []*os.File
	var sandbox *os.File
	var gate *os.File
	var admission *openCodeSnapshotAdmission
	var view *openCodeGitViewProcess
	cleanup := func() {
		for _, file := range extra {
			_ = file.Close()
		}
		if sandbox != nil && !viewer {
			sandbox.Close()
		}
	}
	fail := func(err error) (*exec.Cmd, func(), *openCodeSnapshotAdmission, error) {
		cleanup()
		if gate != nil {
			gate.Close()
		}
		if view != nil {
			view.close()
		}
		return nil, nil, nil, err
	}
	if len(inputs) > 0 || plan.GateStartupConnect {
		fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
		if err != nil {
			return fail(err)
		}
		gate = os.NewFile(uintptr(fds[0]), "webmux-opencode-start-supervisor")
		sandbox = os.NewFile(uintptr(fds[1]), "webmux-opencode-start-sandbox")
		if viewer {
			// The viewer startup helper receives the socket as fd 3.
			extra = append(extra, sandbox)
		}
		if err := unix.SetNonblock(fds[1], false); err != nil {
			return fail(err)
		}
	}
	addData := func(path string, data []byte) error {
		file, err := openCodeSealedFile(data)
		if err != nil {
			return err
		}
		args = append(args, "--perms", "0444", "--ro-bind-data", strconv.Itoa(len(extra)+3), path)
		extra = append(extra, file)
		return nil
	}
	for _, path := range slices.Sorted(maps.Keys(rootInputs)) {
		input := rootInputs[path]
		if !input.Present {
			continue
		}
		if input.Directory {
			if !input.Empty {
				return fail(errOpenCodeSnapshotIsolation)
			}
			args = append(args, "--dir", path)
		} else if err := addData(path, input.Content); err != nil {
			return fail(err)
		}
	}
	args = append(args, "--dir", slot)
	if len(plan.ModelCatalog) > 0 {
		catalog := filepath.Join(slot, "model-catalog.json")
		if err := addData(catalog, plan.ModelCatalog); err != nil {
			return fail(err)
		}
		args = append(args, "--setenv", "OPENCODE_MODELS_PATH", catalog)
	}
	var selfPath string
	if plan.Git.Executable != nil || len(inputs) > 0 || plan.GateStartupConnect {
		// The descriptor refers to the running WebMux inode, even if the installed path changes.
		self, err := os.Open("/proc/self/exe")
		if err != nil {
			return fail(err)
		}
		selfPath = "/proc/self/fd/" + strconv.Itoa(len(extra)+3)
		extra = append(extra, self)
	}
	if plan.Git.Executable != nil {
		bin := filepath.Join(slot, "bin")
		args = append(args, "--dir", bin, "--ro-bind", selfPath, filepath.Join(bin, "git"))
		git, err := sealOpenCodeGitExecutable(plan.Git.Executable)
		if err != nil {
			return fail(err)
		}
		nativeGit := filepath.Join(slot, "native-git")
		args = append(args, "--perms", "0555", "--ro-bind-data", strconv.Itoa(len(extra)+3), nativeGit)
		extra = append(extra, git)
		routes := openCodeSnapshotGitRoutes{
			Root:    filepath.Join(plan.Root, "snapshot"),
			Git:     nativeGit,
			GitArg0: plan.Git.Executable.Path,
			Global:  filepath.Join(slot, "global.gitconfig"),
			System:  filepath.Join(slot, "system.gitconfig"),
			Common:  make(map[string]string, len(plan.Files)),
		}
		if err := addData(routes.System, []byte(plan.Git.System)); err != nil {
			return fail(err)
		}
		// Git reads XDG settings before the home file. Include the two sealed
		// sources separately so an unterminated section cannot span both files.
		var includes strings.Builder
		for i, contents := range plan.Git.Global {
			source := filepath.Join(slot, fmt.Sprintf("global-%d.gitconfig", i))
			if err := addData(source, []byte(contents)); err != nil {
				return fail(err)
			}
			fmt.Fprintf(&includes, "[include]\n\tpath = %s\n", source)
		}
		if err := addData(routes.Global, []byte(includes.String())); err != nil {
			return fail(err)
		}
		for i, name := range slices.Sorted(maps.Keys(plan.Files)) {
			parts := strings.Split(name, "/")
			files := plan.Files[name]
			if len(parts) != 3 || parts[0] != "snapshot" || parts[1] == "" || parts[2] == "" ||
				!openCodeOverlayLeaf(parts[1]) || !openCodeOverlayLeaf(parts[2]) ||
				!openCodeSnapshotConfig.MatchString(files.Config) || !validOpenCodeSnapshotSettings([]byte(files.Settings)) {
				return fail(errOpenCodeSnapshotIsolation)
			}
			snapshot := filepath.Join(plan.Root, name)
			common := filepath.Join(slot, strconv.Itoa(i))
			routes.Common[snapshot] = common
			args = append(args, "--dir", common, "--dir", filepath.Join(common, "refs"), "--dir", filepath.Join(common, "objects"))
			if files.Head == "" {
				return fail(errOpenCodeSnapshotIsolation)
			}
			if err := addData(filepath.Join(common, "HEAD"), []byte(files.Head)); err != nil {
				return fail(err)
			}
			for _, ref := range slices.Sorted(maps.Keys(files.LooseRefs)) {
				if ref == "." || !fs.ValidPath(ref) || strings.ContainsRune(ref, 0) {
					return fail(errOpenCodeSnapshotIsolation)
				}
				if err := addData(filepath.Join(common, "refs", ref), files.LooseRefs[ref]); err != nil {
					return fail(err)
				}
			}
			if files.PackedRefs != nil {
				if err := addData(filepath.Join(common, "packed-refs"), files.PackedRefs); err != nil {
					return fail(err)
				}
			}
			if err := addData(filepath.Join(common, "config"), []byte(files.Config)); err != nil {
				return fail(err)
			}
			if err := addData(filepath.Join(common, "opencode.gitconfig"), []byte(files.Settings)); err != nil {
				return fail(err)
			}
		}
		routesPath := filepath.Join(slot, "routes.json")
		data, err := json.Marshal(routes)
		if err != nil {
			return fail(err)
		}
		if err := addData(routesPath, data); err != nil {
			return fail(err)
		}
		args = append(args, "--setenv", openCodeSnapshotGitRoutesEnv, routesPath, "--setenv", "PATH", bin+":"+os.Getenv("PATH"))
	}
	nativePath := native.Path
	if executable != nil {
		// Bubblewrap consumes the descriptor from its current offset. Give
		// each launch its own reader on the same sealed executable inode.
		image, err := os.Open("/proc/self/fd/" + strconv.FormatUint(uint64(executable.Fd()), 10))
		if err != nil {
			return fail(err)
		}
		nativePath = filepath.Join(slot, "opencode")
		args = append(args, "--perms", "0555", "--ro-bind-data", strconv.Itoa(len(extra)+3), nativePath)
		extra = append(extra, image)
	}
	args = append(args, "--chdir", currentDirectory)
	if len(inputs) == 0 && !plan.GateStartupConnect {
		if executable != nil {
			args = append(args, "--argv0", native.Args[0])
		}
		args = append(args, "--remount-ro", "/", "--", nativePath)
	} else {
		admission = &openCodeSnapshotAdmission{gate: gate, prepare: func() error { return nil }, close: func() {}}
		if len(rootInputs) < len(inputs) {
			view, err = startOwnedOpenCodeGitView(plan)
			if err != nil {
				return fail(err)
			}
			for _, route := range view.state.Routes {
				if gitMountContains(route.Destination, slot) {
					return fail(errOpenCodeSnapshotIsolation)
				}
				mount, err := os.Open(route.Mount)
				if err != nil {
					return fail(err)
				}
				args = append(args, "--bind", "/proc/self/fd/"+strconv.Itoa(len(extra)+3), route.Destination)
				extra = append(extra, mount)
			}
			// The recursive host-directory binds can also see the staging
			// mount. Expose the view only through its intended paths.
			args = append(args, "--tmpfs", filepath.Dir(view.state.Routes[0].Mount))
			admission.prepare, admission.close, admission.exited = view.detach, view.close, view.done
			if plan.Git.ConfigWriteKey != "" {
				admission.grantStartupEffects = view.grantConfigWrites
			}
			inputs = append(view.state.Inputs, slices.Collect(maps.Values(rootInputs))...)
		}
		start := filepath.Join(slot, "start")
		args = append(args, "--ro-bind", selfPath, start)
		data, err := json.Marshal(openCodeVerificationData(inputs))
		if err != nil {
			return fail(err)
		}
		verification := filepath.Join(slot, "startup-verification.json")
		if err := addData(verification, data); err != nil {
			return fail(err)
		}
		mode := "--recovery-opencode-snapshot-start"
		if viewer {
			mode = "--recovery-opencode-viewer-start"
		}
		args = append(args, "--remount-ro", "/", "--", start, mode, verification)
		if plan.GateStartupConnect {
			connect := &openCodeConnectGate{done: make(chan struct{}), stop: make(chan struct{})}
			admission.receiveReady = func() error { return connect.receive(gate) }
			admission.connectExited = connect.done
			closeView, grantWrites := admission.close, admission.grantStartupEffects
			admission.close = func() {
				close(connect.stop)
				closeView()
			}
			admission.grantStartupEffects = func() error {
				if grantWrites != nil {
					if err := grantWrites(); err != nil {
						return err
					}
				}
				return connect.release()
			}
			args = append(args, "--gate-startup-connect")
		}
		args = append(args, nativePath, native.Args[0])
	}
	args = append(args, native.Args[1:]...)
	protected := exec.Command(bwrap, args...)
	protected.ExtraFiles = extra
	if viewer {
		protected.Dir, protected.Env = native.Dir, native.Env
		protected.Stdin, protected.Stdout, protected.Stderr = native.Stdin, native.Stdout, native.Stderr
	} else if sandbox != nil {
		protected.Stdin = sandbox
	}
	return protected, cleanup, admission, nil
}

// RunOpenCodeSnapshotGit is the Git alias in a private OpenCode backend.
func RunOpenCodeSnapshotGit(args []string) error {
	routesPath := os.Getenv(openCodeSnapshotGitRoutesEnv)
	if !filepath.IsAbs(routesPath) {
		return errOpenCodeSnapshotIsolation
	}
	file, err := os.Open(routesPath)
	if err != nil {
		return errOpenCodeSnapshotIsolation
	}
	data, err := io.ReadAll(io.LimitReader(file, openCodeSnapshotPlanLimit+1))
	file.Close()
	var routes openCodeSnapshotGitRoutes
	if err != nil || len(data) > openCodeSnapshotPlanLimit || json.Unmarshal(data, &routes) != nil ||
		!filepath.IsAbs(routes.Git) || !filepath.IsAbs(routes.GitArg0) || !filepath.IsAbs(routes.Root) ||
		!filepath.IsAbs(routes.Global) || !filepath.IsAbs(routes.System) {
		return errOpenCodeSnapshotIsolation
	}
	gitDir, gitDirArg, err := openCodeSnapshotGitDirectory(args, routes.Root)
	if err != nil {
		return err
	}
	// Project discovery and snapshot commands both use the captured
	// configuration. Keep the live project itself available to Git.
	if err := os.Setenv("GIT_CONFIG_GLOBAL", routes.Global); err != nil {
		return err
	}
	if err := os.Setenv("GIT_CONFIG_SYSTEM", routes.System); err != nil {
		return err
	}
	if gitDir != "" {
		common := routes.Common[gitDir]
		if !filepath.IsAbs(common) {
			return errOpenCodeSnapshotIsolation
		}
		// Git's files reference backend resolves commondir from the actual
		// Git directory, independently of the GIT_COMMON_DIR override.
		if gitDirArg >= 0 {
			if strings.HasPrefix(args[gitDirArg], "--git-dir=") {
				args[gitDirArg] = "--git-dir=" + common
			} else {
				args[gitDirArg] = common
			}
		}
		if os.Getenv("GIT_INDEX_FILE") == "" {
			if err := os.Setenv("GIT_INDEX_FILE", filepath.Join(gitDir, "index")); err != nil {
				return err
			}
		}
		for name, value := range map[string]string{
			"GIT_DIR":              common,
			"GIT_COMMON_DIR":       common,
			"GIT_OBJECT_DIRECTORY": filepath.Join(gitDir, "objects"),
		} {
			if err := os.Setenv(name, value); err != nil {
				return err
			}
		}
	}
	// Git uses argv[0] to discover native helpers on some distributions.
	return syscall.Exec(routes.Git, append([]string{routes.GitArg0}, args...), os.Environ())
}

// Only the global option prefix can select a repository. Arguments to a Git
// subcommand can contain strings that resemble repository options.
func openCodeSnapshotGitDirectory(args []string, root string) (string, int, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", -1, err
	}
	directories := []string{}
	gitDirArg := -1
	if directory := os.Getenv("GIT_DIR"); directory != "" {
		directories = append(directories, directory)
	}
	for i := 0; i < len(args); i++ {
		name, value, assigned := strings.Cut(args[i], "=")
		if !strings.HasPrefix(name, "-") || name == "--" {
			break
		}
		switch name {
		case "--git-dir", "-C", "-c", "--work-tree", "--namespace", "--super-prefix", "--config-env":
			if !assigned {
				i++
				if i == len(args) {
					return "", -1, errOpenCodeSnapshotIsolation
				}
				value = args[i]
			}
		}
		switch name {
		case "--git-dir":
			gitDirArg = i
			directories = append(directories, value)
		case "-C":
			if value != "" {
				cwd = openCodeRelativePath(cwd, value)
			}
		}
	}
	inside := func(path string) bool {
		return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
	}
	for _, directory := range directories {
		path := openCodeRelativePath(cwd, directory)
		if inside(path) {
			if len(directories) != 1 {
				return "", -1, errOpenCodeSnapshotIsolation
			}
			return path, gitDirArg, nil
		}
		if real, err := filepath.EvalSymlinks(path); err == nil && inside(real) {
			return "", -1, errOpenCodeSnapshotIsolation
		}
	}
	if len(directories) == 0 {
		real, _ := filepath.EvalSymlinks(cwd)
		if inside(cwd) || inside(real) {
			return "", -1, fmt.Errorf("%w: missing explicit snapshot directory", errOpenCodeSnapshotIsolation)
		}
	}
	return "", -1, nil
}
