package httpapi

import (
	"context"
	"log/slog"
	"time"
)

// Mark only fixed resolver stages, without I/O inside the original deadlines or
// broker/authority critical sections. The caller defers flush before its child
// cancellation defer, so all native/network work and cancellation finish first.
// No tokens, node/account/project identities, requests, replies or errors enter
// this buffer. This is diagnostic evidence, never an admission decision.
func coordinationReservationTrace(ctx context.Context, logger *slog.Logger, request int64) (func(string), func()) {
	if !logger.Enabled(ctx, slog.LevelDebug) {
		return func(string) {}, func() {}
	}
	type stage struct {
		name    string
		elapsed time.Duration
	}
	started := time.Now()
	var stages [32]stage
	count, dropped := 0, 0
	mark := func(name string) {
		if count == len(stages) {
			dropped++
			return
		}
		stages[count] = stage{name: name, elapsed: time.Since(started)}
		count++
	}
	flush := func() {
		finished, canceled := time.Since(started), ctx.Err() != nil
		for _, event := range stages[:count] {
			logger.DebugContext(ctx, "coordination reservation resolution", "request", request,
				"phase", event.name, "elapsed_ns", event.elapsed.Nanoseconds())
		}
		logger.DebugContext(ctx, "coordination reservation resolution returned", "request", request,
			"elapsed_ns", finished.Nanoseconds(), "canceled", canceled, "dropped", dropped)
	}
	return mark, flush
}
