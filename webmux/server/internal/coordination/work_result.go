package coordination

import (
	"encoding/json"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Source results contain no peer/worker inventory, capacity or execution permit.
// The digest binds the exact reported bytes and independent stop evidence.
type WorkResultQuery struct {
	Key string `json:"work_key"`
}
type WorkResultDecision struct {
	Request  string `json:"request_id"`
	Key      string `json:"work_key"`
	Digest   string `json:"result_sha256"`
	Decision string `json:"decision"`
	Evidence string `json:"evidence"`
}
type WorkAcceptance struct {
	Request  string    `json:"request_id"`
	Digest   string    `json:"result_sha256"`
	Decision string    `json:"decision"`
	Evidence string    `json:"evidence"`
	At       time.Time `json:"at"`
}
type WorkSourceResult struct {
	Contract           string          `json:"contract"`
	Assignment         string          `json:"assignment_id"`
	Key                string          `json:"work_key"`
	Scope              string          `json:"scope"`
	InputDigest        string          `json:"context_sha256"`
	State              string          `json:"state"`
	Outcome            string          `json:"reported_outcome,omitempty"`
	Result             string          `json:"reported_result,omitempty"`
	Digest             string          `json:"result_sha256,omitempty"`
	NativeStopped      bool            `json:"native_stopped"`
	Acceptance         *WorkAcceptance `json:"source_decision,omitempty"`
	Replayed           bool            `json:"replayed"`
	ExecutionAdmission bool            `json:"execution_admission"`
}

func (q WorkResultQuery) Validate() error {
	if !validText(q.Key, 128) {
		return ErrInvalid
	}
	return nil
}
func (d WorkResultDecision) Validate() error {
	if !validText(d.Request, 128) || len(d.Request) < 8 || !validText(d.Key, 128) || !validHex(d.Digest, 32) || !validWorkText(d.Evidence, 8192) || (d.Decision != "accept" && d.Decision != "reject") {
		return ErrInvalid
	}
	return nil
}
func sourceResult(a WorkAssignment) WorkSourceResult {
	out := WorkSourceResult{Contract: AssignmentContract, Assignment: a.ID, Key: a.Spec.Key, Scope: a.Spec.Scope, InputDigest: a.Spec.ContextDigest, State: a.State, Outcome: a.ReportedOutcome, Result: a.Result, Acceptance: a.Acceptance}
	out.NativeStopped = (a.State == "completed" || a.State == "failed") && validHex(a.StopEvidence, 32)
	if a.Result != "" {
		raw, _ := json.Marshal([]any{"webmux-source-result/v1", a.ID, a.Fence, a.Spec.ContextDigest, a.State, a.ReportedOutcome, a.Result, a.StopEvidence})
		out.Digest = digest(raw)
	}
	return out
}

// Only the fresh, capability-bound original native goal may read or decide on
// its work. Current files may be dirty: result access never admits execution.
func sourceAssignment(tx *bolt.Tx, node, token string, inputs []MemberInput, caller WorkerContext, native NativeTaskInput, parentID, key string, now time.Time) (WorkAssignment, error) {
	self, err := authenticate(tx, token)
	if err != nil {
		return WorkAssignment{}, err
	}
	identity := WorkNativeIdentity{Runtime: native.Runtime, Session: native.NativeSession, Task: native.NativeTask, Revision: native.NativeRevision, Instance: native.NativeIncarnation}
	if self.Ref != caller.Ref || !currentWorkSource(inputs, self.Ref, caller, now) || !validHex(caller.Invocation, 16) || !caller.Local || caller.ExecutionHost != node || self.ExecutionHost != node || self.Project == nil || self.Project.Source != "verified-git" || projectID(self) != caller.Project || self.Project.Worktree != caller.Worktree || !validWorkNative(caller.Native) || !sameWorkNative(caller.Native, &identity) {
		return WorkAssignment{}, ErrUnauthorized
	}
	parent, found, err := get[CoordinatorTask](bucket(tx, "tasks"), parentID)
	if err != nil {
		return WorkAssignment{}, err
	}
	if !found || !nativeTaskSubject(native, parent.Spec, self.Ref.Owner, node, caller.Project) || native.Project == nil || native.Project.Worktree != caller.Worktree || parent.Custodian != parent.Spec.Original {
		return WorkAssignment{}, ErrAssignmentConflict
	}
	if err = checkTaskAuthority(tx, node, self.Ref.Owner, caller.Project); err != nil {
		return WorkAssignment{}, err
	}
	a, found, err := get[WorkAssignment](bucket(tx, "work_assignments"), workID(self.Ref.Owner, caller.Project, parentID, key))
	if err != nil {
		return a, err
	}
	if !found || a.Owner != self.Ref.Owner || a.Project != caller.Project || a.Spec.Parent != parent.ID || a.ParentScope != parent.Spec.Scope || a.ParentRuntime != native.Runtime || a.ParentNativeSession != native.NativeSession || a.ParentNativeRevision != native.NativeRevision || a.SourceWorktree != caller.Worktree {
		return WorkAssignment{}, ErrAssignmentConflict
	}
	// A new daemon can read old results only after native task rebinding. This
	// does not rebind the worker or reuse its old execution/stop claims.
	return a, nil
}
func (s *Service) SourceWorkResult(node, token string, inputs []MemberInput, caller WorkerContext, native NativeTaskInput, parentID, key string) (WorkSourceResult, error) {
	var out WorkSourceResult
	if !validText(key, 128) || !validHex(parentID, 32) {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		a, e := sourceAssignment(tx, node, token, inputs, caller, native, parentID, key, now)
		if e == nil {
			out = sourceResult(a)
		}
		return e
	})
	return out, err
}

// DecideWorkResult records a source validation claim, not server verification.
// It changes no native goal, execution state, steering lease or capacity. Every
// retry is bound to its original result bytes; old decisions remain historical.
func (s *Service) DecideWorkResult(node, token string, inputs []MemberInput, caller WorkerContext, native NativeTaskInput, parentID string, d WorkResultDecision) (WorkSourceResult, error) {
	var out WorkSourceResult
	if err := d.Validate(); err != nil {
		return out, err
	}
	err := s.assignmentUpdate(node, inputs, func(tx *bolt.Tx, now time.Time) error {
		a, err := sourceAssignment(tx, node, token, inputs, caller, native, parentID, d.Key, now)
		if err != nil {
			return err
		}
		view := sourceResult(a)
		if !view.NativeStopped || view.Digest != d.Digest {
			return ErrAssignmentConflict
		}
		if d.Decision == "accept" && (a.State != "completed" || a.ReportedOutcome != "result") {
			return ErrAssignmentConflict
		}
		encoded, _ := json.Marshal([]any{parentID, d})
		hash := digest(encoded)
		key := digest([]byte("source-result\n" + caller.Ref.Key() + "\n" + d.Request))
		prior, exists, err := get[workReceipt](bucket(tx, "work_reports"), key)
		if err != nil {
			return err
		}
		if exists {
			if prior.Hash != hash {
				return ErrAssignmentConflict
			}
			out = sourceResult(prior.Value)
			out.Replayed = true
			return nil
		}
		if bucket(tx, "work_reports").Stats().KeyN >= 8192 {
			return ErrTaskLimit
		}
		a.Acceptance = &WorkAcceptance{Request: d.Request, Digest: d.Digest, Decision: d.Decision, Evidence: d.Evidence, At: now}
		a.Updated = now
		if err = put(bucket(tx, "work_assignments"), a.ID, a); err != nil {
			return err
		}
		if err = put(bucket(tx, "work_reports"), key, workReceipt{Hash: hash, Value: a}); err != nil {
			return err
		}
		out = sourceResult(a)
		return nil
	})
	return out, err
}
