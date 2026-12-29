package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	openCodeExecutableMountPrefix = "webmux-opencode-executable-"
	openCodeExecutableFilename    = "opencode"
	maxOpenCodeMountedExecutable  = 512 << 20
)

var errOpenCodeExecutableMount = errors.New("could not mount the verified OpenCode executable")

func prepareOpenCodeExecutable(ctx context.Context, expected *NativeExecutable) (*os.File, func(), error) {
	if expected.validate() != nil {
		return nil, nil, errOpenCodeExecutableMount
	}
	info, err := os.Stat(expected.Path)
	if err != nil || info.Size() <= 0 || info.Size() > maxOpenCodeMountedExecutable {
		return nil, nil, errOpenCodeExecutableMount
	}
	path, closeMount, err := startOpenCodeVolumeGuard(
		"executable", openCodeExecutableMountPrefix, openCodeExecutableFilename, uint32(info.Size()),
		func(output io.Writer) error {
			rec, err := readNativeExecutableInto(ctx, expected.Path, output)
			if err != nil {
				return err
			}
			if *rec != *expected {
				return errOpenCodeExecutableMount
			}
			return nil
		},
	)
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		closeMount()
		return nil, nil, err
	}
	closeExecutable := func() {
		dir.Close()
		closeMount()
	}
	if err := verifyMountedOpenCodeExecutable(dir, expected.SHA256); err != nil {
		closeExecutable()
		return nil, nil, err
	}
	return dir, closeExecutable, nil
}

func verifyMountedOpenCodeExecutable(dir *os.File, expected string) error {
	if !openCodeExecutableVolume(dir) {
		return errOpenCodeExecutableMount
	}
	fd, err := unix.Openat(int(dir.Fd()), openCodeExecutableFilename, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), openCodeExecutableFilename)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0500 || info.Size() <= 0 || info.Size() > maxOpenCodeMountedExecutable {
		return errOpenCodeExecutableMount
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, int64(maxOpenCodeMountedExecutable)+1))
	if err != nil || n != info.Size() || hex.EncodeToString(hash.Sum(nil)) != expected {
		return errOpenCodeExecutableMount
	}
	return nil
}

func openCodeExecutableVolume(dir *os.File) bool {
	var volume unix.Statfs_t
	info, err := dir.Stat()
	return err == nil && info.IsDir() && unix.Fstatfs(int(dir.Fd()), &volume) == nil &&
		volume.Flags&unix.MNT_RDONLY != 0 && volume.Flags&unix.MNT_IGNORE_OWNERSHIP == 0
}

func pinMountedOpenCodeCommand(cmd *exec.Cmd, dir *os.File) error {
	launcher, err := os.Executable()
	if err != nil {
		return err
	}
	fd := strconv.Itoa(3 + len(cmd.ExtraFiles))
	cmd.Path = launcher
	cmd.Args = append([]string{"webmux", "--recovery-opencode-mounted", fd}, cmd.Args...)
	cmd.ExtraFiles = append(cmd.ExtraFiles, dir)
	return nil
}

// RunMountedOpenCodeCommand runs only in a dedicated launcher process. Holding
// the read-only volume directory avoids resolving its pathname again at exec.
func RunMountedOpenCodeCommand(args []string) error {
	if len(args) < 2 {
		return errOpenCodeExecutableMount
	}
	number, err := strconv.Atoi(args[0])
	if err != nil || number < 3 {
		return errOpenCodeExecutableMount
	}
	dir := os.NewFile(uintptr(number), "opencode-executable-volume")
	defer dir.Close()
	if !openCodeExecutableVolume(dir) {
		return errOpenCodeExecutableMount
	}
	if err := unix.Fchdir(number); err != nil {
		return err
	}
	syscall.CloseOnExec(number)
	return syscall.Exec("./"+openCodeExecutableFilename, args[1:], os.Environ())
}
