package recovery

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	openCodeCatalogMountParent = "/private/tmp"
	openCodeCatalogMountPrefix = "webmux-opencode-catalog-"
	openCodeCatalogFilename    = "models.json"
)

var errOpenCodeCatalogMount = errors.New("could not mount the verified OpenCode model catalog")

func mountOpenCodeCatalog(catalog []byte) (string, func(), error) {
	if len(catalog) == 0 || len(catalog) > maxOpenCodeCatalogBytes {
		return "", nil, errOpenCodeCatalogMount
	}
	self, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	input, owner, err := os.Pipe()
	if err != nil {
		return "", nil, err
	}
	defer input.Close()
	closeOwner := func() { _ = owner.Close() }
	reply, ready, err := os.Pipe()
	if err != nil {
		closeOwner()
		return "", nil, err
	}
	defer reply.Close()
	defer ready.Close()

	guard := exec.Command(self, "--recovery-opencode-catalog-guard")
	guard.Args[0] = "webmux"
	guard.Stdin, guard.Stdout = input, ready
	guard.Stderr = os.Stderr
	// Retain the login session for DiskImages while keeping the mount guard
	// outside the terminal and backend process groups.
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := guard.Start(); err != nil {
		closeOwner()
		return "", nil, err
	}
	go func() { _ = guard.Wait() }()
	_ = ready.Close()
	deadline := time.Now().Add(20 * time.Second)
	if owner.SetWriteDeadline(deadline) != nil || reply.SetReadDeadline(deadline) != nil ||
		binary.Write(owner, binary.BigEndian, uint32(len(catalog))) != nil {
		closeOwner()
		return "", nil, errOpenCodeCatalogMount
	}
	if _, err := owner.Write(catalog); err != nil {
		closeOwner()
		return "", nil, errOpenCodeCatalogMount
	}
	line, err := bufio.NewReader(io.LimitReader(reply, 512)).ReadString('\n')
	path := strings.TrimSuffix(line, "\n")
	dir := filepath.Dir(path)
	if err != nil || filepath.Dir(dir) != openCodeCatalogMountParent ||
		!strings.HasPrefix(filepath.Base(dir), openCodeCatalogMountPrefix) || filepath.Base(path) != openCodeCatalogFilename {
		closeOwner()
		return "", nil, errOpenCodeCatalogMount
	}
	return path, closeOwner, nil
}

// RunOpenCodeCatalogGuard owns a read-only mount until the launcher's pipe closes.
func RunOpenCodeCatalogGuard() (result error) {
	signal.Ignore(syscall.SIGHUP)
	if input, err := os.Stdin.Stat(); err != nil || input.Mode()&os.ModeNamedPipe == 0 {
		return errOpenCodeCatalogMount
	}
	var size uint32
	if err := binary.Read(os.Stdin, binary.BigEndian, &size); err != nil || size == 0 || size > maxOpenCodeCatalogBytes {
		return errOpenCodeCatalogMount
	}
	catalog := make([]byte, size)
	if _, err := io.ReadFull(os.Stdin, catalog); err != nil {
		return errOpenCodeCatalogMount
	}
	parent, err := os.Lstat(openCodeCatalogMountParent)
	if err != nil || !parent.IsDir() || parent.Mode()&os.ModeSticky == 0 {
		return errOpenCodeCatalogMount
	}
	owner, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return errOpenCodeCatalogMount
	}

	stage, err := os.MkdirTemp(openCodeCatalogMountParent, "webmux-opencode-catalog-image-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	input := filepath.Join(stage, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(input, openCodeCatalogFilename), catalog, 0600); err != nil {
		return err
	}
	image := filepath.Join(stage, "catalog.dmg")
	// Build the HFS+ image directly. The mount checks below still verify that
	// the catalog has its original owner and bytes on a read-only volume.
	if err := openCodeDiskImage("makehybrid", "-quiet", "-hfs", "-o", image, input); err != nil {
		return fmt.Errorf("%w: image creation failed", errOpenCodeCatalogMount)
	}
	mount, err := os.MkdirTemp(openCodeCatalogMountParent, openCodeCatalogMountPrefix)
	if err != nil {
		return err
	}
	defer os.Remove(mount)
	attachErr := openCodeDiskImage("attach", "-quiet", "-readonly", "-nobrowse", "-noautoopen", "-owners", "on",
		"-mountpoint", mount, image)
	var volume unix.Statfs_t
	if err := unix.Statfs(mount, &volume); err != nil || unix.ByteSliceToString(volume.Mntonname[:]) != mount {
		return errOpenCodeCatalogMount
	}
	defer func() {
		var current unix.Statfs_t
		if unix.Statfs(mount, &current) == nil && current.Fsid == volume.Fsid &&
			unix.ByteSliceToString(current.Mntonname[:]) == mount {
			if err := openCodeDiskImage("detach", "-quiet", "-force", mount); err != nil {
				result = errors.Join(result, errors.New("could not detach the OpenCode catalog volume"))
			}
		}
	}()
	if attachErr != nil || volume.Flags&unix.MNT_RDONLY == 0 || volume.Flags&unix.MNT_IGNORE_OWNERSHIP != 0 {
		return errOpenCodeCatalogMount
	}
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	path := filepath.Join(mount, openCodeCatalogFilename)
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return errOpenCodeCatalogMount
	}
	fileOwner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || fileOwner.Uid != uint32(os.Getuid()) {
		return errOpenCodeCatalogMount
	}
	mounted, err := io.ReadAll(io.LimitReader(file, int64(size)+1))
	if err != nil || !bytes.Equal(mounted, catalog) {
		return errOpenCodeCatalogMount
	}
	if _, err := fmt.Fprintln(os.Stdout, path); err != nil {
		return err
	}
	var extra [1]byte
	if _, err := os.Stdin.Read(extra[:]); err != io.EOF {
		return errOpenCodeCatalogMount
	}
	return nil
}

func openCodeDiskImage(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/usr/bin/hdiutil", args...).Run()
}
