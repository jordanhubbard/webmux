package gitobserve

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWindowsOwnedGitPreservesOutputAndExitStatus(t *testing.T) {
	var timing Event
	ctx := WithTrace(WithCommandScope(t.Context()), func(event Event) { timing = event })
	command, preparation := CommandContext(ctx, "-c", "alias.webmuxprobe=!f() { printf '%s' \"$WEBMUX_FIXTURE\"; echo witness-error >&2; exit 5; }; f", "webmuxprobe")
	command.Dir = t.TempDir()
	command.Env = append(os.Environ(), "WEBMUX_FIXTURE=fixture-value")
	command.WaitDelay = 200 * time.Millisecond
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	var exit *exec.ExitError
	if err := Run(ctx, "test.windows-owned-git", time.Now(), command, preparation); !errors.As(err, &exit) || exit.ExitCode() != 5 {
		t.Fatalf("owned Git exit: %v", err)
	}
	if stdout.String() != "fixture-value" || strings.TrimSpace(stderr.String()) != "witness-error" {
		t.Fatalf("owned Git output changed: %q, %q", stdout.String(), stderr.String())
	}
	if timing.ExitCode != 5 || timing.Outcome != "command-error" || timing.WindowsProcess == nil {
		t.Fatalf("owned Git timing was lost: %+v", timing)
	}
	if job := timing.WindowsJob; job == nil || job.TotalProcesses < 2 || job.ActiveProcesses > job.TotalProcesses ||
		job.CPU < timing.WindowsProcess.CPU || job.ReadOperations == 0 || (job.ActiveProcesses == 0 && job.Processes != nil) {
		t.Fatalf("owned Git job did not account for descendants: %+v", job)
	}
	launch := timing.WindowsLaunch
	if launch == nil || launch.CreateProcess == nil || launch.Streams < 0 || launch.Streams > launch.BeforeCreate ||
		*launch.CreateProcess < 0 || launch.BeforeCreate+*launch.CreateProcess > timing.Start {
		t.Fatalf("Windows launch timing was lost or outside the start interval: %+v", launch)
	}
	wait := timing.WindowsWait
	if wait == nil || wait.ExitObservedAfter == nil || *wait.ExitObservedAfter < 0 || wait.OutputDrain < 0 ||
		wait.JobCleanup < 0 || wait.OutputDrain+wait.JobCleanup > timing.Start+timing.Wait ||
		wait.JobAccounting < 0 || wait.JobHandleClose < 0 || wait.DeadlineToJobClose != nil {
		t.Fatalf("Windows wait timing was lost or outside the wait interval: %+v", wait)
	}
}

func TestWindowsOwnedGitCancellationStopsDescendants(t *testing.T) {
	var timing Event
	ctx, cancel := context.WithCancel(WithTrace(t.Context(), func(event Event) { timing = event }))
	defer cancel()
	command, preparation := CommandContext(ctx, "-c", "alias.webmuxprobe=!f() { echo ready > child-ready; sleep 2; echo late > child-late; }; f", "webmuxprobe")
	command.Dir = t.TempDir()
	command.WaitDelay = 200 * time.Millisecond
	command.Stdout = &bytes.Buffer{}
	wait := Start(ctx, "test.windows-owned-git", time.Now(), command, preparation)
	if command.Process == nil {
		t.Fatalf("Git did not start: %v", wait())
	}
	ready := filepath.Join(command.Dir, "child-ready")
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			_ = wait()
			t.Fatal("Git child did not reach the ready marker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	started := time.Now()
	cancel()
	if err := wait(); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel returned %v", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("Git witness did not stop promptly after cancellation: %s", elapsed)
	}
	if job := timing.WindowsJob; job == nil || job.TotalProcesses < 2 || job.ActiveProcesses == 0 {
		t.Fatalf("owned Git job did not account for live descendants at cancellation: %+v", job)
	}
	requireLiveGitJobProcesses(t, timing.WindowsJob)
	if timing.WindowsWait == nil || timing.WindowsWait.JobAccounting < 0 || timing.WindowsWait.JobHandleClose < 0 ||
		timing.WindowsWait.DeadlineToJobClose != nil {
		t.Fatalf("manual cancellation did not retain job-close timing: %+v", timing.WindowsWait)
	}
	time.Sleep(2200 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(command.Dir, "child-late")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Git child survived cancellation: %v", err)
	}
}

func TestWindowsOwnedGitFinishesJobBeforeJoin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	command, preparation := CommandContext(ctx, "-c", "alias.webmuxprobe=!f() { ( echo ready > child-ready; sleep 3; echo late > child-late ) </dev/null >/dev/null 2>&1 & while [ ! -f child-ready ]; do sleep 0.01; done; echo started; }; f", "webmuxprobe")
	command.Dir = t.TempDir()
	command.WaitDelay = 200 * time.Millisecond
	var stdout bytes.Buffer
	command.Stdout = &stdout
	wait := Start(ctx, "test.windows-owned-git", time.Now(), command, preparation)
	if command.Process == nil {
		t.Fatalf("Git did not start: %v", wait())
	}
	// The caller may be joining another command while this job exits.
	// Give a surviving descendant enough time to write its marker.
	ready := filepath.Join(command.Dir, "child-ready")
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("Git descendant did not start: %v", wait())
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(3500 * time.Millisecond)
	_, markerErr := os.Stat(filepath.Join(command.Dir, "child-late"))
	if err := wait(); err != nil {
		t.Fatalf("owned Git exit: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != "started" {
		t.Fatalf("owned Git output changed: %q", stdout.String())
	}
	if !errors.Is(markerErr, os.ErrNotExist) {
		t.Fatalf("descendant survived until the caller joined Git: %v", markerErr)
	}
}

// The cancellation snapshot must separate the launcher from its live children.
func requireLiveGitJobProcesses(t *testing.T, job *WindowsJobAccounting) {
	t.Helper()
	if job.ReadOperations == 0 || len(job.Processes) == 0 || len(job.Processes) > MaxWindowsJobProcesses {
		t.Fatalf("owned Git job did not snapshot live members at cancellation: %+v", job)
	}
	roots, children := 0, 0
	for _, process := range job.Processes {
		switch {
		case process.Root:
			if process.CreatedAfterRoot != 0 {
				t.Fatalf("root creation was not the reference point: %+v", process)
			}
			roots++
		case process.CreatedAfterRoot < 0 || process.CPU < 0:
			t.Fatalf("invalid live job member timing: %+v", process)
		default:
			children++
		}
	}
	if roots > 1 || children == 0 {
		t.Fatalf("live job members were not attributed to the Git root: %+v", job.Processes)
	}
}
