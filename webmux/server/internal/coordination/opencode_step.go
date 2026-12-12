package coordination

import (
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

func validOpenCodeStep(state string) bool {
	return state == "pending" || state == "completed" || state == "failed" || state == "unverified"
}

type OpenCodeStepWork struct {
	Task     CoordinatorTask
	Dispatch TaskDispatch
}

// PendingOpenCodeSteps uses a separate queue so a model step never holds a
// steering lease or blocks the next independently admitted delivery.
func (s *Service) PendingOpenCodeSteps(node string) ([]OpenCodeStepWork, error) {
	if !validHex(node, 16) {
		return nil, ErrInvalid
	}
	db, err := s.database()
	if err != nil {
		return nil, err
	}
	var out []OpenCodeStepWork
	err = db.View(func(tx *bolt.Tx) error {
		meta := bucket(tx, "meta")
		if meta == nil {
			return nil
		}
		if string(meta.Get([]byte("node"))) != node {
			return ErrIdentity
		}
		if !enabled(tx) {
			return ErrDisabled
		}
		queue := bucket(tx, "opencode_step_queue")
		if queue == nil {
			return nil
		}
		return queue.ForEach(func(key, _ []byte) error {
			id, _, _ := strings.Cut(string(key), ":")
			task, found, err := get[CoordinatorTask](bucket(tx, "tasks"), id)
			if err != nil {
				return err
			}
			dispatch, exists, err := get[TaskDispatch](bucket(tx, "task_dispatches"), string(key))
			if err != nil {
				return err
			}
			if found && exists && dispatch.OpenCode != nil && dispatch.State == "acknowledged" &&
				validOpenCodeStep(dispatch.OpenCodeStep) && checkTaskAuthority(tx, node, task.Owner, task.Project) == nil {
				out = append(out, OpenCodeStepWork{task, dispatch})
			}
			return nil
		})
	})
	return out, err
}

// SettleOpenCodeStep retains the outcome before the evaluator audit is written.
// The original delivery, execution custody, and task revision are independent.
func (s *Service) SettleOpenCodeStep(node string, work OpenCodeStepWork, outcome, evidence string) error {
	if !validOpenCodeStep(outcome) || outcome == "pending" || (outcome != "unverified" || evidence != "") && !validHex(evidence, 32) {
		return ErrInvalid
	}
	return s.updateOpenCodeStep(node, work, func(tx *bolt.Tx, key string, dispatch TaskDispatch) error {
		if dispatch.OpenCodeStep == outcome && dispatch.OpenCodeStepDigest == evidence {
			return nil
		}
		if dispatch.OpenCodeStep != "pending" {
			return ErrTaskConflict
		}
		dispatch.OpenCodeStep, dispatch.OpenCodeStepDigest = outcome, evidence
		return put(bucket(tx, "task_dispatches"), key, dispatch)
	})
}

func (s *Service) ConfirmOpenCodeStepAudit(node string, work OpenCodeStepWork) error {
	return s.updateOpenCodeStep(node, work, func(tx *bolt.Tx, key string, dispatch TaskDispatch) error {
		if dispatch.OpenCodeStep == "pending" || dispatch.OpenCodeStep != work.Dispatch.OpenCodeStep || dispatch.OpenCodeStepDigest != work.Dispatch.OpenCodeStepDigest {
			return ErrTaskConflict
		}
		return bucket(tx, "opencode_step_queue").Delete([]byte(key))
	})
}

func (s *Service) updateOpenCodeStep(node string, work OpenCodeStepWork, update func(*bolt.Tx, string, TaskDispatch) error) error {
	return s.taskUpdate(node, func(tx *bolt.Tx, _ time.Time) error {
		task, found, err := get[CoordinatorTask](bucket(tx, "tasks"), work.Task.ID)
		if err != nil {
			return err
		}
		if !found || task.Owner != work.Task.Owner || task.Project != work.Task.Project || task.Spec.Key != work.Task.Spec.Key {
			return ErrTaskConflict
		}
		if err = checkTaskAuthority(tx, node, task.Owner, task.Project); err != nil {
			return err
		}
		key := task.ID + ":" + work.Dispatch.ID
		dispatch, found, err := get[TaskDispatch](bucket(tx, "task_dispatches"), key)
		if err != nil {
			return err
		}
		if !found || dispatch.State != "acknowledged" || dispatch.OpenCode == nil || work.Dispatch.OpenCode == nil ||
			*dispatch.OpenCode != *work.Dispatch.OpenCode || dispatch.Fence != work.Dispatch.Fence ||
			dispatch.InputDigest != work.Dispatch.InputDigest || dispatch.Receipt != work.Dispatch.Receipt {
			return ErrTaskConflict
		}
		return update(tx, key, dispatch)
	})
}
