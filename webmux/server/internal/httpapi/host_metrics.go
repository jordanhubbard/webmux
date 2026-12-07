package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
)

// hardwareSampler keeps protocol fixtures independent of the test runner load.
// Production always uses the bounded kernel-backed hostmetrics.Sampler.
type hardwareSampler interface {
	Sample(context.Context, string) hostmetrics.Snapshot
	Latest() *hostmetrics.Snapshot
}

func (s *Server) getHostMetrics(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	defer stop()
	sample := s.hardware.Sample(ctx, s.store.Home)
	if ctx.Err() != nil || !s.coordinatorEnabled() {
		writeError(w, 409, "Coordinator telemetry collection was canceled")
		return
	}
	node, err := s.coordinationNode()
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"node_id": node, "hardware": sample, "fresh": sample.Fresh(time.Now())})
}

// Hardware collection is independent of provider health, and shares the major
// mode lifecycle. All views use the bounded cached sample rather than probing.
func (s *Server) startHardware() {
	if s.operation.hardwareCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.operation.hardwareCancel = cancel
	s.operation.hardwareDone = make(chan struct{})
	done := s.operation.hardwareDone
	go func() {
		defer close(done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if !s.coordinatorEnabled() {
				return
			}
			s.hardware.Sample(ctx, s.store.Home)
			timer.Reset(15 * time.Second)
		}
	}()
}
func (s *Server) hardwareObservation() *hostmetrics.Snapshot {
	if !s.coordinatorEnabled() {
		return nil
	}
	return s.hardware.Latest()
}
