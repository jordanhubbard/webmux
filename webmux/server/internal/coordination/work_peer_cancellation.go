package coordination

import (
	"time"

	bolt "go.etcd.io/bbolt"
)

const peerWorkCancellationsBucket = "work_no_admission"
const peerWorkClosureLimit = 64

// Closures retain exclusion evidence, not worker results or native stop claims.
// The immutable unit supplies the original spec when validating this compact history.
type PeerWorkClosure struct {
	Route         RemoteRoute     `json:"route"`
	Worker        Ref             `json:"worker"`
	OfferRevision uint64          `json:"offer_revision"`
	SourceEpoch   string          `json:"source_history_epoch"`
	Receipt       PeerWorkReceipt `json:"receipt"`
	ClosedAt      time.Time       `json:"closed_at"`
}

func peerNoAdmissionEvidence(hash, epoch string) string {
	return digest([]byte("webmux-peer-no-admission/v1\n" + hash + "\n" + epoch))
}

func enablePeerWorkRecovery(tx *bolt.Tx) error {
	for _, name := range []string{peerWorkDeliveriesBucket, peerWorkCancellationsBucket} {
		if _, err := tx.CreateBucketIfNotExists([]byte(name)); err != nil {
			return err
		}
	}
	return bucket(tx, "meta").Put([]byte("assignment_schema"), []byte("5"))
}

func validPeerWorkClosures(a WorkAssignment) bool {
	if len(a.ClosedPeerWork) > peerWorkClosureLimit {
		return false
	}
	seen := map[string]bool{}
	for _, c := range a.ClosedPeerWork {
		e := PeerWorkEnvelope{Contract: PeerWorkContract, SourceNode: a.Authority, SourceOwner: a.Owner, SourceEpoch: c.SourceEpoch, Assignment: a.ID, DestinationEpoch: c.Route.Epoch, Worker: c.Worker, OfferRevision: c.OfferRevision, Project: a.Project, Spec: a.Spec}
		if !c.Route.Valid() || c.Route.Node != c.Worker.Node || c.Route.Owner != c.Worker.Owner || c.Route.Project != a.Project || c.ClosedAt.IsZero() || c.Receipt.State != "cancelled" || !c.Receipt.Valid(e) || seen[e.Hash()] {
			return false
		}
		seen[e.Hash()] = true
	}
	return true
}

// A changed saved-peer name, TLS pin or source epoch must not revive a cancelled
// worker/offer in the same destination history. A new offer or host needs fresh selection.
func PeerWorkSelectionClosed(a WorkAssignment, route RemoteRoute, offer PeerWorkOffer) bool {
	for _, c := range a.ClosedPeerWork {
		if c.Route.Node == route.Node && c.Route.Owner == route.Owner && c.Route.Epoch == route.Epoch && c.Worker == offer.Worker && c.OfferRevision == offer.Revision {
			return true
		}
	}
	return false
}

// Persist intent before cancellation I/O. A racing old admit may still arrive;
// the destination transaction decides whether admission or exclusion won.
// No new admit is allowed after this intent, including after ledger reopen.
func (s *Service) BeginPeerWorkCancellation(node, owner, id string, route RemoteRoute, expected, reason string) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || !route.Valid() || !validHex(expected, 32) || reason != "offer-expired" && reason != "admission-refused" && reason != "legacy-offer-expiry-unknown" {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, err := sourcePeerAssignment(tx, node, owner, id, route, expected)
		if err != nil {
			return err
		}
		if a.State != "peer-pending" || a.PeerExecution.Transport == "history-changed" || len(a.ClosedPeerWork) >= peerWorkClosureLimit {
			return ErrAssignmentConflict
		}
		if err = checkTaskAuthority(tx, node, owner, a.Project); err != nil {
			return err
		}
		if err = enablePeerWorkRecovery(tx); err != nil {
			return err
		}
		if !a.PeerExecution.CancelRequested {
			a.PeerExecution.CancelRequested = true
			a.PeerExecution.CancellationReason = reason
			a.Updated = now
			if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
				return err
			}
		}
		out = a
		return nil
	})
	return out, err
}
