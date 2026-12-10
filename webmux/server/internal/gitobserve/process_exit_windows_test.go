package gitobserve

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestTraceSeparatesWindowsExitFromOutputCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var event Event
	ctx = WithTrace(ctx, func(e Event) { event = e })
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCommandFixture$", "--", "launch-output-holder")
	command.Env = append(os.Environ(), "WEBMUX_GITOBSERVE_FIXTURE=1", "GORACE=atexit_sleep_ms=0")
	command.Stdout = &bytes.Buffer{}
	command.WaitDelay = 100 * time.Millisecond
	err := Run(ctx, "fixture", time.Now(), command)
	if !errors.Is(err, exec.ErrWaitDelay) || event.ExitCode != 0 || event.ProcessCPU == nil {
		t.Fatalf("expected the direct process to exit before output closed: event=%+v err=%v", event, err)
	}
	if event.WaitAfterProcessExit == nil || *event.WaitAfterProcessExit < 50*time.Millisecond {
		t.Fatalf("expected observable output cleanup after exit: %+v", event.WaitAfterProcessExit)
	}
	if event.StartBeforeCreation == nil || *event.StartBeforeCreation < 0 || *event.StartBeforeCreation > event.Start {
		t.Fatalf("expected process creation within Start: %+v", event)
	}
}
