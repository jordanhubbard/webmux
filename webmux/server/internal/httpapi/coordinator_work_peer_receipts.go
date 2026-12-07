package httpapi

import (
	"context"
	"encoding/json"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
)

// Status readback never depends on model tokens or an active original goal.
// A retained selection may continue admission with fresh original-parent proof;
// this worker never chooses a destination, resumes a goal or starts execution.
func (s *Server) maintainPeerWorkReceipts(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	rows, err := s.sessionCoord.service.PendingPeerWork(node)
	if err != nil || len(rows) == 0 {
		return
	}
	for scanned := 0; scanned < min(4, len(rows)) && ctx.Err() == nil; scanned++ {
		i := s.sessionCoord.workPeerCursor % len(rows)
		s.sessionCoord.workPeerCursor = (i + 1) % len(rows)
		a := rows[i]
		if a.PeerExecution.Transport == "history-changed" || !s.workOwnerAuthorized(a.Owner) {
			continue
		}
		s.reconcilePeerWorkReceipt(ctx, a)
	}
}

func (s *Server) reconcilePeerWorkReceipt(parent context.Context, a plane.WorkAssignment) {
	if a.PeerExecution == nil {
		return
	}
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	ctx, stop, err := s.coordinatorContext(parent)
	if err != nil || !s.workOwnerAuthorized(a.Owner) {
		if stop != nil {
			stop()
		}
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	updated, progressErr := s.progressPeerWork(ctx, a, nil)
	if updated.PeerExecution == nil {
		if updated.State == "proposed" && len(updated.ClosedPeerWork) > 0 {
			closure := updated.ClosedPeerWork[len(updated.ClosedPeerWork)-1]
			raw, _ := json.Marshal(closure.Receipt)
			if engine, e := s.evaluatorFor(a.Owner); e == nil {
				_ = engine.RecordWorkNotification("work:peer-closed:"+a.ID+":"+closure.Receipt.Hash, "The destination durably excluded the previous envelope from admission. Requeue this same independent unit for a fresh selection; this is not execution, native stop or source acceptance.", string(raw), "acknowledged")
				_ = engine.WakeWork()
			}
		}
		return
	}
	// Audit only changes, with no worker-authored result in steering input.
	// Ordinary source result access/validation handles the reported bytes.
	view := struct {
		Reason             string `json:"reason,omitempty"`
		State              string `json:"state"`
		Transport          string `json:"transport"`
		Destination        string `json:"destination_assignment_id"`
		NativeStopped      bool   `json:"destination_stop_confirmed"`
		ExecutionAdmission bool   `json:"execution_admission"`
	}{"", updated.State, updated.PeerExecution.Transport, updated.PeerExecution.Envelope.DestinationID(), updated.StopEvidence != "", false}
	if progressErr != nil {
		view.Reason = progressErr.Error()
	}
	raw, _ := json.Marshal(view)
	engine, err := s.evaluatorFor(a.Owner)
	if err != nil {
		return
	}
	outcome := "deferred"
	if updated.PeerExecution.Transport == "current" {
		outcome = "acknowledged"
	} else if updated.PeerExecution.Transport == "uncertain" {
		outcome = "uncertain"
	}
	target := "work:peer:" + a.ID + ":" + updated.State + ":" + updated.PeerExecution.Transport
	_ = engine.RecordWorkNotification(target, "Reconcile the retained peer selection, admission and receipt. Fresh source guards decide any admission; this step sends no native steering input.", string(raw), outcome)
}
