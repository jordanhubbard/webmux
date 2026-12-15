package coordination

import (
	"encoding/json"

	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
	bolt "go.etcd.io/bbolt"
)

const managedReviewPredecessors = "managed_review_predecessors_v1"

// ReplaceIdleManagedExecution commits a new verified owner of the same idle
// conversation. An observational task may stay attached to its retained
// record only when the native goal ID and revision still match exactly. The
// normal task observer reconciles the endpoint incarnation as before.
func (s *Service) ReplaceIdleManagedExecution(old, next ManagedExecution, verifiedProject, taskID, taskRevision string, exit workersupervisor.WorkerExit) error {
	oldTicket := workersupervisor.Ticket{ID: old.SupervisorID, Directory: old.SupervisorDirectory}
	if !validText(taskID, 256) || !validHex(taskRevision, 32) || !old.valid() || !next.valid() || old.Coordination ||
		old.Owner != next.Owner || old.Thread != next.Thread || old.ThreadCreated != next.ThreadCreated ||
		old.Directory != next.Directory || old.Project != next.Project || old.NativeHome != next.NativeHome ||
		old.BinarySHA256 != next.BinarySHA256 || next.Coordination || next.NativeInstance == old.NativeInstance ||
		old.Domain == next.Domain || old.Domain.Boot == next.Domain.Boot && !exit.Matches(oldTicket, old.Domain) ||
		old.SupervisorID == "" || next.SupervisorID == "" ||
		old.SupervisorID == next.SupervisorID || old.SupervisorDirectory == next.SupervisorDirectory || old.Socket == next.Socket {
		return ErrManagedExecutionConflict
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	return db.Update(func(tx *bolt.Tx) error {
		if err := idleManagedReplacementAllowed(tx, old, verifiedProject, taskID, taskRevision); err != nil {
			return err
		}
		claims, err := managedExecutions(tx, false)
		if err != nil || claims == nil {
			return ErrManagedExecutionConflict
		}
		key := managedKey(old.Owner, old.Thread)
		if err := claims.ForEach(func(otherKey, raw []byte) error {
			if string(otherKey) == key {
				return nil
			}
			var other ManagedExecution
			if json.Unmarshal(raw, &other) != nil || !other.valid() || other.Socket == next.Socket ||
				other.Domain == next.Domain || other.SupervisorID == next.SupervisorID {
				return ErrManagedExecutionConflict
			}
			return nil
		}); err != nil {
			return err
		}
		history, err := tx.CreateBucketIfNotExists([]byte(managedReviewPredecessors))
		if err != nil {
			return err
		}
		if err := put(history, next.Revision(), old); err != nil {
			return err
		}
		return put(claims, key, next)
	})
}

// IdleManagedReplacementAllowed runs the ledger side of the admission before
// starting an unpublished worker, and is checked again when publishing it.
func (s *Service) IdleManagedReplacementAllowed(claim ManagedExecution, verifiedProject string) error {
	db, err := s.openDatabase()
	if err != nil {
		return err
	}
	return db.View(func(tx *bolt.Tx) error { return idleManagedReplacementAllowed(tx, claim, verifiedProject, "", "") })
}

func idleManagedReplacementAllowed(tx *bolt.Tx, claim ManagedExecution, verifiedProject, taskID, taskRevision string) error {
	if claim.Coordination || claim.SupervisorID == "" {
		return ErrManagedExecutionConflict
	}
	if err := managedExecutionWritable(tx, claim); err != nil {
		return err
	}
	if _, reserved, err := destinationByThread(tx, claim.Thread); err != nil || reserved {
		return ErrManagedExecutionConflict
	}
	// An unscoped worker can have a repository task recorded by the native
	// observer. Its original working directory must still identify that
	// repository. The replacement claim itself stays unscoped.
	project := claim.Project
	var original Ref
	if project == "" && verifiedProject != "" {
		meta := tx.Bucket([]byte("meta"))
		if !validHex(verifiedProject, 32) || meta == nil || !validHex(string(meta.Get([]byte("node"))), 16) {
			return ErrManagedExecutionConflict
		}
		project = verifiedProject
		original = Ref{Node: string(meta.Get([]byte("node"))), Owner: claim.Owner,
			Session: "codex:" + claim.Thread, Incarnation: claim.NativeInstance[:32]}
	}
	tasks := tx.Bucket([]byte("tasks"))
	if tasks == nil {
		return nil
	}
	return tasks.ForEach(func(_, raw []byte) error {
		var task CoordinatorTask
		if json.Unmarshal(raw, &task) != nil {
			return ErrManagedExecutionConflict
		}
		spec := task.Spec
		if spec.NativeSession != claim.Thread || spec.NativeIncarnation != claim.NativeInstance {
			return nil
		}
		if original != (Ref{}) && (spec.Original != original || task.Authority != original.Node || spec.ExecutionHost != original.Node) {
			return ErrManagedExecutionConflict
		}
		if task.Owner != claim.Owner || task.Project != project || task.Custodian != spec.Original ||
			task.Handoff != nil || task.Lease != nil || task.Pending != nil || len(task.UnresolvedAdvice) != 0 ||
			spec.Runtime != "codex" || spec.Transport != "native-codex" ||
			taskID != "" && (spec.NativeTask != taskID || spec.NativeRevision != taskRevision) {
			return ErrManagedExecutionConflict
		}
		return nil
	})
}

// ManagedReviewPredecessors returns only lineage anchored in the current exact
// worker. A viewer can survive more than one restart between publishing a
// replacement and updating its binding.
func (s *Service) ManagedReviewPredecessors(current ManagedExecution) ([]ManagedExecution, error) {
	var lineage []ManagedExecution
	db, err := s.openDatabase()
	if err != nil {
		return nil, err
	}
	err = db.View(func(tx *bolt.Tx) error {
		if err := managedExecutionWritable(tx, current); err != nil {
			return err
		}
		history := tx.Bucket([]byte(managedReviewPredecessors))
		if history == nil {
			return nil
		}
		seen := map[string]bool{}
		for revision := current.Revision(); ; {
			if seen[revision] {
				return ErrManagedExecutionConflict
			}
			seen[revision] = true
			old, found, err := get[ManagedExecution](history, revision)
			if err != nil || found && (!old.valid() || old.Owner != current.Owner || old.Thread != current.Thread ||
				old.ThreadCreated != current.ThreadCreated || old.NativeHome != current.NativeHome) {
				return ErrManagedExecutionConflict
			}
			if !found {
				return nil
			}
			lineage = append(lineage, old)
			revision = old.Revision()
		}
	})
	if err != nil {
		return nil, err
	}
	return lineage, nil
}
