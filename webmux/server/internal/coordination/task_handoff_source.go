package coordination

import (
	bolt "go.etcd.io/bbolt"
)

// ManagedHandoffSource reads the original retained task and its immutable local
// execution claim together. It does not rely on an available native connection:
// source-stop reconciliation must remain possible after the native process exits.
// No caller-supplied process identity or supervisor path selects the witness.
func (s *Service) ManagedHandoffSource(node, owner, id string) (CoordinatorTask, ManagedExecution, error) {
	var task CoordinatorTask
	var claim ManagedExecution
	if !validText(owner, 256) || !validHex(id, 32) || !validHex(node, 16) {
		return task, claim, ErrInvalid
	}
	db, err := s.openDatabase()
	if err != nil {
		return task, claim, err
	}
	err = db.View(func(tx *bolt.Tx) error {
		var exists bool
		var err error
		tasks := tx.Bucket([]byte("tasks"))
		if tasks == nil {
			return ErrTaskConflict
		}
		task, exists, err = get[CoordinatorTask](tasks, id)
		if err != nil {
			return err
		}
		if !exists || task.Owner != owner || task.Authority != node {
			return ErrUnauthorized
		}
		h := task.Handoff
		if h == nil || h.Source != task.Spec.Original || task.Custodian != h.Source || h.Fence != task.Fence || task.Spec.Runtime != "codex" || task.Spec.ExecutionHost != node || !validHex(task.Spec.NativeRevision, 32) || !validHandoffDomain(h.Domain) {
			return ErrTaskConflict
		}
		b, err := managedExecutions(tx, false)
		if err != nil || b == nil {
			return ErrManagedExecutionConflict
		}
		claim, exists, err = get[ManagedExecution](b, managedKey(owner, task.Spec.NativeSession))
		if err != nil {
			return err
		}
		if !exists || !claim.valid() || claim.Owner != owner || claim.Thread != task.Spec.NativeSession || claim.NativeInstance != task.Spec.NativeIncarnation || claim.Domain != h.Domain || claim.SupervisorID == "" {
			return ErrManagedExecutionConflict
		}
		return nil
	})
	if err != nil {
		return CoordinatorTask{}, ManagedExecution{}, err
	}
	return task, claim, nil
}
