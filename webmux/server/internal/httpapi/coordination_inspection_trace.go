package httpapi

import (
	"context"
	"log/slog"
	"sync"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/gitobserve"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// Opt in only at debug level. This observer has no argv, repository paths,
// remotes, output, error text, capabilities or account identifiers to log.
func coordinationInspectionTrace(ctx context.Context, logger *slog.Logger, request int64) (context.Context, func()) {
	if !logger.Enabled(ctx, slog.LevelDebug) {
		return ctx, func() {}
	}
	// Keep log-handler I/O outside the original repository witness deadline.
	var mu sync.Mutex
	events := make([]gitobserve.Event, 0, 64)
	dropped := 0
	traced := gitobserve.WithAdditionalTrace(ctx, func(event gitobserve.Event) {
		mu.Lock()
		defer mu.Unlock()
		if len(events) < cap(events) {
			events = append(events, event)
		} else {
			dropped++
		}
	})
	flush := func() {
		mu.Lock()
		snapshot := append([]gitobserve.Event(nil), events...)
		overflow := dropped
		mu.Unlock()
		for _, event := range snapshot {
			fields := []any{"request", request,
				"phase", event.Phase, "executable_resolution", event.ExecutableResolution,
				"prepare_ns", event.Prepare.Nanoseconds(), "start_ns", event.Start.Nanoseconds(),
				"wait_ns", event.Wait.Nanoseconds(), "remaining_ns", event.Remaining.Nanoseconds(),
				"has_deadline", event.HasDeadline, "outcome", event.Outcome, "exit_code", event.ExitCode}
			if timing := event.WindowsProcess; timing != nil {
				fields = append(fields, slog.Group("windows_process",
					slog.Int64("elapsed_ns", timing.Elapsed.Nanoseconds()),
					slog.Int64("cpu_ns", timing.CPU.Nanoseconds()),
					slog.Int64("after_exit_ns", timing.AfterExit.Nanoseconds())))
			}
			if accounting := event.WindowsJob; accounting != nil {
				fields = append(fields, slog.Group("windows_job",
					slog.Int64("cpu_ns", accounting.CPU.Nanoseconds()),
					slog.Uint64("total_processes", uint64(accounting.TotalProcesses)),
					slog.Uint64("active_processes", uint64(accounting.ActiveProcesses))))
			}
			if timing := event.WindowsWait; timing != nil {
				wait := []any{slog.Int64("output_drain_ns", timing.OutputDrain.Nanoseconds()),
					slog.Int64("job_cleanup_ns", timing.JobCleanup.Nanoseconds()),
					slog.Int64("job_accounting_ns", timing.JobAccounting.Nanoseconds()),
					slog.Int64("job_handle_close_ns", timing.JobHandleClose.Nanoseconds())}
				if timing.ExitObservedAfter != nil {
					wait = append(wait, slog.Int64("exit_observed_after_ns", timing.ExitObservedAfter.Nanoseconds()))
				}
				if timing.DeadlineToJobClose != nil {
					wait = append(wait, slog.Int64("deadline_to_job_close_ns", timing.DeadlineToJobClose.Nanoseconds()))
				}
				fields = append(fields, slog.Group("windows_wait", wait...))
			}
			logger.DebugContext(ctx, "coordination repository witness", fields...)
		}
		if overflow != 0 {
			logger.DebugContext(ctx, "coordination repository witnesses truncated", "request", request, "dropped", overflow)
		}
	}
	return traced, flush
}

// Only bounded status fields are retained for correlation with the request log.
type coordinationCallerProjection struct {
	present, active, verified bool
	status                    string
}

func inspectCallerProjection(inputs []plane.MemberInput, caller plane.Ref) coordinationCallerProjection {
	for _, input := range inputs {
		if input.Ref == caller {
			return coordinationCallerProjection{present: true, active: input.Active, verified: input.Project != nil, status: input.ProjectStatus}
		}
	}
	return coordinationCallerProjection{status: "session-unavailable"}
}

// This is a post-inspection diagnostic snapshot, not an admission decision.
func (s *Server) traceCoordinationInspectionResult(ctx context.Context, request int64, caller plane.Ref, own []session.Session) {
	if !s.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	projection := inspectCallerProjection(s.coordinationInputs(caller.Node, own), caller)
	s.logger.DebugContext(ctx, "coordination repository inspection result", "request", request,
		"caller_present", projection.present, "caller_active", projection.active, "caller_verified", projection.verified,
		"project_status", projection.status, "inspection_canceled", ctx.Err() != nil)
}
