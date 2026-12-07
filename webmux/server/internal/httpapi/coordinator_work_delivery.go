package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/auth"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func (s *Server) workOwnerAuthorized(owner string) bool {
	c, err := auth.LoadConfig(s.store)
	if err != nil {
		return false
	}
	if c.Auth.Mode == "none" {
		return owner == "anonymous"
	}
	for _, u := range c.Auth.Users {
		if u.Username == owner {
			return true
		}
	}
	return false
}

// Admission already records the choice. This worker needs no model call and
// always reuses the assignment/fence's native request identity. The native task
// ledger reconciles receipts without replaying uncertain input after restart.
func (s *Server) maintainWorkDeliveries(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	rows, err := s.sessionCoord.service.PendingWorkDeliveries(node)
	if err != nil || len(rows) == 0 {
		return
	}
	for scanned := 0; scanned < min(4, len(rows)) && ctx.Err() == nil; scanned++ {
		index := s.sessionCoord.workDeliveryCursor % len(rows)
		s.sessionCoord.workDeliveryCursor = (index + 1) % len(rows)
		a := rows[index]
		if !s.workOwnerAuthorized(a.Owner) {
			continue
		}
		engine, err := s.evaluatorFor(a.Owner)
		if err != nil {
			continue
		}
		text := a.DeliveryInput
		if text == "" {
			text, err = workDeliveryText(a)
			if err != nil {
				continue
			}
		}
		text = "WebMux independent evaluator: " + text
		target := fmt.Sprintf("work:%s:%d", a.ID, a.Fence)
		if engine.RecordWorkNotification(target, text, "", "intent") != nil {
			continue
		}
		s.operation.effects.RLock()
		scoped, stop, modeErr := s.coordinatorContext(ctx)
		if modeErr != nil {
			s.operation.effects.RUnlock()
			return
		}
		current := func() error {
			if !s.workOwnerAuthorized(a.Owner) {
				return errors.New("work owner revoked")
			}
			return nil
		}
		receipt, sendErr := s.deliverWorkAssignment(scoped, a, current)
		stop()
		s.operation.effects.RUnlock()
		outcome := "acknowledged"
		if sendErr != nil {
			outcome = "uncertain"
			var refused *evaluator.SteeringRefused
			if errors.As(sendErr, &refused) {
				outcome = "deferred"
			}
		}
		_ = engine.RecordWorkNotification(target, text, receipt, outcome)
	}
}
