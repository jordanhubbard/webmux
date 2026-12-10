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
			if event.ProcessCPU != nil {
				fields = append(fields, "process_cpu_user_ns", event.ProcessCPU.User.Nanoseconds(),
					"process_cpu_system_ns", event.ProcessCPU.System.Nanoseconds())
			}
			if event.StartBeforeCreation != nil {
				fields = append(fields, "start_before_process_creation_ns", event.StartBeforeCreation.Nanoseconds())
			}
			if event.WaitAfterProcessExit != nil {
				fields = append(fields, "wait_after_process_exit_ns", event.WaitAfterProcessExit.Nanoseconds())
			}
			logger.DebugContext(ctx, "coordination repository witness", fields...)
		}
		if overflow != 0 {
			logger.DebugContext(ctx, "coordination repository witnesses truncated", "request", request, "dropped", overflow)
		}
	}
	return traced, flush
}

// This is a post-inspection diagnostic snapshot, not an admission decision.
func (s *Server) traceCoordinationInspectionResult(ctx context.Context, request int64, caller plane.Ref, own []session.Session) {
	if !s.logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	present, active, verified, status := false, false, false, "session-unavailable"
	for _, input := range s.coordinationInputs(caller.Node, own) {
		if input.Ref == caller {
			present, active, verified, status = true, input.Active, input.Project != nil, input.ProjectStatus
			break
		}
	}
	s.logger.DebugContext(ctx, "coordination repository inspection result", "request", request,
		"caller_present", present, "caller_active", active, "caller_verified", verified,
		"project_status", status, "inspection_canceled", ctx.Err() != nil)
}
