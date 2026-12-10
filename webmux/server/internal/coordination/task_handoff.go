package coordination

import (
	"encoding/json"
	"math"
	"path"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	bolt "go.etcd.io/bbolt"
)

// TaskHandoff is retained in the original task's transaction. Neither lease
// expiry nor a native daemon restart removes this freeze. The original task
// specification, authority, goal and scope remain the canonical identity.
// These primitives are not an externally supplied stop/completion API: callers
// must be trusted migration adapters with independently verified evidence.
type TaskHandoff struct {
	DestinationRoute HandoffSourceRoute           `json:"destination_route,omitzero"`
	AcceptancePolicy string                       `json:"acceptance_policy_sha256,omitempty"`
	Result           *HandoffResult               `json:"result,omitempty"`
	Acceptance       *HandoffAcceptance           `json:"acceptance,omitempty"`
	Continuation     *HandoffContinuation         `json:"continuation,omitempty"`
	ID               string                       `json:"id"`
	State            string                       `json:"state"`
	Fence            uint64                       `json:"fence"`
	Source           Ref                          `json:"source"`
	Destination      Ref                          `json:"destination"`
	Domain           executiondomain.Identity     `json:"execution_domain"`
	Checkpoint       string                       `json:"checkpoint_sha256,omitempty"`
	GoalAccounting   string                       `json:"goal_accounting_sha256,omitempty"`
	Stop             *executiondomain.StopReceipt `json:"source_stop,omitempty"`
	Created          time.Time                    `json:"created_at"`
	Updated          time.Time                    `json:"updated_at"`
}

// ValidHandoffFence separates the immutable execution receipt generation from
// the monotonically increasing reviewer-control fence. Only an admitted
// continuation may have subsequent reviewer generations; source capture/start
// cannot acquire that authority by changing a counter.
func (task CoordinatorTask) ValidHandoffFence() bool {
	h := task.Handoff
	if h == nil || h.Fence == 0 || task.Fence < h.Fence {
		return false
	}
	if task.Fence == h.Fence {
		return true
	}
	return h.Continuation != nil && h.Stop != nil && task.Custodian == h.Continuation.Ref && (h.State == "destination-running" || h.State == "result-ready" || h.State == "complete")
}

// HandoffBegin is internal adapter input. Command is the existing exact native
// task's revision and live steering lease; it cannot authorize a different job.
// Owner migration policy must be checked by the controller before calling this.
// No HTTP/model handler may directly decode this type as verification evidence.
type HandoffBegin struct {
	DestinationRoute HandoffSourceRoute `json:"destination_route,omitzero"`
	AcceptancePolicy string             `json:"acceptance_policy_sha256,omitempty"`
	Command          TaskCommand
	ID               string
	Destination      Ref
	Domain           executiondomain.Identity
}

func validHandoffDomain(id executiondomain.Identity) bool {
	nonce := strings.TrimSuffix(strings.TrimPrefix(id.Unit, "webmux-work-"), ".service")
	return id.Unit == "webmux-work-"+nonce+".service" && validHex(nonce, 16) && validHex(id.Invocation, 16) && validText(id.Boot, 64) && validText(id.Group, 4096) && strings.HasPrefix(id.Group, "/") && path.Clean(id.Group) == id.Group && path.Base(id.Group) == id.Unit && id.Device != 0 && id.Inode != 0
}

// BeginNativeHandoff durably freezes ordinary steering/resume before the first
// native side effect. A replay returns metadata but never another once permit.
// Existing uncertain dispatches must reconcile first, so a pending native send
// cannot race this freeze. It does not claim the source has stopped.
func (s *Service) BeginNativeHandoff(node, owner string, observed NativeTaskInput, in HandoffBegin) (TaskResult, error) {
	var result TaskResult
	c := in.Command
	if (in.DestinationRoute != (HandoffSourceRoute{}) && (!in.DestinationRoute.Valid() || in.DestinationRoute.Node != in.Destination.Node || in.DestinationRoute.Owner != in.Destination.Owner)) || (in.AcceptancePolicy != "" && !validHex(in.AcceptancePolicy, 32)) || !validText(owner, 256) || c.Action != "handoff" || c.Record != "" || c.Spec != nil || c.Dispatch != nil || c.Seconds != 0 || !validText(c.ID, 128) || len(c.ID) < 8 || !validHex(c.Task, 32) || !ValidProjectSelector(c.Project) || !validHolder(c.Holder) || !validHex(c.Lease, 32) || c.Fence == 0 || !validText(in.ID, 128) || !validRef(in.Destination) || in.Destination.Owner != owner || in.Destination.Node == node || !validHandoffDomain(in.Domain) {
		return result, ErrInvalid
	}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		task, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), c.Task)
		if err != nil {
			return err
		}
		if !ok || task.Owner != owner || task.Authority != node || task.Project != c.Project || task.Spec.Runtime != "codex" || task.Spec.ScopeKind != "" || observed.Project == nil || !validBinding(observed.Project) || observed.Project.Source != "verified-git" || !nativeTaskSubject(observed, task.Spec, owner, node, c.Project) {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, c.Project); err != nil {
			return err
		}
		raw, _ := json.Marshal(in)
		key := digest([]byte(owner + "\nhandoff-begin:" + c.ID))
		prior, exists, err := get[taskReceipt](bucket(tx, "task_requests"), key)
		if err != nil {
			return err
		}
		if exists {
			if prior.Hash != digest(raw) {
				return ErrTaskConflict
			}
			result = TaskResult{Status: "handoff-retained", Task: task}
			return nil
		}
		if err = s.admitTaskBackend(tx, task, observed.Project, "task-handoff"); err != nil {
			return err
		}
		if task.Revision != c.Revision || task.Custodian != task.Spec.Original {
			return ErrTaskConflict
		}
		if task.Handoff != nil || task.Pending != nil {
			return ErrTaskBusy
		}
		if err = checkHandoffAssignments(tx, task); err != nil {
			return err
		}
		if !liveTaskLease(task, c, string(bucket(tx, "meta").Get([]byte("history_epoch"))), now) {
			return ErrTaskFence
		}
		if s.AdmissionGate != nil {
			if err = retainTaskBackendProject(tx, task, observed.Project); err != nil {
				return err
			}
		}
		if task.Fence == math.MaxUint64 || task.Revision == math.MaxUint64 {
			return ErrTaskLimit
		}
		task.Fence++
		task.Revision++
		task.Lease = nil
		task.Updated = now
		task.ExecutionState = "handoff pending; source custody retained and ordinary steering frozen"
		task.Handoff = &TaskHandoff{DestinationRoute: in.DestinationRoute, AcceptancePolicy: in.AcceptancePolicy, ID: in.ID, State: "checkpoint-pending", Fence: task.Fence, Source: task.Custodian, Destination: in.Destination, Domain: in.Domain, Created: now, Updated: now}
		result = TaskResult{Status: "checkpoint-once", Task: task}
		return saveHandoff(tx, owner, key, digest(raw), c.ID, "handoff-checkpoint-pending", result, now)
	})
	return result, err
}

// A source cgroup does not contain work already dispatched to another worker
// or host. Keep those assignments in place; do not call their absence from the
// local native command list a verified stop. New proposals/admissions check the
// same task freeze in their own transactions.
func checkHandoffAssignments(tx *bolt.Tx, task CoordinatorTask) error {
	if err := assignmentTables(tx); err != nil {
		return err
	}
	return bucket(tx, "work_assignments").ForEach(func(_, raw []byte) error {
		var a WorkAssignment
		if err := json.Unmarshal(raw, &a); err != nil {
			return err
		}
		bound := a.Native != nil && a.Native.Runtime == task.Spec.Runtime && a.Native.Session == task.Spec.NativeSession && a.Native.Task == task.Spec.NativeTask && a.Native.Instance == task.Spec.NativeIncarnation
		if a.Owner == task.Owner && holdsCapacity(a) && (a.Spec.Parent == task.ID || bound) {
			return ErrTaskBusy
		}
		return nil
	})
}

// HandoffCheckpoint is the sealed checkpoint's identity plus the separately
// stored original goal/budget/usage linkage. Native rollout import alone omits
// that goal. The adapter must quiesce the job and verify its workspace/context
// snapshot before supplying these digests; this ledger does not inspect files.
type HandoffCheckpoint struct {
	Request        string
	Task           string
	ID             string
	Revision       uint64
	Fence          uint64
	Checkpoint     string
	GoalAccounting string
}

// RecordHandoffCheckpoint persists the checkpoint binding before allowing one
// source-domain stop attempt. Replayed requests do not authorize another stop.
func (s *Service) RecordHandoffCheckpoint(node, owner string, in HandoffCheckpoint) (TaskResult, error) {
	if !validHex(in.Checkpoint, 32) || !validHex(in.GoalAccounting, 32) {
		return TaskResult{}, ErrInvalid
	}
	return s.handoffTransition(node, owner, in.Task, in.Request, in.ID, in.Revision, in.Fence, in, "checkpoint-pending", func(task *CoordinatorTask) (string, error) {
		task.Handoff.Checkpoint = in.Checkpoint
		task.Handoff.GoalAccounting = in.GoalAccounting
		task.Handoff.State = "stop-pending"
		return "stop-once", nil
	})
}

// HandoffStop is an internal proof recorded by the source supervisor. It must
// match the domain pinned before any stop and the exact retained checkpoint.
type HandoffStop struct {
	Request    string
	Task       string
	ID         string
	Revision   uint64
	Fence      uint64
	Checkpoint string
	Receipt    executiondomain.StopReceipt
}

// RecordHandoffStop never transfers custody or starts destination work. A lost
// stop response, terminal disconnection, missing process or expired lease cannot
// produce the required supervisor receipt.
func (s *Service) RecordHandoffStop(node, owner string, in HandoffStop) (TaskResult, error) {
	if !validHex(in.Checkpoint, 32) || !in.Receipt.Frozen || in.Receipt.VerifiedAt.IsZero() || (in.Receipt.Verification != "pinned-cgroup-empty-after-manager-stop" && in.Receipt.Verification != "pinned-cgroup-removed-after-manager-stop") {
		return TaskResult{}, ErrInvalid
	}
	return s.handoffTransition(node, owner, in.Task, in.Request, in.ID, in.Revision, in.Fence, in, "stop-pending", func(task *CoordinatorTask) (string, error) {
		h := task.Handoff
		if h.Checkpoint != in.Checkpoint || h.Domain != in.Receipt.Source || in.Receipt.VerifiedAt.Before(h.Updated) || in.Receipt.VerifiedAt.After(s.Now().Add(time.Minute)) {
			return "", ErrTaskConflict
		}
		h.Stop = &in.Receipt
		h.State = "source-stopped"
		task.ExecutionState = "source stop verified; source custody retained pending destination readiness"
		return "source-stopped", nil
	})
}

func (s *Service) handoffTransition(node, owner, id, request, handoff string, revision, fence uint64, input any, expected string, apply func(*CoordinatorTask) (string, error)) (TaskResult, error) {
	var result TaskResult
	if !validText(owner, 256) || !validHex(id, 32) || !validText(request, 128) || len(request) < 8 || !validText(handoff, 128) || revision == 0 || fence == 0 {
		return result, ErrInvalid
	}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		task, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), id)
		if err != nil {
			return err
		}
		if !ok || task.Owner != owner || task.Authority != node {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, task.Project); err != nil {
			return err
		}
		raw, _ := json.Marshal(input)
		key := digest([]byte(owner + "\nhandoff-transition:" + request))
		prior, exists, err := get[taskReceipt](bucket(tx, "task_requests"), key)
		if err != nil {
			return err
		}
		if exists {
			if prior.Hash != digest(raw) {
				return ErrTaskConflict
			}
			result = TaskResult{Status: "handoff-retained", Task: task}
			return nil
		}
		if task.Revision != revision || task.Handoff == nil || task.Handoff.ID != handoff || task.Handoff.Fence != fence || !task.ValidHandoffFence() || task.Handoff.State != expected {
			return ErrTaskConflict
		}
		if task.Revision == math.MaxUint64 {
			return ErrTaskLimit
		}
		// Leaving destination-ready grants execution custody. Other source
		// transitions record evidence for custody that was already retained.
		if expected == "destination-ready" {
			if err = s.admitTaskBackend(tx, task, nil, "migration-start"); err != nil {
				return err
			}
		}
		status, err := apply(&task)
		if err != nil {
			return err
		}
		task.Revision++
		task.Updated = now
		task.Handoff.Updated = now
		result = TaskResult{Status: status, Task: task}
		return saveHandoff(tx, owner, key, digest(raw), request, "handoff-"+task.Handoff.State, result, now)
	})
	return result, err
}

func saveHandoff(tx *bolt.Tx, owner, key, hash, request, kind string, result TaskResult, now time.Time) error {
	// Older servers must refuse this task ledger, rather than decoding away an
	// unknown freeze field and resuming the original worker after rollback.
	if err := bucket(tx, "meta").Put([]byte("task_schema"), []byte("2")); err != nil {
		return err
	}
	events, requests := bucket(tx, "task_events"), bucket(tx, "task_requests")
	if events.Stats().KeyN >= 8192 || requests.Stats().KeyN >= 16384 {
		return ErrTaskLimit
	}
	seq, err := events.NextSequence()
	if err != nil {
		return err
	}
	task := result.Task
	if err = put(events, string(sequence(seq)), TaskEvent{Sequence: seq, At: now, Owner: owner, Project: task.Project, Task: task.ID, Request: request, Kind: kind, Fence: task.Fence}); err != nil {
		return err
	}
	if err = put(bucket(tx, "tasks"), task.ID, task); err != nil {
		return err
	}
	return put(requests, key, taskReceipt{Hash: hash, Result: result})
}
