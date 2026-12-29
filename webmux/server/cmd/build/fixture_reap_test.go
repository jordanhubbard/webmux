package main

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// fixtureReap is the bounded evidence collected when an owned fixture server is
// stopped. It separates "Kill failed", "the process did not exit" and "the
// process exited but Wait did not return" without changing the reap deadline:
// any outcome other than a reap inside deadline is still a test failure.
type fixtureReap struct {
	KillErr    error
	Reaped     bool          // Wait returned inside the original deadline.
	LateReap   time.Duration // >0 when Wait returned only during the grace window.
	StateAtDue string        // native process state when the deadline expired.
	StateAtEnd string        // native process state after the grace window.
	WaitErr    error
}

func (r fixtureReap) failure() string {
	if r.Reaped {
		if r.KillErr != nil && !errors.Is(r.KillErr, os.ErrProcessDone) {
			return fmt.Sprintf("stop owned fixture server: %v", r.KillErr)
		}
		return ""
	}
	late := "wait=pending"
	if r.LateReap > 0 {
		late = fmt.Sprintf("wait=returned-late after=%s waitErr=%v", r.LateReap.Round(time.Millisecond), r.WaitErr)
	}
	return fmt.Sprintf("owned fixture server did not reap: kill=%v stateAtDeadline=%s %s stateAfterGrace=%s",
		r.KillErr, r.StateAtDue, late, r.StateAtEnd)
}

// reapOwnedFixture kills the fixture and waits up to deadline for waited to
// close. On timeout it probes the native process state, then observes Wait for
// at most grace more so a late reap is reported (still as a failure) rather
// than indistinguishable from a process that never exits.
func reapOwnedFixture(kill func() error, waited <-chan struct{}, waitErr func() error, probe func() string, deadline, grace time.Duration) fixtureReap {
	started := time.Now()
	result := fixtureReap{KillErr: kill()}
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	select {
	case <-waited:
		result.Reaped = true
		result.WaitErr = waitErr()
		return result
	case <-timer.C:
	}
	result.StateAtDue = probe()
	timer.Reset(grace)
	select {
	case <-waited:
		result.LateReap = time.Since(started)
		result.WaitErr = waitErr()
	case <-timer.C:
	}
	result.StateAtEnd = probe()
	return result
}
