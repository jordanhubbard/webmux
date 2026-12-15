package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

type coordinationAdmissionCorrelationKey struct{}

// Preserve the original broker-serialized admission. Timing is diagnostic only:
// no logging or observer callback runs while the broker/authority locks are held.
func (s *Server) withCoordinationAdmission(ctx context.Context, request int64, node string, admit func([]plane.MemberInput) error, trace ...string) error {
	logger := s.logger
	// The opaque external nonce correlates native-client diagnostics. It carries
	// no authority or owner data and must remain bounded even for internal callers.
	if correlation, ok := ctx.Value(coordinationAdmissionCorrelationKey{}).(string); ok && coordinationclient.ValidRequestTrace(correlation) {
		logger = logger.With("trace", correlation)
	}
	traced := logger.Enabled(ctx, slog.LevelDebug)
	var snapshot, projected, completed time.Time
	apply := func(all []session.Session) error {
		if traced {
			snapshot = time.Now()
		}
		inputs := s.coordinationInputs(node, all)
		if traced {
			projected = time.Now()
		}
		err := admit(inputs)
		if traced {
			completed = time.Now()
		}
		return err
	}
	if !traced {
		return s.sessions.WithCoordinationSnapshot(apply)
	}
	started := time.Now()
	timing, err := s.sessions.WithCoordinationSnapshotTiming(apply)
	if errors.Is(err, plane.ErrLedgerWriterBusy) {
		// The scoped view will wait outside the broker and try a new snapshot.
		return err
	}
	// The authority interval includes its locks and DB transaction.
	var broker, projection, authority, release time.Duration
	if !snapshot.IsZero() {
		broker = snapshot.Sub(started)
		projection = projected.Sub(snapshot)
		authority = completed.Sub(projected)
		release = time.Since(completed)
	}
	// Retain the scoped request's original wait-report schema after release.
	// The caller supplies only its already validated diagnostic nonce.
	if len(trace) > 0 && !snapshot.IsZero() {
		s.logger.DebugContext(ctx, "coordination admission waits", "trace", trace[0],
			"snapshot_wait_ns", broker.Nanoseconds(), "inputs_ns", projection.Nanoseconds(),
			"ledger_ns", authority.Nanoseconds())
	}
	logger.DebugContext(ctx, "coordination admission timing", "request", request,
		"snapshot_acquired", !snapshot.IsZero(), "broker_snapshot_ns", broker.Nanoseconds(),
		"broker_lock_wait_ns", timing.LockWait.Nanoseconds(), "broker_clone_ns", timing.Clone.Nanoseconds(),
		"input_projection_ns", projection.Nanoseconds(), "authority_ns", authority.Nanoseconds(),
		"release_ns", release.Nanoseconds(), "total_ns", time.Since(started).Nanoseconds(),
		"canceled", ctx.Err() != nil)
	return err
}
