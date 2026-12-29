// Package gitobserve provides opt-in, value-free timing of local Git commands.
// Callers retain their existing command, environment, output bounds and deadline.
package gitobserve

import (
	"context"
	"errors"
	"os/exec"
	"time"
)

// Event deliberately contains no argv, paths, environment, output or error text.
// Prepare includes executable lookup and command setup. Start includes OS
// process creation; Wait includes Git work, scheduling, and command I/O cleanup.
type Event struct {
	StartBeforeCreation  *time.Duration        `json:"start_before_process_creation_ns,omitempty"`
	ProcessCPU           *ProcessCPU           `json:"process_cpu,omitempty"`
	WaitAfterProcessExit *time.Duration        `json:"wait_after_process_exit_ns,omitempty"`
	ExecutableResolution string                `json:"executable_resolution,omitempty"`
	Prepare              time.Duration         `json:"prepare_ns"`
	Phase                string                `json:"phase"`
	Start                time.Duration         `json:"start_ns"`
	Wait                 time.Duration         `json:"wait_ns"`
	Remaining            time.Duration         `json:"remaining_ns"`
	HasDeadline          bool                  `json:"has_deadline"`
	Outcome              string                `json:"outcome"`
	ExitCode             int                   `json:"exit_code"`
	WindowsLaunch        *WindowsLaunchTiming  `json:"windows_launch,omitempty"`
	WindowsProcess       *WindowsProcessTiming `json:"windows_process,omitempty"`
	WindowsWait          *WindowsWaitTiming    `json:"windows_wait,omitempty"`
	WindowsJob           *WindowsJobAccounting `json:"windows_job,omitempty"`
}

// WindowsLaunchTiming separates application-side setup from the CreateProcess
// call. Streams is part of BeforeCreate. Windows may perform other work inside
// CreateProcess, including policy and image checks. A nil duration means the
// call was never reached. A measured zero is valid at the clock resolution.
type WindowsLaunchTiming struct {
	Streams       time.Duration  `json:"streams_ns"`
	BeforeCreate  time.Duration  `json:"before_create_ns"`
	CreateProcess *time.Duration `json:"create_process_ns,omitempty"`
}

// WindowsProcessTiming identifies the immediate process for diagnostic correlation.
// Elapsed includes time waiting for CPU or I/O. AfterExit includes output draining.
type WindowsProcessTiming struct {
	PID               int           `json:"pid"`
	CreatedUnixMillis int64         `json:"created_unix_ms"`
	Elapsed           time.Duration `json:"elapsed_ns"`
	CPU               time.Duration `json:"cpu_ns"`
	AfterExit         time.Duration `json:"after_exit_ns"`
}

// WindowsWaitTiming separates the root exit, output drain, and job cleanup.
// JobCleanup measures the final join. Job accounting and handle closure may
// already have run in the cancellation callback before that join.
type WindowsWaitTiming struct {
	ExitObservedAfter  *time.Duration `json:"exit_observed_after_ns,omitempty"`
	OutputDrain        time.Duration  `json:"output_drain_ns"`
	JobCleanup         time.Duration  `json:"job_cleanup_ns"`
	JobAccounting      time.Duration  `json:"job_accounting_ns"`
	JobHandleClose     time.Duration  `json:"job_handle_close_ns"`
	DeadlineToJobClose *time.Duration `json:"deadline_to_job_close_ns,omitempty"`
}

// WindowsJobAccounting measures Git and all of its descendants at job close.
// Read counters include every process that ever belonged to the job, so a
// deadline with no reads separates a stalled launch from slow repository access.
// Processes lists at most MaxWindowsJobProcesses members that were still
// present when the job closed; it is empty after an ordinary exit.
type WindowsJobAccounting struct {
	CPU             time.Duration       `json:"cpu_ns"`
	TotalProcesses  uint32              `json:"total_processes"`
	ActiveProcesses uint32              `json:"active_processes"`
	ReadOperations  uint64              `json:"read_operations"`
	ReadBytes       uint64              `json:"read_bytes"`
	Processes       []WindowsJobProcess `json:"processes,omitempty"`
}

// MaxWindowsJobProcesses bounds the per-process snapshot taken at job close.
const MaxWindowsJobProcesses = 8

// WindowsJobProcess describes one live job member without its image, command
// line or identity. CreatedAfterRoot is relative to the Git process WebMux
// created, so a late child shows how long the launcher took to start it.
type WindowsJobProcess struct {
	Root             bool          `json:"root"`
	CreatedAfterRoot time.Duration `json:"created_after_root_ns"`
	CPU              time.Duration `json:"cpu_ns"`
	ReadOperations   uint64        `json:"read_operations"`
	ReadBytes        uint64        `json:"read_bytes"`
}

// ProcessCPU reports operating-system accounting for the reaped command.
type ProcessCPU struct {
	User   time.Duration `json:"user_ns"`
	System time.Duration `json:"system_ns"`
}

type traceKey struct{}

// WithTrace scopes a synchronous observer to an explicit qualification context.
// The observer must be concurrency safe and must not block command execution.
func WithTrace(ctx context.Context, observe func(Event)) context.Context {
	return context.WithValue(ctx, traceKey{}, observe)
}

// WithAdditionalTrace retains an existing qualification observer as well as
// the additional observer. The adapter does not change command setup or deadlines.
// Like WithTrace, observers must be concurrency safe and must not block.
func WithAdditionalTrace(ctx context.Context, observe func(Event)) context.Context {
	if observe == nil {
		return ctx
	}
	previous, _ := ctx.Value(traceKey{}).(func(Event))
	return WithTrace(ctx, func(event Event) {
		if previous != nil {
			previous(event)
		}
		observe(event)
	})
}

// Run executes and reaps the command, with timing only when explicitly requested.
// Phase must be a fixed label selected by the caller, never repository data.
// Capture preparedAt immediately before exec.CommandContext, which may look up
// the Git executable synchronously before process creation starts.
func Run(ctx context.Context, phase string, preparedAt time.Time, command *exec.Cmd, preparation ...Preparation) error {
	return Start(ctx, phase, preparedAt, command, preparation...)()
}

// Start launches a command on the caller's thread. The returned function must
// be called once to collect its result and publish its observation on the waiting thread.
// Wait includes time spent running another command before joining this one.
func Start(ctx context.Context, phase string, preparedAt time.Time, command *exec.Cmd, preparation ...Preparation) func() error {
	observe, _ := ctx.Value(traceKey{}).(func(Event))
	ownedGit := len(preparation) != 0 && preparation[0].git
	if observe == nil {
		wait, err := startCommand(ctx, command, ownedGit, nil)
		return func() error {
			if err != nil {
				return err
			}
			return wait()
		}
	}
	event := Event{Phase: phase, Prepare: time.Since(preparedAt), ExitCode: -1}
	if len(preparation) != 0 {
		event.ExecutableResolution = preparation[0].resolution
	}
	if deadline, ok := ctx.Deadline(); ok {
		event.HasDeadline = true
		event.Remaining = deadline.Sub(preparedAt)
	}
	started := time.Now()
	wait, err := startCommand(ctx, command, ownedGit, &event)
	startReturned := time.Now()
	event.Start = startReturned.Sub(started)
	waiting := startReturned
	return func() error {
		if err == nil {
			err = wait()
			finished := time.Now()
			event.Wait = finished.Sub(waiting)
			event.WindowsProcess = windowsProcessTiming(command.ProcessState, finished)
			if state := command.ProcessState; state != nil {
				event.ProcessCPU = &ProcessCPU{User: state.UserTime(), System: state.SystemTime()}
				event.StartBeforeCreation, event.WaitAfterProcessExit = observedProcessTimings(state, started, startReturned, finished)
			}
		}
		if command.ProcessState != nil {
			event.ExitCode = command.ProcessState.ExitCode()
		}
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			event.Outcome = "deadline"
		case errors.Is(ctx.Err(), context.Canceled):
			event.Outcome = "canceled"
		case err == nil:
			event.Outcome = "ok"
		case command.Process == nil:
			event.Outcome = "start-error"
		default:
			event.Outcome = "command-error"
		}
		observe(event)
		return err
	}
}
