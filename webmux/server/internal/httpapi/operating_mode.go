package httpapi

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/operatingmode"
)

type operationRuntime struct {
	hardwareCancel context.CancelFunc
	hardwareDone   chan struct{}
	closed         bool
	transition     sync.Mutex
	effects        sync.RWMutex
	epochMu        sync.Mutex
	epoch          context.Context
	cancelEpoch    context.CancelFunc
	cancel         context.CancelFunc
	done           chan struct{}
	started        bool
	revision       string
	mode           operatingmode.Mode
}

func (s *Server) coordinatorEnabled() bool {
	c, err := operatingmode.Load(s.store)
	return err == nil && c.Mode == operatingmode.Coordinator
}
func (s *Server) requireCoordinator(w http.ResponseWriter) bool {
	if !s.coordinatorEnabled() {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 409, map[string]any{"error": "Agent coordinator mode is disabled. Terminal services remain available.", "code": "coordinator_disabled", "mode": "terminal"})
		return false
	}
	return true
}
func (s *Server) coordinatorHandler(next authenticatedHandler) authenticatedHandler {
	return func(w http.ResponseWriter, r *http.Request, owner string) {
		if s.requireCoordinator(w) {
			next(w, r, owner)
		}
	}
}
func (s *Server) resetCoordinatorEpoch(enabled bool) {
	s.operation.epochMu.Lock()
	defer s.operation.epochMu.Unlock()
	if s.operation.cancelEpoch != nil {
		s.operation.cancelEpoch()
	}
	s.operation.epoch, s.operation.cancelEpoch = context.WithCancel(context.Background())
	if !enabled {
		s.operation.cancelEpoch()
	}
}
func (s *Server) coordinatorContext(parent context.Context) (context.Context, context.CancelFunc, error) {
	if !s.coordinatorEnabled() {
		return nil, nil, plane.ErrDisabled
	}
	s.operation.epochMu.Lock()
	epoch := s.operation.epoch
	s.operation.epochMu.Unlock()
	if epoch == nil || epoch.Err() != nil {
		return nil, nil, plane.ErrDisabled
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(epoch, cancel)
	return ctx, func() { stop(); cancel() }, nil
}

// stopCoordinatorWorkers cancels inference (including interactive questions) and
// joins only coordinator goroutines. Native coding jobs and terminals retain custody.
// Caller owns operation.transition; no effects lock may be held while joining.
func (s *Server) stopCoordinatorWorkers() {
	s.resetCoordinatorEpoch(false)
	if s.operation.hardwareCancel != nil {
		s.operation.hardwareCancel()
		<-s.operation.hardwareDone
		s.operation.hardwareCancel = nil
		s.operation.hardwareDone = nil
	}
	s.evaluatorMu.Lock()
	cancel, done := s.evaluatorCancel, s.evaluatorDone
	s.evaluatorMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	s.evaluatorMu.Lock()
	s.evaluatorCancel = nil
	s.evaluatorDone = nil
	s.evaluatorMu.Unlock()
	if s.sessionCoord.cancel != nil {
		s.sessionCoord.cancel()
		<-s.sessionCoord.done
		s.sessionCoord.cancel = nil
		s.sessionCoord.done = nil
	}
}
func (s *Server) startCoordinatorWorkers() {
	s.resetCoordinatorEpoch(true)
	s.startHardware()
	s.StartSessionCoordination()
	s.StartEvaluators()
}
func (s *Server) applyOperatingMode(mode operatingmode.Mode, expected *string) (operatingmode.Config, error) {
	s.operation.transition.Lock()
	defer s.operation.transition.Unlock()
	if s.operation.closed {
		return operatingmode.Config{}, plane.ErrClosed
	}
	current, err := operatingmode.Load(s.store)
	if err != nil {
		return current, err
	}
	if expected != nil && *expected != current.Revision {
		return current, operatingmode.ErrConflict
	}
	if mode != operatingmode.Terminal && mode != operatingmode.Coordinator {
		return current, errors.New("mode must be terminal or coordinator")
	}
	if mode == current.Mode {
		if mode == operatingmode.Terminal {
			return current, nil
		}
		node, e := s.coordinationNode()
		if e != nil {
			return current, e
		}
		enabled, e := s.sessionCoord.service.Enabled(node)
		if e != nil {
			return current, e
		}
		if enabled {
			return current, nil
		}
	}
	s.stopCoordinatorWorkers()
	s.operation.effects.Lock()
	defer s.operation.effects.Unlock()
	node, err := s.coordinationNode()
	if err != nil {
		return current, err
	}
	// The durable admission flag fences transactions already queued before the
	// mode file changes. Policy checks also deny stale capabilities in Terminal mode.
	if err = s.sessionCoord.service.SetEnabled(node, mode == operatingmode.Coordinator); err != nil {
		return current, err
	}
	next, err := operatingmode.Save(s.store, mode, expected)
	if err != nil {
		_ = s.sessionCoord.service.SetEnabled(node, false)
		return current, err
	}
	s.sessionCoord.peers.withdraw()
	s.withdrawCoordinationBindings()
	s.operation.mode, s.operation.revision = next.Mode, next.Revision
	if next.Mode == operatingmode.Coordinator {
		s.resetCoordinatorEpoch(true)
		if s.operation.started {
			s.startHardware()
			s.StartSessionCoordination()
			s.StartEvaluators()
		}
	}
	return next, nil
}
func (s *Server) registerOperatingMode(mux *router) {
	mux.Handle("GET /api/operation-mode", s.protected(false, s.getOperatingMode))
	mux.Handle("PUT /api/operation-mode", s.protected(false, s.putOperatingMode))
}
func (s *Server) getOperatingMode(w http.ResponseWriter, r *http.Request, owner string) {
	c, err := operatingmode.Load(s.store)
	if err != nil {
		writeError(w, 503, "Operating mode configuration is unavailable. Terminal services remain available.")
		return
	}
	status := "off"
	modelRequired := c.Mode == operatingmode.Coordinator
	if modelRequired {
		connection, e := s.loadEvaluatorConnection()
		if e != nil {
			status = "configuration_unavailable"
		} else if !connection.Configured() {
			status = "not_configured"
		} else {
			status = "configured"
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"contract": "webmux-operation-mode/v1", "mode": c.Mode, "revision": c.Revision, "terminal_services": true, "model_required": modelRequired, "model_connection": status})
}
func (s *Server) putOperatingMode(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	var input struct {
		Mode     operatingmode.Mode `json:"mode"`
		Revision *string            `json:"revision"`
	}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	if input.Mode != operatingmode.Terminal && input.Mode != operatingmode.Coordinator {
		writeError(w, 400, "mode must be terminal or coordinator")
		return
	}
	_, err := s.applyOperatingMode(input.Mode, input.Revision)
	if err != nil {
		if errors.Is(err, operatingmode.ErrConflict) {
			writeError(w, 409, err.Error())
		} else {
			writeError(w, 503, "Mode transition could not be completed. Terminal services remain available; inspect server configuration.")
		}
		return
	}
	s.getOperatingMode(w, r, owner)
}

// StartOperatingModes owns optional background services. In Terminal mode only
// this lightweight configuration watcher runs: no evaluator, peer-agent polling,
// native CLI hooks/provisioning, model calls or coordination database is opened.
func (s *Server) StartOperatingModes() {
	s.operation.transition.Lock()
	if s.operation.started || s.operation.closed {
		s.operation.transition.Unlock()
		return
	}
	s.operation.started = true
	ctx, cancel := context.WithCancel(context.Background())
	s.operation.cancel = cancel
	s.operation.done = make(chan struct{})
	done := s.operation.done
	s.operation.transition.Unlock()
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
			s.operation.transition.Lock()
			if ctx.Err() != nil {
				s.operation.transition.Unlock()
				return
			}
			c, err := operatingmode.Load(s.store)
			if err != nil {
				c = operatingmode.Config{Mode: operatingmode.Terminal, Revision: "invalid"}
			}
			if c.Revision != s.operation.revision {
				previous := s.operation.mode
				s.stopCoordinatorWorkers()
				s.operation.effects.Lock()
				if c.Mode == operatingmode.Coordinator {
					if node, e := s.coordinationNode(); e == nil {
						err = s.sessionCoord.service.SetEnabled(node, true)
					} else {
						err = e
					}
				} else if previous == operatingmode.Coordinator {
					if node, e := s.coordinationNode(); e == nil {
						_ = s.sessionCoord.service.SetEnabled(node, false)
					}
				}
				s.sessionCoord.peers.withdraw()
				s.withdrawCoordinationBindings()
				s.operation.mode, s.operation.revision = c.Mode, c.Revision
				if err != nil && c.Mode == operatingmode.Coordinator {
					// Retry transient startup failures on the next bounded tick.
					s.operation.revision = ""
				}
				if err == nil && c.Mode == operatingmode.Coordinator {
					s.startCoordinatorWorkers()
				}
				s.operation.effects.Unlock()
			}
			s.operation.transition.Unlock()
			timer.Reset(time.Second)
		}
	}()
}
func (s *Server) stopOperatingModes() {
	s.operation.transition.Lock()
	s.operation.closed = true
	cancel, done := s.operation.cancel, s.operation.done
	s.operation.transition.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	s.operation.transition.Lock()
	defer s.operation.transition.Unlock()
	s.stopCoordinatorWorkers()
}
