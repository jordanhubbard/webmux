package coordination

import (
	"encoding/json"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
	bolt "go.etcd.io/bbolt"
)

const PeerWorkContract = "webmux-peer-work/v1"

// The source retains the parent, its native identity and full original scope.
// Only the explicit independent unit crosses the authenticated peer boundary.
type PeerWorkEnvelope struct {
	Contract         string   `json:"contract"`
	SourceNode       string   `json:"source_node_id"`
	SourceOwner      string   `json:"source_owner"`
	SourceEpoch      string   `json:"source_history_epoch"`
	Assignment       string   `json:"source_assignment_id"`
	DestinationEpoch string   `json:"destination_history_epoch"`
	Worker           Ref      `json:"worker"`
	OfferRevision    uint64   `json:"offer_revision"`
	Project          string   `json:"project_id"`
	Spec             WorkSpec `json:"spec"`
}

func (e PeerWorkEnvelope) Valid() bool {
	return e.Contract == PeerWorkContract && ValidSenderScope(e.SourceNode, e.SourceOwner) && validHex(e.SourceEpoch, 16) && validHex(e.Assignment, 32) && e.Assignment == workID(e.SourceOwner, e.Project, e.Spec.Parent, e.Spec.Key) && validHex(e.DestinationEpoch, 16) && validRef(e.Worker) && e.Worker.Node != e.SourceNode && e.OfferRevision > 0 && ValidProjectSelector(e.Project) && ValidateWorkRequest(e.Spec.Key, e.Spec.Scope, e.Spec.Needs) == nil && validHex(e.Spec.Parent, 32) && validHex(e.Spec.ContextDigest, 32)
}
func (e PeerWorkEnvelope) Hash() string { raw, _ := json.Marshal(e); return digest(raw) }
func (e PeerWorkEnvelope) DestinationID() string {
	// An epoch change cannot create a second execution of a retained source ID.
	return digest([]byte("peer-work\n" + e.SourceNode + "\n" + e.SourceOwner + "\n" + e.Assignment))
}
func (e PeerWorkEnvelope) Authorized(node string, scope SenderScope) bool {
	return e.Valid() && e.SourceNode == scope.Node && e.SourceOwner == scope.Owner && e.Worker.Node == node && e.Worker.Owner == scope.ReceiverOwner
}

// A receipt is a scoped projection, never a start permit. Only a worker's own
// unique local running claim grants start-once; a peer cannot request that here.
type PeerWorkReceipt struct {
	NoAdmissionEvidence string `json:"no_admission_evidence_sha256,omitempty"`
	Contract            string `json:"contract"`
	Assignment          string `json:"source_assignment_id"`
	Destination         string `json:"destination_assignment_id"`
	Hash                string `json:"envelope_sha256"`
	Epoch               string `json:"history_epoch"`
	State               string `json:"state"`
	Fence               uint64 `json:"fence"`
	Delivery            string `json:"delivery_state,omitempty"`
	Outcome             string `json:"reported_outcome,omitempty"`
	Result              string `json:"reported_result,omitempty"`
	StopEvidence        string `json:"stop_evidence_sha256,omitempty"`
	ExecutionAdmission  bool   `json:"execution_admission"`
}

func (r PeerWorkReceipt) Valid(e PeerWorkEnvelope) bool {
	if !e.Valid() || r.Contract != PeerWorkContract || r.Assignment != e.Assignment || r.Destination != e.DestinationID() || r.Hash != e.Hash() || !validHex(r.Epoch, 16) || r.ExecutionAdmission {
		return false
	}
	if r.State == "cancelled" {
		return r.Epoch == e.DestinationEpoch && r.NoAdmissionEvidence == peerNoAdmissionEvidence(e.Hash(), r.Epoch) && r.Fence == 0 && r.Result == "" && r.Outcome == "" && r.StopEvidence == "" && r.Delivery == ""
	}
	if r.NoAdmissionEvidence != "" {
		return false
	}
	if r.State == "history-changed" {
		return r.Epoch != e.DestinationEpoch && r.Fence == 0 && r.Result == "" && r.Outcome == "" && r.StopEvidence == "" && r.Delivery == ""
	}
	if r.Epoch != e.DestinationEpoch {
		return false
	}
	if r.State == "absent" {
		return r.Fence == 0 && r.Result == "" && r.Outcome == "" && r.StopEvidence == "" && r.Delivery == ""
	}
	if r.Fence != 1 || r.Delivery != "" && r.Delivery != "acknowledged" && r.Delivery != "uncertain" && r.Delivery != "refused" {
		return false
	}
	switch r.State {
	case "admitted", "acknowledged", "start-claimed":
		return r.Result == "" && r.Outcome == "" && r.StopEvidence == ""
	case "reported":
		return validWorkText(r.Result, 8192) && (r.Outcome == "result" || r.Outcome == "failure") && r.StopEvidence == ""
	case "completed", "failed":
		return validWorkText(r.Result, 8192) && validHex(r.StopEvidence, 32) && ((r.State == "completed" && r.Outcome == "result") || (r.State == "failed" && r.Outcome == "failure"))
	}
	return false
}

func incomingWork(a WorkAssignment, node, owner string) bool {
	e := a.PeerOrigin
	return e != nil && e.Valid() && e.Worker.Node == node && e.Worker.Owner == owner && a.Owner == owner && a.Authority == node && a.ID == e.DestinationID() && a.Project == e.Project && a.Spec == e.Spec && a.SourceWorktree == "" && (a.Worker == nil || *a.Worker == e.Worker)
}
func workCompletionAuthority(tx *bolt.Tx, node, owner string, a WorkAssignment) error {
	if a.PeerExecution != nil {
		return ErrAssignmentConflict // Remote completion arrives only in a bound peer receipt.
	}
	if a.PeerOrigin != nil {
		if !incomingWork(a, node, owner) {
			return ErrAssignmentConflict
		}
		return nil // Independent stop evidence below releases destination resources.
	}
	return checkTaskAuthority(tx, node, owner, a.Project)
}

// PeerWorkOfferRecord is internal selection readback. Native identities remain
// destination-local and cannot be supplied by the incoming JSON request.
func (s *Service) PeerWorkOfferRecord(node string, scope SenderScope, e PeerWorkEnvelope) (WorkOffer, error) {
	var out WorkOffer
	if !e.Authorized(node, scope) {
		return out, ErrUnauthorized
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		if err := s.admitAssignmentMember(tx, scope.ReceiverOwner, e.Project, e.Worker, "work-offer"); err != nil {
			return err
		}
		var err error
		out, err = usableOffer(tx, node, scope.ReceiverOwner, e.Project, e.Worker, e.OfferRevision, e.Spec.ContextDigest, now)
		return err
	})
	return out, err
}

// ExchangePeerWork commits admission and destination capacity together. Peer
// authorization comes from the server's current HTTPS grant, never a model.
// Status/retries need no live worker: they return immutable historical evidence.
func (s *Service) ExchangePeerWork(node string, scope SenderScope, inputs []MemberInput, operation string, e PeerWorkEnvelope, proof *WorkerContext, hardware *hostmetrics.Snapshot) (PeerWorkReceipt, error) {
	var out PeerWorkReceipt
	if !e.Authorized(node, scope) || operation != "status" && operation != "admit" && operation != "cancel" {
		return out, ErrUnauthorized
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		epoch := string(bucket(tx, "meta").Get([]byte("history_epoch")))
		out = PeerWorkReceipt{Contract: PeerWorkContract, Assignment: e.Assignment, Destination: e.DestinationID(), Hash: e.Hash(), Epoch: epoch, State: "absent"}
		if epoch != e.DestinationEpoch {
			out.State = "history-changed"
			return nil
		}
		if b := bucket(tx, peerWorkCancellationsBucket); b != nil {
			closed, found, err := get[PeerWorkReceipt](b, e.Hash())
			if err != nil {
				return err
			}
			if found {
				if closed.State != "cancelled" || !closed.Valid(e) {
					return ErrAssignmentConflict
				}
				out = closed
				return nil
			}
		}
		a, found, err := get[WorkAssignment](bucket(tx, "work_assignments"), e.DestinationID())
		if err != nil {
			return err
		}
		if operation == "admit" {
			if err = s.admitAssignmentMember(tx, scope.ReceiverOwner, e.Project, e.Worker, "work-admit"); err != nil {
				return err
			}
		}
		if found {
			if !incomingWork(a, node, scope.ReceiverOwner) || a.PeerOrigin.Hash() != e.Hash() {
				return ErrAssignmentConflict
			}
		} else {
			if operation == "status" {
				return nil
			}
			// Excluding this authenticated sender's own never-admitted envelope
			// needs no execution authority pin. This also recovers an admission
			// refused because a candidate had the wrong project authority.
			if operation == "cancel" {
				if err = enablePeerWorkRecovery(tx); err != nil {
					return err
				}
				if bucket(tx, peerWorkCancellationsBucket).Stats().KeyN >= assignmentLimit*peerWorkClosureLimit {
					return ErrTaskLimit
				}
				out.State = "cancelled"
				out.NoAdmissionEvidence = peerNoAdmissionEvidence(e.Hash(), epoch)
				return put(bucket(tx, peerWorkCancellationsBucket), e.Hash(), out)
			}
			// The destination explicitly recognizes the source authority for this
			// mapped project. Admission never elects this node or rewrites a pin.
			if err = checkTaskAuthority(tx, e.SourceNode, scope.ReceiverOwner, e.Project); err != nil {
				return err
			}

			if proof == nil || hardware == nil || proof.ExecutionHost != node {
				return ErrAssignmentConflict
			}
			if bucket(tx, "work_assignments").Stats().KeyN >= assignmentLimit {
				return ErrTaskLimit
			}
			// Older binaries must refuse this namespace rather than silently
			// dropping the peer origin when they rewrite a worker receipt.
			if string(bucket(tx, "meta").Get([]byte("assignment_schema"))) == "1" {
				if err = bucket(tx, "meta").Put([]byte("assignment_schema"), []byte("2")); err != nil {
					return err
				}
			}
			a = WorkAssignment{PeerOrigin: &e, Contract: AssignmentContract, ID: e.DestinationID(), Owner: scope.ReceiverOwner, Project: e.Project, Authority: node, Spec: e.Spec, State: "proposed", GPUs: []string{}, Created: now, Updated: now}
			a, err = reserveWorkAssignment(tx, node, a, e.Worker, e.OfferRevision, inputs, *proof, *hardware, now)
			if err != nil {
				return err
			}
		}
		out.State, out.Fence, out.Delivery = a.State, a.Fence, a.DeliveryState
		out.Outcome, out.Result, out.StopEvidence = a.ReportedOutcome, a.Result, a.StopEvidence
		if !out.Valid(e) {
			return ErrAssignmentConflict
		}
		return nil
	})
	return out, err
}
