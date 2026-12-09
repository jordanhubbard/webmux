package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func (s *Server) incomingPeerWorkGrant(a plane.WorkAssignment) (serverGrant, bool) {
	if a.PeerOrigin == nil || !a.PeerOrigin.Valid() || a.PeerExecution != nil || !s.workOwnerAuthorized(a.Owner) {
		return serverGrant{}, false
	}
	node, err := s.coordinationNode()
	if err != nil {
		return serverGrant{}, false
	}
	d, err := s.serverDirectory()
	if err != nil {
		return serverGrant{}, false
	}
	for _, g := range d.Grants {
		if serverGrantKind(g) == "server" && activeServerGrant(g, time.Now()) && g.Owner == a.Owner && g.Coordination && g.CoordinationWork && a.PeerOrigin.Authorized(node, plane.SenderScope{Node: g.SourceNode, Owner: g.SourceOwner, ReceiverOwner: g.Owner}) && validSavedCredential(serverCredential(g.TokenEnv, g.Credential)) {
			return g, true
		}
	}
	return serverGrant{}, false
}

func (s *Server) maintainPeerWorkDeliveries(parent context.Context) {
	if !s.coordinatorEnabled() {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	node, err := s.coordinationNode()
	if err != nil {
		return
	}
	rows, err := s.sessionCoord.service.PendingPeerWorkDeliveries(node)
	if err != nil || len(rows) == 0 {
		return
	}
	for scanned := 0; scanned < min(4, len(rows)) && ctx.Err() == nil; scanned++ {
		i := s.sessionCoord.workPeerDeliveryCursor % len(rows)
		s.sessionCoord.workPeerDeliveryCursor = (i + 1) % len(rows)
		a := rows[i]
		if _, ok := s.incomingPeerWorkGrant(a); !ok {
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
			text = "WebMux independent evaluator: " + text
		}
		target := fmt.Sprintf("work:incoming:%s:%d", a.ID, a.Fence)
		if engine.RecordWorkNotification(target, text, "", "intent") != nil {
			continue
		}
		s.operation.effects.RLock()
		scoped, stop, modeErr := s.coordinatorContext(ctx)
		if modeErr != nil {
			s.operation.effects.RUnlock()
			return
		}
		receipt, sendErr := s.deliverIncomingPeerWork(scoped, a)
		stop()
		s.operation.effects.RUnlock()
		outcome := "acknowledged"
		if sendErr != nil {
			outcome = "uncertain"
			if receipt != "" {
				receipt += "; "
			}
			receipt += sendErr.Error()
			var refused *evaluator.SteeringRefused
			if errors.As(sendErr, &refused) {
				outcome = "deferred"
			}
		}
		_ = engine.RecordWorkNotification(target, text, receipt, outcome)
	}
}

// This purpose-bound path deliberately does not call generic task steering:
// the project authority remains the remote source. Only one admitted worker's
// exact native goal/turn receives the retained, server-authored work notice.
func (s *Server) deliverIncomingPeerWork(ctx context.Context, a plane.WorkAssignment) (string, error) {
	grant, ok := s.incomingPeerWorkGrant(a)
	if !ok || a.Native == nil || a.Worker == nil {
		return "", evaluatorRefused("The incoming assignment grant or native binding is unavailable; no input sent.")
	}
	scope := plane.SenderScope{Node: grant.SourceNode, Owner: grant.SourceOwner, ReceiverOwner: grant.Owner}
	current := func() error {
		g, ok := s.incomingPeerWorkGrant(a)
		if !ok || g != grant || ctx.Err() != nil || !s.coordinatorEnabled() {
			return plane.ErrUnauthorized
		}
		return nil
	}
	row, d, err := s.sessionCoord.service.PeerWorkDelivery(a.Authority, a.Owner, a.ID, scope)
	if err != nil {
		return "", evaluatorRefused("Incoming assignment history is unavailable; capacity remains reserved.")
	}
	a = row
	if d != nil {
		switch d.Dispatch.State {
		case "acknowledged":
			return "retained native acknowledgement; no resend", nil
		case "refused":
			return "", evaluatorRefused("A definite native refusal was retained; no resend.")
		case "uncertain":
			return s.reconcilePeerWorkDelivery(ctx, a, scope, *d, current)
		}
	}
	proof, native, err := s.workSourceProof(ctx, a.Owner, *a.Worker, a.WorkerInvocation, a.Native.Session)
	if err != nil || native.task.Turn == "" || !native.canMessage || !native.task.canSteerWork() {
		return "", evaluatorRefused("The exact admitted native worker is not currently steerable; capacity remains reserved.")
	}
	text := a.DeliveryInput
	if text == "" {
		text, err = workDeliveryText(a)
		if err != nil {
			return "", err
		}
		text = "WebMux independent evaluator: " + text
	}
	var prepared plane.PeerWorkDelivery
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), a.Authority, func(inputs []plane.MemberInput) error {
		if current() != nil || native.assert() != nil || time.Now().After(proof.ExpiresAt) {
			return plane.ErrUnauthorized
		}
		var e error
		prepared, e = s.sessionCoord.service.PreparePeerWorkDelivery(a.Authority, a.Owner, a.ID, scope, inputs, proof, native.input, native.task.Turn, text)
		return e
	})
	if err != nil {
		return "", evaluatorRefused("Incoming worker, input context, source authority or grant changed before preparation.")
	}
	allowed := false
	err = s.withCoordinationAdmission(ctx, time.Now().UnixNano(), a.Authority, func(inputs []plane.MemberInput) error {
		if current() != nil || native.assert() != nil {
			return plane.ErrUnauthorized
		}
		var e error
		allowed, e = s.sessionCoord.service.BeginPeerWorkDelivery(a.Authority, a.Owner, a.ID, scope, inputs, proof, native.input, prepared.Dispatch.ID, native.task.Turn)
		return e
	})
	if err != nil {
		return "", evaluatorRefused("The unique native delivery claim was refused.")
	}
	if !allowed {
		return "", errors.New("Incoming native delivery was already attempted; only receipt readback is permitted")
	}
	permit := func() error {
		if current() != nil || native.assert() != nil {
			return plane.ErrUnauthorized
		}
		return s.withCoordinationAdmission(ctx, time.Now().UnixNano(), a.Authority, func(inputs []plane.MemberInput) error {
			if current() != nil || native.assert() != nil {
				return plane.ErrUnauthorized
			}
			return s.sessionCoord.service.CheckPeerWorkDelivery(a.Authority, a.Owner, a.ID, scope, inputs, proof, native.input, prepared.Dispatch.ID, native.task.Turn)
		})
	}
	receipt, sendErr := native.task.Steer(ctx, prepared.Dispatch.ID, text, permit)
	detail := fmt.Sprintf("assignment=%s dispatch=%s native_turn=%s; %s", a.ID, prepared.Dispatch.ID, prepared.Dispatch.NativeTurn, nativeTaskJSON(receipt))
	state := ""
	if sendErr == nil && receipt.Outcome == "acknowledged" && receipt.Turn == prepared.Dispatch.NativeTurn && receipt.ClientID == prepared.Dispatch.ID && receipt.Digest == prepared.Dispatch.InputDigest {
		state = "acknowledged"
	}
	if errors.Is(sendErr, errCodexNotDispatched) || receipt.Outcome == "native_rejected" {
		state = "refused"
	}
	if state != "" {
		if err = s.sessionCoord.service.RecordPeerWorkDeliveryReceipt(a.Authority, a.Owner, a.ID, scope, native.input, prepared.Dispatch.ID, state, evaluatorDigest(nativeTaskJSON(receipt))); err != nil {
			return detail, errors.New("Native evidence could not be retained; no input will be replayed")
		}
		if state == "acknowledged" {
			return detail, nil
		}
		return detail, evaluatorRefused("The native exact-turn precondition refused input; original job retained.")
	}
	return detail, errors.New("Incoming native acknowledgement is uncertain; readback will recover it without resend")
}

func (s *Server) reconcilePeerWorkDelivery(ctx context.Context, a plane.WorkAssignment, scope plane.SenderScope, d plane.PeerWorkDelivery, current func() error) (string, error) {
	native, err := s.nativeSourceForRuntime(ctx, a.Owner, d.Native.Runtime, d.Native.Session, true)
	if err != nil || native.task.Instance != d.Native.Instance || native.input.Ref != d.Dispatch.Target {
		return "", errors.New("The original native receipt channel is unavailable; no resend")
	}
	cursor := d.Cursor
	for page := 0; page < 4; page++ {
		if current() != nil || native.assert() != nil {
			return "", evaluatorRefused("Incoming receipt access was revoked; no resend.")
		}
		evidence, err := native.task.Readback(ctx, d.Dispatch, cursor)
		if err != nil {
			_ = s.sessionCoord.service.AdvancePeerWorkDeliveryReadback(a.Authority, a.Owner, a.ID, scope, d.Dispatch.ID, cursor, "")
			return "", errors.New("Native receipt page unavailable; uncertainty retained without resend")
		}
		r := evidence.Receipt
		if r.Outcome == "acknowledged" && r.Turn == d.Dispatch.NativeTurn && r.ClientID == d.Dispatch.ID && r.Digest == d.Dispatch.InputDigest && evidence.MessageID != "" {
			if current() != nil || native.assert() != nil {
				return "", evaluatorRefused("Incoming receipt access changed; no resend.")
			}
			err = s.sessionCoord.service.RecordPeerWorkDeliveryReceipt(a.Authority, a.Owner, a.ID, scope, native.input, d.Dispatch.ID, "acknowledged", evaluatorDigest(nativeTaskJSON(evidence)))
			if err != nil {
				return "", err
			}
			return "native acknowledgement recovered without resend", nil
		}
		next := ""
		if evidence.Next != nil {
			next = *evidence.Next
		}
		if err = s.sessionCoord.service.AdvancePeerWorkDeliveryReadback(a.Authority, a.Owner, a.ID, scope, d.Dispatch.ID, cursor, next); err != nil {
			return "", err
		}
		cursor = next
		if next == "" {
			break
		}
	}
	return "", errors.New("No exact native receipt yet; input remains uncertain and will not be resent")
}
