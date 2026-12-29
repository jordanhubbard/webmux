package coordination

import (
	"time"

	bolt "go.etcd.io/bbolt"
)

// PeerWorkSelection is the source outbox. Route and envelope become immutable
// before any network effect. A timeout or missing peer never selects a new host.
// The destination alone reserves hardware and grants its worker start-once.
type PeerWorkSelection struct {
	OfferExpires       time.Time        `json:"selected_offer_expires_at,omitempty"`
	CancelRequested    bool             `json:"cancellation_requested,omitempty"`
	CancellationReason string           `json:"cancellation_reason,omitempty"`
	Route              RemoteRoute      `json:"route"`
	Envelope           PeerWorkEnvelope `json:"envelope"`
	Attempted          bool             `json:"attempted"`
	Transport          string           `json:"transport"`
	Receipt            *PeerWorkReceipt `json:"receipt,omitempty"`
}

func outgoingWork(a WorkAssignment, node, owner string) bool {
	p := a.PeerExecution
	if p == nil || !validPeerWorkClosures(a) || a.PeerOrigin != nil || !p.Route.Valid() || !p.Envelope.Valid() {
		return false
	}
	e, route := p.Envelope, p.Route
	return a.Owner == owner && a.Authority == node && a.ID == e.Assignment && a.Project == e.Project && a.Spec == e.Spec && e.SourceNode == node && e.SourceOwner == owner && route.Node == e.Worker.Node && route.Owner == e.Worker.Owner && route.Project == e.Project && route.Epoch == e.DestinationEpoch && a.Worker != nil && *a.Worker == e.Worker && a.OfferRevision == e.OfferRevision && a.Fence == 1 && a.Native == nil && a.Worktree == "" && a.SourceWorktree != ""
}

// PreparePeerWork checks the original local native parent and a freshly
// authenticated peer offer. It commits the selected identity, input and route
// together; it does not contact a peer, admit execution or reserve source CPU.
func (s *Service) PreparePeerWork(node, owner, id string, route RemoteRoute, offer PeerWorkOffer, native NativeTaskInput, context WorkerContext) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || !route.Valid() || route.Node == node || !validRef(offer.Worker) || offer.Worker.Node != route.Node || offer.Worker.Owner != route.Owner || offer.Project != route.Project || offer.Revision == 0 || !validHex(offer.Context, 32) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, found, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
		if err != nil {
			return err
		}
		if !found || a.Owner != owner {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, a.Project); err != nil {
			return err
		}
		if err = s.peerWorkSourceParent(tx, node, owner, a, native, context, now); err != nil {
			return err
		}
		if route.Project != a.Project || offer.Context != a.Spec.ContextDigest {
			return ErrAssignmentConflict
		}
		epoch := string(bucket(tx, "meta").Get([]byte("history_epoch")))
		e := PeerWorkEnvelope{Contract: PeerWorkContract, SourceNode: node, SourceOwner: owner, SourceEpoch: epoch, Assignment: a.ID, DestinationEpoch: route.Epoch, Worker: offer.Worker, OfferRevision: offer.Revision, Project: a.Project, Spec: a.Spec}
		if !e.Valid() {
			return ErrAssignmentConflict
		}
		if a.PeerExecution != nil {
			if !outgoingWork(a, node, owner) || a.PeerExecution.Route != route || a.PeerExecution.Envelope != e {
				return ErrAssignmentConflict
			}
			out = a // Expired discovery never erases this retained selection.
			return nil
		}
		if a.PeerOrigin != nil || a.State != "proposed" || a.Fence != 0 || a.Worker != nil || !now.Before(offer.Expires) || offer.Expires.After(now.Add(120*time.Second)) {
			return ErrAssignmentConflict
		}
		if !validPeerWorkClosures(a) || PeerWorkSelectionClosed(a, route, offer) {
			return ErrAssignmentConflict
		}
		if len(a.ClosedPeerWork) >= peerWorkClosureLimit {
			return ErrTaskLimit
		}
		if err = enablePeerWorkRecovery(tx); err != nil {
			return err
		}
		a.PeerExecution = &PeerWorkSelection{Route: route, Envelope: e, Transport: "pending", OfferExpires: offer.Expires}
		a.Worker, a.OfferRevision, a.Fence = &e.Worker, offer.Revision, 1
		a.State, a.Updated = "peer-pending", now
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		out = a
		return nil
	})
	return out, err
}

func (s *Service) peerWorkSourceParent(tx *bolt.Tx, node, owner string, a WorkAssignment, native NativeTaskInput, context WorkerContext, now time.Time) error {
	parent, found, err := get[CoordinatorTask](bucket(tx, "tasks"), a.Spec.Parent)
	if err != nil {
		return err
	}
	if !found || parent.Handoff != nil || !nativeTaskSubject(native, parent.Spec, owner, node, a.Project) || parent.Custodian != parent.Spec.Original || a.ParentScope != parent.Spec.Scope || a.ParentRuntime != native.Runtime || a.ParentNativeSession != native.NativeSession || a.ParentNativeRevision != native.NativeRevision || !freshWorkContext(context, now) || !context.Local || context.ExecutionHost != node || context.Ref != native.Ref || context.Project != a.Project || context.Worktree != a.SourceWorktree || native.Project.Worktree != a.SourceWorktree || context.ContextDigest != a.Spec.ContextDigest {
		return ErrAssignmentConflict
	}
	if err := checkTaskAuthority(tx, node, owner, a.Project); err != nil {
		return err
	}
	return s.admit(owner, native.Project, "work-admit")
}

// BeginPeerWorkAdmission repeats fresh original-parent proof before any first or
// reconciled admission attempt. Status reads never need an active parent.
func (s *Service) BeginPeerWorkAdmission(node, owner, id string, route RemoteRoute, expected string, native NativeTaskInput, context WorkerContext) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || !route.Valid() || !validHex(expected, 32) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, err := sourcePeerAssignment(tx, node, owner, id, route, expected)
		if err != nil {
			return err
		}
		if err = s.peerWorkSourceParent(tx, node, owner, a, native, context, now); err != nil {
			return err
		}
		if a.State != "peer-pending" || a.PeerExecution.CancelRequested || a.PeerExecution.Receipt == nil || a.PeerExecution.Receipt.State != "absent" || a.PeerExecution.Transport == "history-changed" {
			return ErrAssignmentConflict
		}
		a.PeerExecution.Attempted = true
		a.PeerExecution.Transport = "attempting"
		a.PeerExecution.Receipt = nil // Another attempt requires a new absent readback.
		a.Updated = now
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		out = a
		return nil
	})
	return out, err
}

func sourcePeerAssignment(tx *bolt.Tx, node, owner, id string, route RemoteRoute, expected string) (WorkAssignment, error) {
	a, found, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
	if err != nil {
		return a, err
	}
	if !found || a.Owner != owner {
		return WorkAssignment{}, ErrUnauthorized
	}
	if !outgoingWork(a, node, owner) || a.PeerExecution.Envelope.Hash() != expected || a.PeerExecution.Route != route || a.PeerExecution.Envelope.SourceEpoch != string(bucket(tx, "meta").Get([]byte("history_epoch"))) {
		return WorkAssignment{}, ErrAssignmentConflict
	}
	return a, nil
}

// MarkPeerWorkTransport retains inconclusive replies without changing execution.
// It never clears a route, releases a workspace or changes an execution state.
func (s *Service) MarkPeerWorkTransport(node, owner, id string, route RemoteRoute, expected, state string) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || !route.Valid() || !validHex(expected, 32) || state != "uncertain" && state != "authorization-unavailable" {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, err := sourcePeerAssignment(tx, node, owner, id, route, expected)
		if err != nil {
			return err
		}

		if a.State == "completed" || a.State == "failed" || a.PeerExecution.Transport == "history-changed" {
			out = a
			return nil
		}
		a.PeerExecution.Transport, a.Updated = state, now
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		out = a
		return nil
	})
	return out, err
}

func peerWorkProgress(state string) int {
	switch state {
	case "absent":
		return 0
	case "admitted":
		return 1
	case "acknowledged":
		return 2
	case "start-claimed":
		return 3
	case "reported":
		return 4
	case "completed", "failed":
		return 5
	}
	return -1
}

// RecordPeerWorkReply consumes only a receipt authenticated with this exact
// retained peer identity/TLS pin. Late lower-progress responses are historical;
// changed result bytes or contradictory final outcomes cannot replace evidence.
// A destination history reset permanently prevents new admission on this route.
func (s *Service) RecordPeerWorkReply(node, owner, id string, route RemoteRoute, reply PeerWorkReceipt) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || !route.Valid() {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, err := sourcePeerAssignment(tx, node, owner, id, route, reply.Hash)
		if err != nil {
			return err
		}
		p := a.PeerExecution
		if !reply.Valid(p.Envelope) {
			return ErrAssignmentConflict
		}
		if reply.State == "cancelled" {
			if a.State != "peer-pending" || p.Transport == "history-changed" || p.Receipt != nil && p.Receipt.State == "history-changed" || len(a.ClosedPeerWork) >= peerWorkClosureLimit {
				return ErrAssignmentConflict
			}
			a.ClosedPeerWork = append(a.ClosedPeerWork, PeerWorkClosure{Route: p.Route, Worker: p.Envelope.Worker, OfferRevision: p.Envelope.OfferRevision, SourceEpoch: p.Envelope.SourceEpoch, Receipt: reply, ClosedAt: now})
			a.PeerExecution = nil
			a.Worker = nil
			a.OfferRevision = 0
			a.Fence = 0
			a.State = "proposed"
			a.Updated = now
			if !validPeerWorkClosures(a) {
				return ErrAssignmentConflict
			}
			if err = enablePeerWorkRecovery(tx); err != nil {
				return err
			}
			out = a
			return put(bucket(tx, "work_assignments"), id, a)
		}
		old := p.Receipt
		if old != nil && old.State == "history-changed" {
			out = a
			return nil
		}
		if reply.State == "history-changed" {
			p.Transport = "history-changed"
			// Keep an already authenticated completed result usable even if
			// the destination later loses its history. Never restart work.
			if old == nil || peerWorkProgress(old.State) < 5 {
				p.Receipt = &reply
			}
		} else {
			if old != nil {
				if old.Result != "" && (reply.Result != "" && (reply.Result != old.Result || reply.Outcome != old.Outcome) || peerWorkProgress(reply.State) == 5 && reply.StopEvidence != old.StopEvidence && old.StopEvidence != "") {
					return ErrAssignmentConflict
				}
				if peerWorkProgress(reply.State) < peerWorkProgress(old.State) {
					out = a
					return nil
				}
				if old.Delivery == "acknowledged" || old.Delivery == "refused" && reply.Delivery != "acknowledged" {
					reply.Delivery = old.Delivery
				}
			}
			// An absent receipt is a readback, never permission to choose
			// another peer. A send still needs the exact retained envelope.
			p.Receipt, p.Transport = &reply, "current"
			if reply.State != "absent" {
				// Admission won the race. The cancellation intent is no longer pending.
				p.CancelRequested = false
				a.State, a.DeliveryState = reply.State, reply.Delivery
				a.Result, a.ReportedOutcome, a.StopEvidence = reply.Result, reply.Outcome, reply.StopEvidence
			}
		}
		a.Updated = now
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		out = a
		return nil
	})
	return out, err
}

// PendingPeerWork is maintenance-only. An unavailable/expired offer or broken
// connection remains pending; it does not make the unit eligible for placement.
func (s *Service) PendingPeerWork(node string) ([]WorkAssignment, error) {
	rows := []WorkAssignment{}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, _ time.Time) error {
		all, err := readAll[WorkAssignment](bucket(tx, "work_assignments"))
		if err != nil {
			return err
		}
		for _, a := range all {
			if a.PeerExecution != nil && a.State != "completed" && a.State != "failed" {
				if !outgoingWork(a, node, a.Owner) {
					return ErrAssignmentConflict
				}
				rows = append(rows, a)
			}
		}
		return nil
	})
	return rows, err
}
