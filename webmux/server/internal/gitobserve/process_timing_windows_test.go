package gitobserve

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsProcessExitIsSeparateFromPipeDrain(t *testing.T) {
	const fixture = "WEBMUX_GITOBSERVE_WINDOWS_PIPE"
	const directory = "WEBMUX_GITOBSERVE_WINDOWS_PIPE_DIR"
	args := []string{"-test.run=^TestWindowsProcessExitIsSeparateFromPipeDrain$"}
	switch os.Getenv(fixture) {
	case "child":
		// Keep the inherited writer open until the test has measured its drain.
		path := os.Getenv(directory)
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(path, "release")); err == nil {
				_ = os.WriteFile(filepath.Join(path, "done"), nil, 0600)
				os.Exit(0)
			}
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(1)
	case "parent":
		child := exec.Command(os.Args[0], args...)
		child.Env = append(os.Environ(), fixture+"=child")
		child.Stdout = os.Stdout
		if err := child.Start(); err != nil {
			os.Exit(2)
		}
		_ = child.Process.Release()
		os.Exit(0)
	}

	path := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var timing *WindowsProcessTiming
	ctx = WithTrace(ctx, func(event Event) { timing = event.WindowsProcess })
	command := exec.CommandContext(ctx, os.Args[0], args...)
	command.Env = append(os.Environ(), fixture+"=parent", directory+"="+path)
	command.Stdout = &bytes.Buffer{}
	command.WaitDelay = 150 * time.Millisecond
	err := Run(ctx, "fixture", time.Now(), command)
	if err := os.WriteFile(filepath.Join(path, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(err, exec.ErrWaitDelay) || command.ProcessState.ExitCode() != 0 {
		t.Fatalf("expected a successful exit and a delayed output drain, got %v", err)
	}
	if timing == nil || timing.Elapsed < 0 || timing.CPU < 0 || timing.AfterExit < 100*time.Millisecond {
		t.Fatalf("missing process exit/drain timing: %+v", timing)
	}
	if timing.PID != command.ProcessState.Pid() || timing.CreatedUnixMillis <= 0 {
		t.Fatalf("missing process correlation fields: %+v", timing)
	}
	t.Logf("child lifetime %s, CPU %s, post-exit drain %s", timing.Elapsed, timing.CPU, timing.AfterExit)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(path, "done")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("output fixture did not finish")
}
