//go:build linux

package recovery

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func TestWaitingWorkerRepairsOnlyBoundCodexDaemonBeforeConsumption(t *testing.T) {
	boot := currentExecutionBoot()
	if !boot.valid() {
		t.Skip("execution boot identity is unavailable")
	}
	request := waitingFixture(t)
	activity, text := taskJournalFixture(t, taskBoundary("task_started", "original"))
	home := activity.Configuration.Roots["CODEX_HOME"]
	if err := os.Chmod(home, 0700); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(codexDaemonRoot, "releases", "original", "bin", "codex")
	path := filepath.Join(home, name)
	operation := filepath.Join(home, "app-server-daemon", "daemon.lock")
	install := filepath.Join(home, codexDaemonRoot, "install.lock")
	selection := filepath.Join(home, codexDaemonRoot, "current")
	for _, dir := range []string{filepath.Dir(path), filepath.Dir(operation)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	original, err := os.ReadFile(activity.Configuration.Executable.Path)
	if err != nil {
		t.Fatal(err)
	}
	damaged := []byte("damaged managed executable")
	for file, bytes := range map[string][]byte{path: damaged, operation: nil, install: nil} {
		if err := os.WriteFile(file, bytes, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("releases/original", selection); err != nil {
		t.Fatal(err)
	}
	journal, err := os.Stat(activity.NativeStateFile)
	if err != nil {
		t.Fatal(err)
	}
	image, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := image.Sys().(*syscall.Stat_t)
	journalStat := journal.Sys().(*syscall.Stat_t)
	cli := Event{Kind: "cli", Platform: "linux", CLI: "codex", Version: "codex-cli 0.177.3",
		Instance: activity.ShellInstance, NativeEvidence: "process-state", SessionID: activity.NativeSessionID,
		StateFile: activity.NativeStateFile, Cwd: activity.Cwd, Configuration: activity.Configuration}
	priorBoot := *boot
	priorBoot.Boot = strings.Repeat("a", 64)
	if priorBoot.Boot == boot.Boot {
		priorBoot.Boot = strings.Repeat("b", 64)
	}
	pkg := codexWriterPackage{Home: home, Name: name, UID: st.Uid, Device: uint64(st.Dev), Inode: st.Ino}
	witness := codexWriterWitness{CLI: cli, Package: &pkg, Processes: codexWriterProcesses{
		Boot: &priorBoot, Launcher: codexProcessStamp{PID: 2, Birth: "1"}, Writer: codexProcessStamp{PID: 3, Birth: "1"},
		Device: uint64(journalStat.Dev), Inode: journalStat.Ino,
	}}
	witness.Signature = witness.sign(testHostKey)
	cli.NativeEvidence = "unavailable"
	state, err := updateHostState(testHostSession, testHostKey, false, func(s *HostState) error {
		s.CLI = &cli
		s.CodexWriter = &witness
		s.TaskHistory = sealTaskCheckpoint(&TaskCheckpoint{Provider: "codex", NativeSessionID: cli.SessionID, TaskID: "original", Status: "blocked", Reason: codexToolOutcomeUncertainReason,
			SourceFile: cli.StateFile, SourceBytes: int64(len(text)), BoundaryOffset: 1, Sequence: 2, SourceDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(text)))}, testHostKey)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	request.Action.Kind = "native"
	request.Action.Revision = state.Revision
	prepared := preparedAction{Kind: "native", CLI: "codex", Configuration: cli.Configuration}
	accept := func() error {
		_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) { return prepared, nil })
		return err
	}
	expect := func(file string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(file)
		if err != nil || string(got) != string(want) {
			t.Fatalf("%s: %q instead of %q (%v)", file, got, want, err)
		}
	}
	// Standard Linux developer installations can contain group-writable
	// release directories. This only bars replacement of damaged bytes.
	release := filepath.Dir(filepath.Dir(path))
	if err := os.Chmod(release, 0775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0700); err != nil {
		t.Fatal(err)
	}
	if err := pkg.repair(t.Context(), *cli.Configuration.Executable); err != nil {
		t.Fatal("healthy group-writable release", err)
	}
	if err := os.WriteFile(path, damaged, 0700); err != nil {
		t.Fatal(err)
	}
	if err := pkg.repair(t.Context(), *cli.Configuration.Executable); err == nil {
		t.Fatal("repaired a group-writable damaged release")
	}
	expect(path, damaged)
	if err := os.Chmod(release, 0700); err != nil {
		t.Fatal(err)
	}
	// An altered package receipt and legitimate native package reselection
	// each leave the managed installation under its original owner.
	forged := hostSnapshot(t)
	forged.CodexWriter.Package.Inode++
	if err := repairCodexWriterPackage(t.Context(), forged, testHostKey, prepared); err != nil {
		t.Fatal(err)
	}
	expect(path, damaged)
	if err := os.Remove(selection); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("releases/newer", selection); err != nil {
		t.Fatal(err)
	}
	if err := pkg.repair(t.Context(), *cli.Configuration.Executable); err != nil {
		t.Fatal(err)
	}
	expect(path, damaged)
	if err := os.Remove(selection); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("releases/original", selection); err != nil {
		t.Fatal(err)
	}
	for _, lock := range []string{operation, install} {
		file, err := os.OpenFile(lock, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		if err := accept(); err == nil {
			t.Fatal("consumed recovery while the native lock was held")
		}
		_ = file.Close()
		expect(path, damaged)
		if len(hostSnapshot(t).Consumed) != 0 {
			t.Fatal("a refused repair consumed the action")
		}
	}
	directory := filepath.Join(home, codexDaemonRoot, "install.lock.d")
	if err := os.Symlink("unrelated-native-installer", directory); err != nil {
		t.Fatal(err)
	}
	if err := accept(); err == nil {
		t.Fatal("consumed recovery while the directory lock was held")
	}
	if err := os.Remove(directory); err != nil {
		t.Fatal(err)
	}
	// Simulate the lock left by a severed earlier recovery and a surviving
	// damaged inode backup from before its publication boundary.
	stale := filepath.Join(home, codexDaemonRoot, codexRepairOwnerPrefix+"stopped")
	strandOldLock := func() {
		if err := os.Mkdir(stale, 0700); err != nil {
			t.Fatal(err)
		}
		for file, value := range map[string]string{"boot": priorBoot.Boot, "pid": "3"} {
			if err := os.WriteFile(filepath.Join(stale, file), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(stale, directory); err != nil {
			t.Fatal(err)
		}
	}
	strandOldLock()
	backup := filepath.Join(home, pkg.damagedBackup())
	if err := os.Mkdir(filepath.Dir(backup), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := accept(); err != nil {
		t.Fatal(err)
	}
	expect(path, original)
	expect(backup, damaged)
	if to, err := os.Readlink(selection); err != nil || to != "releases/original" {
		t.Fatal(to, err)
	}
	strandOldLock()
	if err := pkg.repair(context.Background(), *cli.Configuration.Executable); err != nil {
		t.Fatal("retry after rename", err)
	}
	if state := hostSnapshot(t); len(state.Consumed) != 1 || state.Consumed[0] != testActionID {
		t.Fatal(state.Consumed)
	}
	if err := accept(); err == nil {
		t.Fatal("duplicate recovery")
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Fatal("stale lock owner remains", err)
	}
}
