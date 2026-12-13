package coordination

import (
	"strconv"
	"time"

	bolt "go.etcd.io/bbolt"
)

const peerWorkDeliveriesBucket = "work_native_deliveries"

// PeerWorkDelivery is private dispatch/readback state for one already-admitted
// incoming unit. It is never a project steering lease or an execution permit.
// In particular, no destination-local copy of the source parent is created.
type PeerWorkDelivery struct {
	Assignment string             `json:"assignment"`
	Envelope   string             `json:"envelope_sha256"`
	Native     WorkNativeIdentity `json:"native"`
	Dispatch   TaskDispatch       `json:"dispatch"`
	Cursor     string             `json:"cursor,omitempty"`
}

func peerWorkDeliveryID(a WorkAssignment) string {
	return "peer-work-" + digest([]byte(a.ID+"\n"+strconv.FormatUint(a.Fence, 10)))
}

func peerDeliveryAssignment(tx *bolt.Tx, node, owner, id string, scope SenderScope) (WorkAssignment, error) {
	a, found, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
	if err != nil {
		return a, err
	}
	if !found || a.Owner != owner {
		return WorkAssignment{}, ErrUnauthorized
	}
	if !incomingWork(a, node, owner) || !a.PeerOrigin.Authorized(node, scope) || !validWorkNative(a.Native) || a.Worker == nil || a.Fence != 1 {
		return WorkAssignment{}, ErrAssignmentConflict
	}
	return a, nil
}

func peerDeliveryChannel(a WorkAssignment, native NativeTaskInput) bool {
	if !validWorkNative(a.Native) {
		return false
	}
	n := a.Native
	return n.Runtime == "codex" && native.Runtime == n.Runtime && native.NativeSession == n.Session && native.NativeIncarnation == n.Instance && native.Ref.Node == a.Authority && native.Ref.Owner == a.Owner && native.Ref.Session == "codex:"+n.Session && native.Ref.Incarnation == n.Instance[:32] && native.ExecutionHost == a.Authority
}

func peerDeliveryNative(a WorkAssignment, native NativeTaskInput) bool {
	return peerDeliveryChannel(a, native) && native.NativeTask == a.Native.Task && native.NativeRevision == a.Native.Revision && native.Project != nil && native.Project.ID == a.Project && native.Project.Worktree == a.Worktree
}

func peerDeliveryWorker(a WorkAssignment, inputs []MemberInput, proof WorkerContext, now time.Time) bool {
	return a.Worker != nil && currentWorkSource(inputs, *a.Worker, proof, now) && proof.Ref == *a.Worker && proof.Invocation == a.WorkerInvocation && proof.Instance == a.WorkerInstance && sameWorkNative(proof.Native, a.Native) && proof.Local && proof.ExecutionHost == a.Authority && proof.Project == a.Project && proof.Worktree == a.Worktree && proof.ContextDigest == a.Spec.ContextDigest
}

func peerDeliveryAuthority(tx *bolt.Tx, owner string, a WorkAssignment) error {
	if a.PeerOrigin.DestinationEpoch != string(bucket(tx, "meta").Get([]byte("history_epoch"))) {
		return ErrAssignmentConflict
	}
	return checkTaskAuthority(tx, a.PeerOrigin.SourceNode, owner, a.Project)
}

func retainedPeerDelivery(tx *bolt.Tx, a WorkAssignment) (*PeerWorkDelivery, error) {
	b := bucket(tx, peerWorkDeliveriesBucket)
	if b == nil {
		return nil, nil
	}
	d, found, err := get[PeerWorkDelivery](b, a.ID)
	if err != nil || !found {
		return nil, err
	}
	if d.Assignment != a.ID || d.Envelope != a.PeerOrigin.Hash() || !sameWorkNative(&d.Native, a.Native) || d.Dispatch.ID != peerWorkDeliveryID(a) || d.Dispatch.Fence != a.Fence || d.Dispatch.InputDigest != digest([]byte(a.DeliveryInput)) {
		return nil, ErrAssignmentConflict
	}
	return &d, nil
}

// PendingPeerWorkDeliveries includes uncertain readback even after a worker
// reports or stops. Observation does not require another live CLI capability.
func (s *Service) PendingPeerWorkDeliveries(node string) ([]WorkAssignment, error) {
	rows := []WorkAssignment{}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, _ time.Time) error {
		all, err := readAll[WorkAssignment](bucket(tx, "work_assignments"))
		if err != nil {
			return err
		}
		for _, a := range all {
			if a.PeerOrigin != nil && (a.DeliveryState == "uncertain" || a.State == "admitted" && a.DeliveryState != "acknowledged" && a.DeliveryState != "refused") {
				if !incomingWork(a, node, a.Owner) {
					return ErrAssignmentConflict
				}
				rows = append(rows, a)
			}
		}
		return nil
	})
	return rows, err
}

func (s *Service) PeerWorkDelivery(node, owner, id string, scope SenderScope) (WorkAssignment, *PeerWorkDelivery, error) {
	var a WorkAssignment
	var d *PeerWorkDelivery
	if !validText(owner, 256) || !validHex(id, 32) {
		return a, d, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, _ time.Time) error {
		var err error
		a, err = peerDeliveryAssignment(tx, node, owner, id, scope)
		if err != nil {
			return err
		}
		d, err = retainedPeerDelivery(tx, a)
		return err
	})
	return a, d, err
}

// Preparation binds exact input before any attempt. Only an unattempted intent
// may follow the next turn of the same worker/goal. An attempt never changes its
// turn, daemon, source envelope, worker or input bytes.
func (s *Service) PreparePeerWorkDelivery(node, owner, id string, scope SenderScope, inputs []MemberInput, proof WorkerContext, native NativeTaskInput, turn, input string) (PeerWorkDelivery, error) {
	var out PeerWorkDelivery
	if !validText(owner, 256) || !validHex(id, 32) || !validText(turn, 256) || !validWorkText(input, 16000) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		a, err := peerDeliveryAssignment(tx, node, owner, id, scope)
		if err != nil {
			return err
		}
		if err = peerDeliveryAuthority(tx, owner, a); err != nil {
			return err
		}
		if a.State != "admitted" || !peerDeliveryNative(a, native) || !native.Active || !peerDeliveryWorker(a, inputs, proof, now) {
			return ErrAssignmentConflict
		}
		if err = s.admit(owner, native.Project, "work-deliver"); err != nil {
			return err
		}
		prior, err := retainedPeerDelivery(tx, a)
		if err != nil {
			return err
		}
		if prior != nil {
			if a.DeliveryInput != input {
				return ErrAssignmentConflict
			}
			if prior.Dispatch.State == "prepared" && prior.Dispatch.NativeTurn != turn {
				// No attempt exists yet. A fresh proof of the same worker/goal
				// may bind its next turn; attempted input never moves turns.
				prior.Dispatch.NativeTurn, prior.Dispatch.Updated = turn, now
				if err = put(bucket(tx, peerWorkDeliveriesBucket), id, *prior); err != nil {
					return err
				}
			}
			out = *prior
			return nil
		}
		if a.DeliveryInput != "" || a.DeliveryState != "" {
			return ErrAssignmentConflict
		}
		if _, err = tx.CreateBucketIfNotExists([]byte(peerWorkDeliveriesBucket)); err != nil {
			return err
		}
		if string(bucket(tx, "meta").Get([]byte("assignment_schema"))) != "5" {
			if err = bucket(tx, "meta").Put([]byte("assignment_schema"), []byte("4")); err != nil {
				return err
			}
		}
		out = PeerWorkDelivery{Assignment: a.ID, Envelope: a.PeerOrigin.Hash(), Native: *a.Native, Dispatch: TaskDispatch{ID: peerWorkDeliveryID(a), Action: "steer", Target: native.Ref, InputDigest: digest([]byte(input)), NativeTurn: turn, Fence: a.Fence, State: "prepared", Updated: now}}
		a.DeliveryInput, a.Updated = input, now
		if err = put(bucket(tx, "work_assignments"), a.ID, a); err != nil {
			return err
		}
		return put(bucket(tx, peerWorkDeliveriesBucket), a.ID, out)
	})
	return out, err
}

// Only the unique prepared->uncertain transaction returns true. Reopening,
// offer/lease expiry, an empty readback or repeating this call grants no send.
func (s *Service) BeginPeerWorkDelivery(node, owner, id string, scope SenderScope, inputs []MemberInput, proof WorkerContext, native NativeTaskInput, dispatch, turn string) (bool, error) {
	allowed := false
	if !validText(owner, 256) || !validHex(id, 32) {
		return false, ErrInvalid
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		a, err := peerDeliveryAssignment(tx, node, owner, id, scope)
		if err != nil {
			return err
		}
		if err = peerDeliveryAuthority(tx, owner, a); err != nil {
			return err
		}
		d, err := retainedPeerDelivery(tx, a)
		if err != nil {
			return err
		}
		if d == nil || d.Dispatch.ID != dispatch || d.Dispatch.NativeTurn != turn || d.Dispatch.Target != native.Ref || !peerDeliveryNative(a, native) {
			return ErrAssignmentConflict
		}
		if d.Dispatch.State != "prepared" {
			return nil
		}
		if a.State != "admitted" || !native.Active || !peerDeliveryWorker(a, inputs, proof, now) {
			return ErrAssignmentConflict
		}
		if err = s.admit(owner, native.Project, "work-deliver"); err != nil {
			return err
		}
		d.Dispatch.State, d.Dispatch.Updated = "uncertain", now
		a.DeliveryState, a.Updated = "uncertain", now
		if err = put(bucket(tx, peerWorkDeliveriesBucket), id, *d); err != nil {
			return err
		}
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		allowed = true
		return nil
	})
	return allowed, err
}

// CheckPeerWorkDelivery is the read-before-effect guard for the unique send;
// unlike Begin it never authorizes a caller to perform another attempt.
func (s *Service) CheckPeerWorkDelivery(node, owner, id string, scope SenderScope, inputs []MemberInput, proof WorkerContext, native NativeTaskInput, dispatch, turn string) error {
	if !validText(owner, 256) || !validHex(id, 32) {
		return ErrInvalid
	}
	return s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		a, err := peerDeliveryAssignment(tx, node, owner, id, scope)
		if err != nil {
			return err
		}
		if err = peerDeliveryAuthority(tx, owner, a); err != nil {
			return err
		}
		d, err := retainedPeerDelivery(tx, a)
		if err != nil {
			return err
		}
		if d == nil || d.Dispatch.ID != dispatch || d.Dispatch.State != "uncertain" || d.Dispatch.NativeTurn != turn || d.Dispatch.Target != native.Ref || a.State != "admitted" || !native.Active || !peerDeliveryNative(a, native) || !peerDeliveryWorker(a, inputs, proof, now) {
			return ErrAssignmentConflict
		}
		return s.admit(owner, native.Project, "work-deliver")
	})
}

// Historical evidence needs native identity, not a fresh running worker. The
// caller checks the actual native receipt's input/turn/request before invoking.
func (s *Service) RecordPeerWorkDeliveryReceipt(node, owner, id string, scope SenderScope, native NativeTaskInput, dispatch, state, evidence string) error {
	if !validText(owner, 256) || !validHex(id, 32) || !validHex(evidence, 32) || state != "acknowledged" && state != "refused" {
		return ErrInvalid
	}
	return s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, err := peerDeliveryAssignment(tx, node, owner, id, scope)
		if err != nil {
			return err
		}
		d, err := retainedPeerDelivery(tx, a)
		if err != nil {
			return err
		}
		if d == nil || d.Dispatch.ID != dispatch || !peerDeliveryChannel(a, native) || d.Dispatch.State == "prepared" {
			return ErrAssignmentConflict
		}
		if d.Dispatch.State == "acknowledged" || d.Dispatch.State == "refused" && state != "acknowledged" {
			return nil
		}
		d.Dispatch.State, d.Dispatch.NativeReceiptDigest, d.Dispatch.Updated = state, evidence, now
		d.Cursor = ""
		a.DeliveryState, a.DeliveryReceipt, a.Updated = state, evidence, now
		if err = put(bucket(tx, peerWorkDeliveriesBucket), id, *d); err != nil {
			return err
		}
		return put(bucket(tx, "work_assignments"), id, a)
	})
}

func (s *Service) AdvancePeerWorkDeliveryReadback(node, owner, id string, scope SenderScope, dispatch, expected, next string) error {
	if !validText(owner, 256) || !validHex(id, 32) || len(next) > 512 || next != "" && !validText(next, 512) {
		return ErrInvalid
	}
	return s.assignmentUpdate(node, nil, func(tx *bolt.Tx, _ time.Time) error {
		a, err := peerDeliveryAssignment(tx, node, owner, id, scope)
		if err != nil {
			return err
		}
		d, err := retainedPeerDelivery(tx, a)
		if err != nil {
			return err
		}
		if d == nil || d.Dispatch.ID != dispatch || d.Dispatch.State != "uncertain" || d.Cursor != expected {
			return ErrAssignmentConflict
		}
		d.Cursor = next
		return put(bucket(tx, peerWorkDeliveriesBucket), id, *d)
	})
}
