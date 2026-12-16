package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestReapOwnedFixtureClassifiesOutcomesWithoutMasking(t *testing.T) {
	closed := func() chan struct{} { c := make(chan struct{}); close(c); return c }
	probes := 0
	probe := func() string { probes++; return "running" }
	none := func() error { return nil }

	reaped := reapOwnedFixture(none, closed(), none, probe, time.Second, time.Second)
	if failure := reaped.failure(); failure != "" || probes != 0 {
		t.Fatalf("prompt reap reported %q after %d probes", failure, probes)
	}
	done := reapOwnedFixture(func() error { return os.ErrProcessDone }, closed(), none, probe, time.Second, time.Second)
	if failure := done.failure(); failure != "" {
		t.Fatalf("already-exited process reported %q", failure)
	}
	denied := reapOwnedFixture(func() error { return errors.New("access denied") }, closed(), none, probe, time.Second, time.Second)
	if failure := denied.failure(); !strings.Contains(failure, "access denied") {
		t.Fatalf("kill failure hidden: %q", failure)
	}

	never := reapOwnedFixture(none, make(chan struct{}), none, probe, 10*time.Millisecond, 10*time.Millisecond)
	failure := never.failure()
	if !strings.Contains(failure, "did not reap") || !strings.Contains(failure, "stateAtDeadline=running") || !strings.Contains(failure, "wait=pending") || probes != 2 {
		t.Fatalf("stuck server evidence: %q (probes=%d)", failure, probes)
	}

	late := make(chan struct{})
	go func() { time.Sleep(40 * time.Millisecond); close(late) }()
	exitedState := func() string { return "exited(code=1)" }
	slow := reapOwnedFixture(none, late, func() error { return errors.New("exit status 1") }, exitedState, 10*time.Millisecond, 5*time.Second)
	failure = slow.failure()
	if slow.Reaped || slow.LateReap <= 0 || !strings.Contains(failure, "did not reap") || !strings.Contains(failure, "wait=returned-late") || !strings.Contains(failure, "exit status 1") {
		t.Fatalf("late reap must remain a failure with timing: %q", failure)
	}
}

func TestReapOwnedFixtureStopsRealChild(t *testing.T) {
	if os.Getenv("WEBMUX_REAP_FIXTURE_CHILD") == "1" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestReapOwnedFixtureStopsRealChild$")
	command.Env = append(os.Environ(), "WEBMUX_REAP_FIXTURE_CHILD=1")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	pid := command.Process.Pid
	if state := nativeProcessState(pid); state != "running" && state != "present" {
		t.Fatalf("live child state = %q", state)
	}
	waited := make(chan struct{})
	var waitErr error
	go func() { waitErr = command.Wait(); close(waited) }()
	reap := reapOwnedFixture(command.Process.Kill, waited, func() error { return waitErr },
		func() string { return nativeProcessState(pid) }, 5*time.Second, 10*time.Second)
	if failure := reap.failure(); failure != "" || !reap.Reaped || reap.WaitErr == nil {
		t.Fatalf("killed child: %q reaped=%v waitErr=%v", failure, reap.Reaped, reap.WaitErr)
	}
	if state := nativeProcessState(pid); state != "absent" && !strings.HasPrefix(state, "exited") {
		t.Fatalf("reaped child state = %q", state)
	}
}
