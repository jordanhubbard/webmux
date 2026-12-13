//go:build linux

package recovery

import (
	"context"
	"crypto/hmac"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// The stock Linux daemon copies its executable into the selected release.
// Flush only that copy when it is the authenticated journal writer.
func persistCodexWriterPackage(ctx context.Context, state HostState, activity Activity, key string) *codexWriterPackage {
	witness := state.CodexWriter
	if ctx.Err() != nil || activity.CLI != "codex" || !supportsCodexDaemonRepair(activity.CLIVersion) ||
		!activity.Running || witness == nil || state.CLI == nil ||
		!reflect.DeepEqual(witness.CLI, *state.CLI) ||
		!hmac.Equal([]byte(witness.Signature), []byte(witness.sign(key))) {
		return nil
	}
	home, reason := codexRecoveryHome(activity.Configuration)
	if reason != "" {
		return nil
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil
	}
	processes := witness.Processes
	boot := currentExecutionBoot()
	namespace, err := codexPIDNamespace()
	if err != nil || !boot.valid() || !processes.Boot.valid() ||
		*boot != *processes.Boot || namespace != processes.Namespace {
		return nil
	}
	writer := processes.Writer
	if birth, status, err := codexProcessState(writer.PID); err != nil || birth != writer.Birth || status == "Z" {
		return nil
	}
	executable := filepath.Join("/proc", strconv.Itoa(writer.PID), "exe")
	path, err := os.Readlink(executable)
	if err != nil {
		return nil
	}
	packages := filepath.Join(home, "packages", "app-server-daemon")
	relative, err := filepath.Rel(packages, path)
	parts := strings.Split(relative, string(filepath.Separator))
	if err != nil || len(parts) != 4 || parts[0] != "releases" || parts[1] == "" ||
		!filepath.IsLocal(relative) || parts[2] != "bin" || parts[3] != "codex" {
		return nil
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil
	}
	defer root.Close()
	selection := filepath.Join("packages", "app-server-daemon", "current")
	target, err := root.Readlink(selection)
	if err != nil {
		return nil
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(packages, target)
	}
	if filepath.Clean(target) != filepath.Dir(filepath.Dir(path)) {
		return nil
	}
	name := filepath.Join("packages", "app-server-daemon", relative)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := root.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(opened, info) {
		return nil
	}
	processFile, err := os.Stat(executable)
	owner, owned := opened.Sys().(*syscall.Stat_t)
	if err != nil || !os.SameFile(opened, processFile) || !owned || owner.Uid != uint32(os.Geteuid()) {
		return nil
	}
	if birth, status, err := codexProcessState(writer.PID); err != nil || birth != writer.Birth || status == "Z" {
		return nil
	}
	// A package sync failure does not invalidate the durable task journal.
	// A later observation can retry the barrier.
	if syncNativeJournal(ctx, root, name, file, opened) != nil {
		return nil
	}
	if activity.Configuration == nil || activity.Configuration.Executable.validate() != nil {
		return nil
	}
	receipt := codexWriterPackage{Home: home, Name: name, UID: owner.Uid, Device: uint64(owner.Dev), Inode: owner.Ino}
	if witness.Package != nil && *witness.Package == receipt {
		return witness.Package
	}
	image, err := readNativeExecutable(ctx, path)
	if err != nil || image.Path != path || image.SHA256 != activity.Configuration.Executable.SHA256 {
		return nil
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(opened, current) || opened.ModTime() != current.ModTime() || opened.Size() != current.Size() {
		return nil
	}
	return &receipt
}

func codexProcessState(pid int) (birth, state string, err error) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", "", err
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return "", "", errors.New("missing process name boundary")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) <= 19 {
		return "", "", errors.New("missing process start time")
	}
	if _, err := strconv.ParseUint(fields[19], 10, 64); err != nil {
		return "", "", err
	}
	return fields[19], fields[0], nil
}

func codexDescriptorCanWrite(descriptor string) bool {
	info := filepath.Join(filepath.Dir(filepath.Dir(descriptor)), "fdinfo", filepath.Base(descriptor))
	data, err := os.ReadFile(info)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "flags:"); ok {
			flags, err := strconv.ParseUint(strings.TrimSpace(value), 8, 64)
			return err == nil && flags&unix.O_ACCMODE != unix.O_RDONLY
		}
	}
	return false
}

func codexPIDNamespace() (string, error) {
	pid, err := os.Readlink("/proc/self")
	if err != nil || pid != strconv.Itoa(os.Getpid()) {
		return "", errors.New("procfs does not describe the current PID namespace")
	}
	return os.Readlink("/proc/self/ns/pid")
}

func observeCodexWriter(launcher int, journal string) *codexWriterProcesses {
	boot := currentExecutionBoot()
	namespace, namespaceErr := codexPIDNamespace()
	real, pathErr := filepath.EvalSymlinks(journal)
	info, statErr := os.Stat(real)
	started, state, birthErr := codexProcessState(launcher)
	if !boot.valid() || namespaceErr != nil || pathErr != nil || statErr != nil || !info.Mode().IsRegular() || birthErr != nil || state == "Z" {
		return nil
	}
	journalStat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || journalStat.Ino == 0 {
		return nil
	}
	var writer codexProcessStamp
	var ambiguous bool
	files := processTreeOpenFilesWithOwner(launcher, func(path string) bool { return path == real }, func(pid int, descriptor string) {
		birth, state, err := codexProcessState(pid)
		if err != nil || state == "Z" || !codexDescriptorCanWrite(descriptor) {
			return
		}
		opened, err := os.Stat(descriptor)
		if err != nil || !os.SameFile(info, opened) {
			return
		}
		if now, state, err := codexProcessState(pid); err != nil || state == "Z" || now != birth {
			return
		}
		if writer.PID != 0 && writer.PID != pid {
			ambiguous = true
		}
		writer = codexProcessStamp{PID: pid, Birth: birth}
	})
	if now, state, err := codexProcessState(launcher); err != nil || state == "Z" || now != started || len(files) == 0 || writer.PID == 0 || ambiguous {
		return nil
	}
	return &codexWriterProcesses{
		Boot: boot, Namespace: namespace, Launcher: codexProcessStamp{PID: launcher, Birth: started}, Writer: writer,
		Device: uint64(journalStat.Dev), Inode: journalStat.Ino,
	}
}

func exitedCodexProcess(stamp codexProcessStamp) bool {
	if stamp.PID <= 1 || stamp.Birth == "" {
		return false
	}
	birth, state, err := codexProcessState(stamp.PID)
	if err == nil {
		return birth != stamp.Birth || state == "Z" || state == "X"
	}
	// A missing proc entry is insufficient when PID visibility is restricted.
	return errors.Is(err, os.ErrNotExist) && errors.Is(unix.Kill(stamp.PID, 0), unix.ESRCH)
}

func codexWriterExited(processes codexWriterProcesses, journal string) bool {
	current := currentExecutionBoot()
	namespace, namespaceErr := codexPIDNamespace()
	if !current.valid() || !processes.Boot.valid() || current.Host != processes.Boot.Host ||
		processes.Launcher.PID <= 1 || processes.Writer.PID <= 1 || processes.Launcher.Birth == "" || processes.Writer.Birth == "" ||
		processes.Inode == 0 || namespaceErr != nil {
		return false
	}
	if *current == *processes.Boot &&
		(namespace != processes.Namespace || !exitedCodexProcess(processes.Launcher) || !exitedCodexProcess(processes.Writer)) {
		return false
	}
	info, err := os.Stat(journal)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return matchesCodexWriterJournal(processes, info) && !liveCodexJournalWriter(info)
}

func matchesCodexWriterJournal(processes codexWriterProcesses, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint64(stat.Dev) == processes.Device && stat.Ino == processes.Inode
}

// A replacement writer may have taken ownership while the original launcher
// was exiting. Refuse on an open journal or unreadable same-user Codex
// process rather than create a second writer for the saved conversation.
func liveCodexJournalWriter(info os.FileInfo) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		root := filepath.Join("/proc", entry.Name())
		process, err := os.Stat(root)
		if err != nil {
			continue
		}
		stat, ok := process.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) {
			continue
		}
		exe, err := os.Readlink(filepath.Join(root, "exe"))
		if err != nil {
			name, _ := os.ReadFile(filepath.Join(root, "comm"))
			if strings.HasPrefix(string(name), "codex") && !errors.Is(err, os.ErrNotExist) {
				return true
			}
			continue
		}
		if !strings.HasPrefix(filepath.Base(exe), "codex") {
			continue
		}
		descriptors, err := os.ReadDir(filepath.Join(root, "fd"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return true
		}
		for _, descriptor := range descriptors {
			path := filepath.Join(root, "fd", descriptor.Name())
			candidate, err := os.Stat(path)
			if err != nil && !errors.Is(err, os.ErrNotExist) || err == nil && os.SameFile(info, candidate) {
				return true
			}
		}
	}
	return false
}
