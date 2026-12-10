package coordination

import (
	"time"

	bolt "go.etcd.io/bbolt"
)

// PendingOwnerWork is a bounded, owner-only internal reviewer window. Reading
// retained proposals never probes a worker or grants execution authority.
func (s *Service) PendingOwnerWork(node, owner string) ([]WorkAssignment, error) {
	rows := []WorkAssignment{}
	if !validText(owner, 256) {
		return rows, ErrInvalid
	}
	return s.pendingWork(node, owner)
}

// PendingWorkDeliveries is for the trusted maintenance worker, never a model or
// account API. Callers must reauthorize each retained owner before effects.
func (s *Service) PendingWorkDeliveries(node string) ([]WorkAssignment, error) {
	return s.pendingWork(node, "")
}

func (s *Service) pendingWork(node, owner string) ([]WorkAssignment, error) {
	rows := []WorkAssignment{}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, _ time.Time) error {
		all, err := readAll[WorkAssignment](bucket(tx, "work_assignments"))
		if err != nil {
			return err
		}
		for _, a := range all {
			if owner != "" && a.Owner != owner {
				continue
			}
			proposed := owner != "" && a.State == "proposed"
			pending := a.PeerOrigin == nil && a.PeerExecution == nil && a.State == "admitted" && a.DeliveryState != "acknowledged" && a.DeliveryState != "refused"
			if proposed || pending {
				rows = append(rows, a)
			}
		}
		return nil
	})
	return rows, err
}

func (s *Service) WorkAssignment(node, owner, id string) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, _ time.Time) error {
		a, ok, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
		if err != nil {
			return err
		}
		if !ok || a.Owner != owner {
			return ErrUnauthorized
		}
		out = a
		return nil
	})
	return out, err
}

// RecordWorkDelivery retains native notification evidence, not a worker ACK,
// execution start, result or completion. Native task dispatch owns the durable
// one-attempt claim and readback; this projection never releases capacity.
func (s *Service) RecordWorkDelivery(node, owner, id string, fence uint64, native WorkNativeIdentity, outcome, receipt string) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || fence == 0 || !validWorkNative(&native) || !validHex(receipt, 32) || outcome != "acknowledged" && outcome != "refused" && outcome != "uncertain" {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, ok, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
		if err != nil {
			return err
		}
		if !ok || a.Owner != owner {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, a.Project); err != nil {
			return err
		}
		if a.Fence != fence || !sameWorkNative(a.Native, &native) || a.State == "proposed" {
			return ErrAssignmentConflict
		}
		if a.DeliveryState == "acknowledged" || a.DeliveryState == "refused" && outcome != "acknowledged" {
			out = a
			return nil
		}
		a.DeliveryState, a.DeliveryReceipt, a.Updated = outcome, receipt, now
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		out = a
		return nil
	})
	return out, err
}

// PrepareWorkDelivery binds the exact server-authored input before any native
// attempt. An upgrade/retry reuses these bytes, not a newly compiled instruction.
func (s *Service) PrepareWorkDelivery(node, owner, id string, fence uint64, native WorkNativeIdentity, input string) (WorkAssignment, error) {
	var out WorkAssignment
	if !validText(owner, 256) || !validHex(id, 32) || fence == 0 || !validWorkNative(&native) || !validWorkText(input, 14000) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		a, ok, err := get[WorkAssignment](bucket(tx, "work_assignments"), id)
		if err != nil {
			return err
		}
		if !ok || a.Owner != owner {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, a.Project); err != nil {
			return err
		}
		if a.Worker == nil || a.State != "admitted" || a.Fence != fence || !sameWorkNative(a.Native, &native) {
			return ErrAssignmentConflict
		}
		if err = s.admitAssignmentMember(tx, owner, a.Project, *a.Worker, "work-deliver"); err != nil {
			return err
		}
		if a.DeliveryInput != "" {
			out = a
			return nil
		}
		a.DeliveryInput, a.Updated = input, now
		if err = put(bucket(tx, "work_assignments"), id, a); err != nil {
			return err
		}
		out = a
		return nil
	})
	return out, err
}
