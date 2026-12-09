package coordination

import (
	"encoding/json"
	bolt "go.etcd.io/bbolt"
	"reflect"
	"time"
)

const handoffSteeringAttempts = "handoff_steering_attempts"

// HandoffSteeringAttempt fences native input independently of the HTTP caller.
// An empty outcome is retained uncertainty, never permission to resend.
type HandoffSteeringAttempt struct {
	Task           string          `json:"task_id"`
	Owner          string          `json:"owner"`
	Reservation    string          `json:"reservation_id"`
	ExecutionFence uint64          `json:"execution_fence"`
	Continuation   string          `json:"continuation_sha256"`
	Dispatch       TaskDispatch    `json:"dispatch"`
	Evidence       json.RawMessage `json:"evidence,omitempty"`
}

func steeringAttemptKey(task, request string) string { return digest([]byte(task + "\n" + request)) }
func (s *Service) ClaimHandoffSteeringAttempt(node, owner, reservation string, revision uint64, authority CoordinatorTask) (HandoffSteeringAttempt, bool, error) {
	var out HandoffSteeringAttempt
	once := false
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		r, exists, e := destinationByThread(tx, authority.Spec.NativeSession)
		if e != nil {
			return e
		}
		if !exists || r.ID != reservation || r.Owner != owner || r.Node != node || !r.Published() || r.Revision != revision || !reflect.DeepEqual(r.Source, authority) || authority.Pending == nil || authority.Pending.State != "uncertain" || authority.Pending.BeginRequest == "" || authority.Pending.Target != r.Continuation.Ref || authority.Lease == nil || authority.Lease.Holder.Node != node || authority.Lease.Fence != authority.Pending.Fence || !now.Before(authority.Lease.Expires) {
			return ErrTaskConflict
		}
		out = HandoffSteeringAttempt{Task: authority.ID, Owner: owner, Reservation: r.ID, ExecutionFence: authority.Handoff.Fence, Continuation: r.Continuation.Digest(), Dispatch: *authority.Pending}
		b, e := tx.CreateBucketIfNotExists([]byte(handoffSteeringAttempts))
		if e != nil {
			return e
		}
		key := steeringAttemptKey(out.Task, out.Dispatch.ID)
		prior, exists, e := get[HandoffSteeringAttempt](b, key)
		if e != nil {
			return e
		}
		if exists {
			evidence := prior.Evidence
			prior.Evidence = nil
			if !reflect.DeepEqual(prior, out) {
				return ErrTaskConflict
			}
			prior.Evidence = evidence
			out = prior
			return nil
		}
		if b.Stats().KeyN >= 8192 {
			return ErrTaskLimit
		}
		if e = put(b, key, out); e != nil {
			return e
		}
		once = true
		return nil
	})
	return out, once, err
}

// RecordHandoffSteeringEvidence is called only by the native execution adapter.
// There is no endpoint accepting this JSON as a completion assertion.
func (s *Service) RecordHandoffSteeringEvidence(node, owner string, attempt HandoffSteeringAttempt, evidence json.RawMessage) error {
	if attempt.Owner != owner || len(evidence) == 0 || len(evidence) > 16<<10 || !json.Valid(evidence) {
		return ErrInvalid
	}
	return s.taskUpdate(node, func(tx *bolt.Tx, _ time.Time) error {
		b := tx.Bucket([]byte(handoffSteeringAttempts))
		if b == nil {
			return ErrTaskConflict
		}
		key := steeringAttemptKey(attempt.Task, attempt.Dispatch.ID)
		prior, exists, e := get[HandoffSteeringAttempt](b, key)
		if e != nil {
			return e
		}
		if !exists {
			return ErrTaskConflict
		}
		saved := prior.Evidence
		prior.Evidence = nil
		attempt.Evidence = nil
		if !reflect.DeepEqual(prior, attempt) {
			return ErrTaskConflict
		}
		if len(saved) != 0 {
			if string(saved) != string(evidence) {
				return ErrTaskConflict
			}
			return nil
		}
		prior.Evidence = append(json.RawMessage(nil), evidence...)
		return put(b, key, prior)
	})
}
func (s *Service) HandoffSteeringAttempt(node, owner, task, request string) (HandoffSteeringAttempt, error) {
	var out HandoffSteeringAttempt
	err := s.taskUpdate(node, func(tx *bolt.Tx, _ time.Time) error {
		b := tx.Bucket([]byte(handoffSteeringAttempts))
		if b == nil {
			return ErrTaskConflict
		}
		var ok bool
		var e error
		out, ok, e = get[HandoffSteeringAttempt](b, steeringAttemptKey(task, request))
		if e != nil {
			return e
		}
		if !ok || out.Owner != owner || out.Task != task || out.Dispatch.ID != request {
			return ErrTaskConflict
		}
		return nil
	})
	return out, err
}
