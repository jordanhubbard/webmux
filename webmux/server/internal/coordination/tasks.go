package coordination

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

const TaskContract = "webmux-coordinator-task/v1"

var (
	ErrTaskAuthority = errors.New("no matching explicit task authority; observation remains available")
	ErrTaskConflict  = errors.New("task scope, custody or request identity conflicts with retained state")
	ErrTaskBusy      = errors.New("task has another steering owner or an unresolved dispatch")
	ErrTaskFence     = errors.New("steering lease is expired, superseded or belongs to another reviewer")
	ErrTaskLimit     = errors.New("task history is full; archive it before further coordination")
)
var taskBuckets = []string{"task_authorities", "tasks", "task_requests", "task_events", "task_dispatches", "task_origins"}

// A pin is installed by the authenticated administrator, never inferred from
// discovery, connectivity or a model response. Pins cannot be silently changed:
// authority migration needs a separately verified old-authority stop boundary.
type TaskAuthority struct {
	Owner   string    `json:"owner"`
	Project string    `json:"project_id"`
	Node    string    `json:"authority_node_id"`
	Pinned  time.Time `json:"pinned_at"`
}
type TaskSpec struct {
	ScopeKind         string   `json:"scope_kind,omitempty"`
	Key               string   `json:"key"`
	Scope             string   `json:"scope"`
	Original          Ref      `json:"original"`
	ExecutionHost     string   `json:"execution_host"`
	Transport         string   `json:"transport"`
	NativeIncarnation string   `json:"native_incarnation"`
	Runtime           string   `json:"runtime"`
	NativeSession     string   `json:"native_session_id"`
	NativeTask        string   `json:"native_task_id"`
	NativeRevision    string   `json:"native_task_revision"`
	Requirements      []string `json:"requirements"`
}
type SteeringHolder struct {
	Node     string `json:"node_id"`
	Instance string `json:"instance"`
}
type SteeringLease struct {
	ID      string         `json:"id"`
	Epoch   string         `json:"history_epoch"`
	Fence   uint64         `json:"fence"`
	Holder  SteeringHolder `json:"holder"`
	Expires time.Time      `json:"expires_at"`
}

// GoalResumeIntent is the exact status-only native operation, retained before
// dispatch. Its digest includes the original budget and task incarnation.
type GoalResumeIntent struct {
	PausedTurnID    string `json:"paused_turn_id,omitempty"`
	ThreadID        string `json:"thread_id"`
	GoalID          string `json:"goal_id"`
	Revision        string `json:"revision"`
	NativeInstance  string `json:"native_instance"`
	ObjectiveSHA256 string `json:"objective_sha256"`
	TokenBudget     *int64 `json:"token_budget"`
}

func (i GoalResumeIntent) Digest() string { b, _ := json.Marshal(i); return digest(b) }
func (i GoalResumeIntent) valid() bool {
	return (i.PausedTurnID == "" || validText(i.PausedTurnID, 192)) && validText(i.ThreadID, 192) && strings.HasPrefix(i.GoalID, "goal:") && validText(i.GoalID, 192) && validHex(i.Revision, 32) && validHex(i.NativeInstance, 32) && validHex(i.ObjectiveSHA256, 32) && (i.TokenBudget == nil || *i.TokenBudget >= 0)
}

type TaskDispatch struct {
	Pi                  *PiAdviceBinding       `json:"pi_advice,omitempty"`
	OpenCode            *OpenCodeAdviceBinding `json:"opencode_advice,omitempty"`
	GoalResume          *GoalResumeIntent      `json:"goal_resume,omitempty"`
	NativeSenderPID     int                    `json:"native_sender_pid,omitempty"`
	NativeSenderStart   string                 `json:"native_sender_start,omitempty"`
	AdviceText          string                 `json:"advice_text,omitempty"`
	NativeTurn          string                 `json:"native_turn_id,omitempty"`
	ID                  string                 `json:"id"`
	BeginRequest        string                 `json:"begin_request,omitempty"`
	Action              string                 `json:"action"`
	InputDigest         string                 `json:"input_sha256"`
	Target              Ref                    `json:"target"`
	Fence               uint64                 `json:"fence"`
	State               string                 `json:"state"`
	NativeReceiptDigest string                 `json:"native_receipt_sha256,omitempty"`
	OpenCodeStep        string                 `json:"opencode_step,omitempty"`
	OpenCodeStepDigest  string                 `json:"opencode_step_sha256,omitempty"`
	Receipt             string                 `json:"receipt,omitempty"`
	Updated             time.Time              `json:"updated_at"`
}
type CoordinatorTask struct {
	Contract  string   `json:"contract"`
	ID        string   `json:"id"`
	Owner     string   `json:"owner"`
	Project   string   `json:"project_id"`
	Authority string   `json:"authority_node_id"`
	Spec      TaskSpec `json:"spec"`
	// Execution custody is independent of the review lease. No lease timeout
	// changes Custodian or makes the original task available for duplicate work.
	Custodian      Ref            `json:"custodian"`
	ExecutionState string         `json:"execution_state"`
	Revision       uint64         `json:"revision"`
	Fence          uint64         `json:"fence"`
	Lease          *SteeringLease `json:"steering_lease,omitempty"`
	Pending        *TaskDispatch  `json:"pending_dispatch,omitempty"`
	// UnresolvedAdvice retains earlier Claude conversation inputs whose native
	// delivery is unknown. They never authorize replay or execution transfer.
	UnresolvedAdvice []TaskDispatch `json:"unresolved_advice,omitempty"`
	Handoff          *TaskHandoff   `json:"handoff,omitempty"`
	Created          time.Time      `json:"created_at"`
	Updated          time.Time      `json:"updated_at"`
}
type TaskCommand struct {
	ID       string         `json:"request_id"`
	Record   string         `json:"dispatch_id,omitempty"`
	Action   string         `json:"action"`
	Project  string         `json:"project_id"`
	Task     string         `json:"task_id,omitempty"`
	Spec     *TaskSpec      `json:"spec,omitempty"`
	Revision uint64         `json:"revision,omitempty"`
	Holder   SteeringHolder `json:"holder"`
	Lease    string         `json:"lease_id,omitempty"`
	Fence    uint64         `json:"fence,omitempty"`
	Seconds  int            `json:"lease_seconds,omitempty"`
	Dispatch *TaskDispatch  `json:"dispatch,omitempty"`
}
type TaskResult struct {
	Status string          `json:"status"`
	Task   CoordinatorTask `json:"task"`
}
type taskReceipt struct {
	Hash   string     `json:"hash"`
	Result TaskResult `json:"result"`
	Code   string     `json:"error_code,omitempty"`
}
type TaskEvent struct {
	Sequence uint64    `json:"sequence"`
	At       time.Time `json:"at"`
	Owner    string    `json:"owner"`
	Project  string    `json:"project_id"`
	Task     string    `json:"task_id"`
	Request  string    `json:"request_id"`
	Kind     string    `json:"kind"`
	Fence    uint64    `json:"fence"`
}

func taskScope(owner, project string) string { return digest([]byte(owner + "\n" + project)) }
func taskID(owner, project, key string) string {
	return digest([]byte(owner + "\n" + project + "\n" + key))
}
func taskTables(tx *bolt.Tx) error {
	meta := bucket(tx, "meta")
	version := string(meta.Get([]byte("task_schema")))
	if version != "" && version != "1" && version != "2" {
		return errors.New("unsupported task ledger schema")
	}
	for _, name := range taskBuckets {
		present := bucket(tx, name) != nil
		if version != "" && !present {
			return errors.New("missing retained task ledger bucket")
		}
		if version == "" && present {
			return errors.New("unversioned task ledger bucket")
		}
	}
	if version == "" {
		for _, name := range taskBuckets {
			if _, err := tx.CreateBucket([]byte(name)); err != nil {
				return err
			}
		}
		return meta.Put([]byte("task_schema"), []byte("1"))
	}
	return nil
}
func (s *Service) taskUpdate(node string, fn func(*bolt.Tx, time.Time) error) error {
	db, err := s.database()
	if err != nil {
		return err
	}
	return db.Update(func(tx *bolt.Tx) error {
		if err := initialize(tx, node, s.Now()); err != nil {
			return err
		}
		now, err := authorityTime(tx, s.Now())
		if err != nil {
			return err
		}
		if !enabled(tx) {
			return ErrDisabled
		}
		if err = taskTables(tx); err != nil {
			return err
		}
		return fn(tx, now)
	})
}
func (s *Service) PinTaskAuthority(node, owner, project, authority string) (TaskAuthority, error) {
	var pin TaskAuthority
	if !validText(owner, 256) || !ValidProjectSelector(project) || !validHex(authority, 16) {
		return pin, ErrInvalid
	}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		b := bucket(tx, "task_authorities")
		prior, exists, err := get[TaskAuthority](b, taskScope(owner, project))
		if err != nil {
			return err
		}
		if exists {
			if prior.Node != authority {
				return ErrTaskConflict
			}
			pin = prior
			return nil
		}
		if b.Stats().KeyN >= 1024 {
			return ErrTaskLimit
		}
		pin = TaskAuthority{Owner: owner, Project: project, Node: authority, Pinned: now}
		return put(b, taskScope(owner, project), pin)
	})
	return pin, err
}
func checkTaskAuthority(tx *bolt.Tx, node, owner, project string) error {
	pin, ok, err := get[TaskAuthority](bucket(tx, "task_authorities"), taskScope(owner, project))
	if err != nil {
		return err
	}
	if !ok || pin.Owner != owner || pin.Project != project || pin.Node != node {
		return ErrTaskAuthority
	}
	return nil
}

const taskBackendProjects = "task_backend_projects"

// Native tasks may have no broker member. Retain the verified project used
// for admission privately so the send fence can check policy without calling
// back into a provider that is waiting for the permit.
func retainTaskBackendProject(tx *bolt.Tx, task CoordinatorTask, project *Binding) error {
	if project == nil || project.ID != task.Project || !validBinding(project) {
		return nil
	}
	b, err := tx.CreateBucketIfNotExists([]byte(taskBackendProjects))
	if err != nil {
		return err
	}
	return put(b, task.ID, *project)
}

func retainedTaskBackendProject(tx *bolt.Tx, task CoordinatorTask) (*Binding, error) {
	b := bucket(tx, taskBackendProjects)
	if b == nil {
		return nil, nil
	}
	project, found, err := get[Binding](b, task.ID)
	if err != nil || !found {
		return nil, err
	}
	if project.ID != task.Project || !validBinding(&project) {
		return nil, ErrTaskConflict
	}
	return &project, nil
}

func (s *Service) admitTaskBackend(tx *bolt.Tx, task CoordinatorTask, observed *Binding, action string) error {
	if s.AdmissionGate == nil {
		return nil
	}
	if observed != nil {
		if observed.ID != task.Project || !validBinding(observed) {
			return ErrUnauthorized
		}
		return s.admit(task.Owner, observed, action)
	}
	member, current, err := get[Member](bucket(tx, "members"), task.Spec.Original.Key())
	if err != nil {
		return err
	}
	if current && member.Present && member.Revoked == nil {
		if member.Ref != task.Spec.Original || projectID(member) != task.Project {
			return s.admit(task.Owner, nil, action)
		}
		return s.admit(task.Owner, member.Project, action)
	}
	project, err := retainedTaskBackendProject(tx, task)
	if err != nil {
		return err
	}
	return s.admit(task.Owner, project, action)
}

func (s *Service) admitTaskCommand(tx *bolt.Tx, node, owner string, native *NativeTaskInput, continued bool, c TaskCommand) error {
	if s.AdmissionGate == nil {
		return nil
	}
	var observed *Binding
	if native != nil && !continued {
		observed = native.Project
	}
	task := CoordinatorTask{Owner: owner, Project: c.Project}
	if c.Spec != nil {
		task.Spec = *c.Spec
		task.ID = taskID(owner, c.Project, c.Spec.Key)
	} else {
		var found bool
		var err error
		task, found, err = get[CoordinatorTask](bucket(tx, "tasks"), c.Task)
		if err != nil {
			return err
		}
		if !found || task.Authority != node || task.Owner != owner || task.Project != c.Project {
			return ErrUnauthorized
		}
	}
	return s.admitTaskBackend(tx, task, observed, "task-"+c.Action)
}

func validTaskSpec(spec TaskSpec) bool {
	if spec.ScopeKind != "" && spec.ScopeKind != "conversation_advice" {
		return false
	}
	if spec.ScopeKind == "conversation_advice" && (!(spec.Transport == "native-claude-advice" && spec.Runtime == "claude" || spec.Transport == "native-pi-advice" && spec.Runtime == "pi" || spec.Transport == "native-opencode-advice" && spec.Runtime == "opencode") || spec.NativeTask != "conversation:"+spec.NativeSession+":"+spec.NativeIncarnation) {
		return false
	}
	if (spec.Transport == "native-claude-advice" || spec.Transport == "native-pi-advice" || spec.Transport == "native-opencode-advice") && spec.ScopeKind != "conversation_advice" {
		return false
	}
	if !validText(spec.Key, 256) || (len(spec.Scope) == 0 || len(spec.Scope) > 4096 || !utf8.ValidString(spec.Scope) || strings.ContainsFunc(spec.Scope, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\t' && c != '\r' })) || !validRef(spec.Original) || !validText(spec.ExecutionHost, 1024) || !validText(spec.Transport, 64) || !validHex(spec.NativeIncarnation, 32) || !validText(spec.Runtime, 64) || !validText(spec.NativeSession, 256) || !validText(spec.NativeTask, 256) || !validText(spec.NativeRevision, 256) || len(spec.Requirements) > 32 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range spec.Requirements {
		if !validText(r, 128) || seen[r] {
			return false
		}
		seen[r] = true
	}
	return true
}
func validHolder(h SteeringHolder) bool { return validHex(h.Node, 16) && validText(h.Instance, 128) }
func validTaskCommand(c TaskCommand) bool {
	if !validText(c.ID, 128) || len(c.ID) < 8 || !ValidProjectSelector(c.Project) {
		return false
	}
	switch c.Action {
	case "register":
		return c.Record == "" && c.Spec != nil && validTaskSpec(*c.Spec) && c.Task == "" && c.Revision == 0 && c.Fence == 0 && c.Lease == "" && c.Dispatch == nil && c.Seconds == 0 && c.Holder == (SteeringHolder{})
	case "acquire":
		return c.Record == "" && validHex(c.Task, 32) && validHolder(c.Holder) && c.Seconds >= 15 && c.Seconds <= 120 && c.Fence == 0 && c.Lease == "" && c.Dispatch == nil && c.Spec == nil
	case "renew":
		return c.Record == "" && validHex(c.Task, 32) && validHolder(c.Holder) && c.Seconds >= 15 && c.Seconds <= 120 && validHex(c.Lease, 32) && c.Fence > 0 && c.Spec == nil && c.Dispatch == nil
	case "prepare":
		return c.Record == "" && validHex(c.Task, 32) && validHolder(c.Holder) && validHex(c.Lease, 32) && c.Fence > 0 && c.Dispatch != nil && validText(c.Dispatch.ID, 128) && validHex(c.Dispatch.InputDigest, 32) && (c.Dispatch.Action == "steer" && c.Dispatch.GoalResume == nil || c.Dispatch.Action == "resume_goal" && c.Dispatch.GoalResume != nil && c.Dispatch.GoalResume.valid() && c.Dispatch.NativeTurn == "" && c.Dispatch.InputDigest == c.Dispatch.GoalResume.Digest()) && (c.Dispatch.NativeTurn == "" || validText(c.Dispatch.NativeTurn, 192)) && validAdviceDispatch(*c.Dispatch) && validRef(c.Dispatch.Target) && c.Spec == nil && c.Seconds == 0 && c.Dispatch.State == "" && c.Dispatch.Receipt == "" && c.Dispatch.Fence == 0 && c.Dispatch.Updated.IsZero() && c.Dispatch.BeginRequest == "" && c.Dispatch.NativeReceiptDigest == "" && c.Dispatch.OpenCodeStep == "" && c.Dispatch.OpenCodeStepDigest == ""
	case "begin-dispatch":
		return validText(c.Record, 128) && validHex(c.Task, 32) && validHolder(c.Holder) && validHex(c.Lease, 32) && c.Fence > 0 && c.Spec == nil && c.Dispatch == nil && c.Seconds == 0
	}
	return false
}
func liveTaskLease(t CoordinatorTask, c TaskCommand, epoch string, now time.Time) bool {
	return t.Lease != nil && t.Lease.ID == c.Lease && t.Lease.Fence == c.Fence && t.Fence == c.Fence && t.Lease.Holder == c.Holder && t.Lease.Epoch == epoch && now.Before(t.Lease.Expires)
}

// ExecuteTask changes only metadata. Callers must derive inputs from the broker
// and native task identities from an authorized adapter before registering them.
// No command here can spawn work, replace execution custody or assert completion.
func (s *Service) ExecuteTask(node, owner string, inputs []MemberInput, c TaskCommand) (TaskResult, error) {
	return s.executeTask(node, owner, inputs, nil, c, nil)
}

// NativeTaskInput is a fresh trusted adapter observation, never an agent body.
type NativeTaskInput struct {
	ScopeKind string
	MemberInput
	Runtime           string
	NativeSession     string
	NativeTask        string
	NativeRevision    string
	NativeIncarnation string
}

// ExecuteNativeTask accepts a fresh subject supplied by a trusted native
// adapter. It never inserts that subject into (or withdraws) broker membership.
// No external request/model may construct this proof from a CWD or task title.
func (s *Service) ExecuteNativeTask(node, owner string, subject NativeTaskInput, c TaskCommand) (TaskResult, error) {
	if !validRef(subject.Ref) || subject.Ref.Node != node || subject.Ref.Owner != owner || !subject.Active || !nativeTransport(subject.Transport) || !validText(subject.ExecutionHost, 1024) || !nativeSteeringProject(subject) || subject.Project.ID != c.Project {
		return TaskResult{}, ErrUnauthorized
	}
	return s.executeTask(node, owner, nil, &subject, c, nil)
}

func (s *Service) executeTask(node, owner string, inputs []MemberInput, native *NativeTaskInput, c TaskCommand, continuation *HandoffNativeObservation) (TaskResult, error) {
	var out TaskResult
	var admitted error
	if !validText(owner, 256) || !validTaskCommand(c) {
		return out, ErrInvalid
	}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		if err := checkTaskAuthority(tx, node, owner, c.Project); err != nil {
			return err
		}
		subjectNode := node
		subjectSpec := func(task CoordinatorTask) TaskSpec { return task.Spec }
		if continuation != nil {
			task, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), c.Task)
			if err != nil {
				return err
			}
			if !ok || task.Owner != owner || task.Authority != node || task.Project != c.Project {
				return ErrUnauthorized
			}
			input, err := continuationSteeringInput(task, *continuation, c, now)
			if err != nil {
				return err
			}
			native = &input
			subjectNode = task.Custodian.Node
			subjectSpec = func(task CoordinatorTask) TaskSpec { spec, _ := task.continuationSteeringSpec(); return spec }
		}
		if native != nil && native.Ref.Node == node && native.Project != nil {
			if _, err := managedSteeringProject(tx, owner, native.Runtime, native.NativeSession, native.Project.Worktree, native.Project); err != nil {
				return err
			}
		}
		if native == nil {
			if err := syncMembers(tx, node, inputs, now); err != nil {
				return err
			}
		}
		if native == nil {
			if c.Spec != nil && nativeTransport(c.Spec.Transport) {
				return ErrUnauthorized
			}
			if c.Task != "" {
				task, ok, e := get[CoordinatorTask](bucket(tx, "tasks"), c.Task)
				if e != nil {
					return e
				}
				if ok && nativeTransport(task.Spec.Transport) {
					return ErrUnauthorized
				}
			}
		}
		if err := s.admitTaskCommand(tx, node, owner, native, continuation != nil, c); err != nil {
			return err
		}
		receiptKey := digest([]byte(owner + "\n" + c.ID))
		raw, _ := json.Marshal(c)
		hash := digest(raw)
		saved, exists, err := get[taskReceipt](bucket(tx, "task_requests"), receiptKey)
		if err != nil {
			return err
		}
		if exists {
			if native != nil {
				var spec TaskSpec
				if c.Spec != nil {
					spec = *c.Spec
				} else {
					task, ok, e := get[CoordinatorTask](bucket(tx, "tasks"), c.Task)
					if e != nil {
						return e
					}
					if !ok {
						return ErrUnauthorized
					}
					spec = subjectSpec(task)
				}
				if !nativeTaskSubject(*native, spec, owner, subjectNode, c.Project) {
					return ErrUnauthorized
				}
			}
			if saved.Hash != hash {
				return ErrTaskConflict
			}
			out = saved.Result
			if saved.Code != "" {
				admitted = taskDenial(saved.Code)
				return nil
			}
			if c.Action == "begin-dispatch" {
				out.Status = "dispatch-uncertain"
			}
			return nil
		}
		transitionErr := func() error {
			tasks := bucket(tx, "tasks")
			var task CoordinatorTask
			var project *Binding
			if c.Action == "register" {
				spec := *c.Spec
				if native != nil {
					if err := checkNativeSteeringRegistration(tx, node, owner, *native); err != nil {
						return err
					}
				}
				member, ok, err := taskSubject(tx, native, spec.Original)
				if err != nil {
					return err
				}
				if !ok || !member.Active || !member.Present || member.Revoked != nil || member.Ref != spec.Original || member.Ref.Owner != owner || member.Ref.Node != node || member.ExecutionHost != spec.ExecutionHost || member.Transport != spec.Transport || projectID(member) != c.Project {
					return ErrUnauthorized
				}
				if native == nil && nativeTransport(spec.Transport) {
					return ErrUnauthorized
				}
				if native != nil && !nativeTaskSubject(*native, spec, owner, subjectNode, c.Project) {
					return ErrUnauthorized
				}
				project = member.Project
				id := taskID(owner, c.Project, spec.Key)
				originKey := digest([]byte(owner + "\n" + c.Project + "\n" + spec.Original.Node + "\n" + spec.Runtime + "\n" + spec.NativeSession + "\n" + spec.NativeTask))
				origins := bucket(tx, "task_origins")
				if prior := origins.Get([]byte(originKey)); prior != nil && string(prior) != id {
					return ErrTaskConflict
				}
				prior, ok, err := get[CoordinatorTask](tasks, id)
				if err != nil {
					return err
				}
				if ok {
					a, _ := json.Marshal(prior.Spec)
					b, _ := json.Marshal(spec)
					if string(a) != string(b) {
						return ErrTaskConflict
					}
					task = prior
					out.Status = "existing"
				} else {
					if tasks.Stats().KeyN >= 1024 {
						return ErrTaskLimit
					}
					if err = origins.Put([]byte(originKey), []byte(id)); err != nil {
						return err
					}
					task = CoordinatorTask{Contract: TaskContract, ID: id, Owner: owner, Project: c.Project, Authority: node, Spec: spec, Custodian: spec.Original, ExecutionState: "observed; execution unconfirmed", Revision: 1, Created: now, Updated: now}
					if spec.ScopeKind == "conversation_advice" {
						task.ExecutionState = "conversation advice only; execution is not controlled"
					}
					out.Status = "registered"
				}
			} else {
				var ok bool
				task, ok, err = get[CoordinatorTask](tasks, c.Task)
				if err != nil {
					return err
				}
				if !ok || task.Owner != owner || task.Project != c.Project || task.Authority != node {
					return ErrUnauthorized
				}
				if native == nil && nativeTransport(task.Spec.Transport) {
					return ErrUnauthorized
				}
				if native != nil && !nativeTaskSubject(*native, subjectSpec(task), owner, subjectNode, c.Project) {
					return ErrUnauthorized
				}
				if task.Revision != c.Revision {
					return ErrTaskConflict
				}
				if task.Handoff != nil && continuation == nil {
					return ErrTaskBusy
				}
				custodian, present, e := taskSubject(tx, native, task.Custodian)
				if e != nil {
					return e
				}
				if !present || !custodian.Present || !custodian.Active || custodian.Revoked != nil || custodian.Ref != task.Custodian || projectID(custodian) != task.Project {
					return ErrUnauthorized
				}
				if continuation == nil {
					project = custodian.Project
				}
				epoch := string(bucket(tx, "meta").Get([]byte("history_epoch")))
				switch c.Action {
				case "acquire":
					if task.Pending != nil && !task.independentAdvicePending() {
						if task.Pending.State != "admitted" || task.Lease == nil || now.Before(task.Lease.Expires) {
							return ErrTaskBusy
						}
						// An unsent intent can be canceled atomically with the new
						// fence. An uncertain native send always requires readback.
						prior := *task.Pending
						prior.State = "canceled-before-dispatch"
						prior.Updated = now
						if err = put(bucket(tx, "task_dispatches"), task.ID+":"+prior.ID, prior); err != nil {
							return err
						}
						task.Pending = nil
					}
					if task.Lease != nil && now.Before(task.Lease.Expires) {
						return ErrTaskBusy
					}
					if task.Fence == math.MaxUint64 {
						return ErrTaskLimit
					}
					task.Fence++
					task.Lease = &SteeringLease{ID: digest([]byte(epoch + "\n" + owner + "\n" + c.ID)), Epoch: epoch, Fence: task.Fence, Holder: c.Holder, Expires: now.Add(time.Duration(c.Seconds) * time.Second)}
					out.Status = "acquired"
				case "renew":
					if !liveTaskLease(task, c, epoch, now) {
						return ErrTaskFence
					}
					task.Lease.Expires = now.Add(time.Duration(c.Seconds) * time.Second)
					out.Status = "renewed"
				case "prepare":
					spec := subjectSpec(task)
					if !liveTaskLease(task, c, epoch, now) {
						return ErrTaskFence
					}
					if task.Pending != nil && !task.independentAdvicePending() {
						return ErrTaskBusy
					}
					if task.Spec.Transport == "native-claude-advice" {
						if len(task.UnresolvedAdvice) >= maxUnresolvedAdvice && task.Pending != nil {
							return ErrTaskLimit
						}
						// A new request ID must not replay the same advisory text.
						// Claude's wire digest also contains that request ID, so compare
						// retained content independently of the transport digest.
						cursor := bucket(tx, "task_dispatches").Cursor()
						prefix := task.ID + ":"
						for k, raw := cursor.Seek([]byte(prefix)); k != nil && strings.HasPrefix(string(k), prefix); k, raw = cursor.Next() {
							var previous TaskDispatch
							if err := json.Unmarshal(raw, &previous); err != nil {
								return err
							}
							if previous.AdviceText == c.Dispatch.AdviceText && (previous.State == "uncertain" || previous.State == "acknowledged") {
								return ErrTaskConflict
							}
						}
					}
					if c.Dispatch.Action == "resume_goal" && (task.Spec.Transport != "native-codex" || task.Spec.Runtime != "codex" || c.Dispatch.GoalResume == nil || c.Dispatch.GoalResume.ThreadID != spec.NativeSession || c.Dispatch.GoalResume.GoalID != spec.NativeTask || c.Dispatch.GoalResume.Revision != spec.NativeRevision || c.Dispatch.GoalResume.NativeInstance != spec.NativeIncarnation) {
						return ErrInvalid
					}
					if task.Spec.Transport == "native-codex" && (c.Dispatch.Action == "steer" && !validText(c.Dispatch.NativeTurn, 192) || c.Dispatch.NativeSenderPID != 0 || c.Dispatch.AdviceText != "" || c.Dispatch.NativeSenderStart != "") {
						return ErrInvalid
					}
					if task.Spec.Transport == "native-claude-advice" && (c.Dispatch.NativeTurn != "" || c.Dispatch.NativeSenderPID <= 1 || c.Dispatch.NativeSenderStart == "" || c.Dispatch.AdviceText == "") {
						return ErrInvalid
					}
					if task.Spec.Transport == "native-opencode-advice" && (c.Dispatch.OpenCode == nil || c.Dispatch.NativeTurn != "" || c.Dispatch.OpenCode.SourceKey() != task.Spec.Key || c.Dispatch.OpenCode.Session != task.Spec.NativeSession) {
						return ErrTaskConflict
					}
					if task.Spec.Transport != "native-opencode-advice" && c.Dispatch.OpenCode != nil {
						return ErrTaskConflict
					}
					if task.Spec.Transport == "native-pi-advice" && (c.Dispatch.Pi == nil || c.Dispatch.NativeTurn != "" || c.Dispatch.Pi.SourceKey() != task.Spec.Key || c.Dispatch.Pi.Session != task.Spec.NativeSession) {
						return ErrInvalid
					}
					if task.Spec.Transport != "native-pi-advice" && c.Dispatch.Pi != nil {
						return ErrInvalid
					}
					if c.Dispatch.Action == "resume_goal" && (c.Dispatch.NativeSenderPID != 0 || c.Dispatch.NativeSenderStart != "" || c.Dispatch.AdviceText != "") {
						return ErrInvalid
					}
					if c.Dispatch.Target != task.Custodian {
						return ErrTaskConflict
					}
					if _, exists, err := get[TaskDispatch](bucket(tx, "task_dispatches"), task.ID+":"+c.Dispatch.ID); err != nil {
						return err
					} else if exists {
						return ErrTaskConflict
					}
					dispatch := *c.Dispatch
					dispatch.Fence = task.Fence
					dispatch.State = "admitted"
					dispatch.Updated = now
					if task.independentAdvicePending() {
						task.UnresolvedAdvice = append(task.UnresolvedAdvice, *task.Pending)
					}
					task.Pending = &dispatch
					out.Status = "admitted"
				case "begin-dispatch":
					if !liveTaskLease(task, c, epoch, now) {
						return ErrTaskFence
					}
					if task.Pending == nil || task.Pending.State != "admitted" || task.Pending.Fence != task.Fence || task.Pending.ID != c.Record {
						return ErrTaskConflict
					}
					// Persist the point of possible effect before external I/O. A restarted
					// dispatcher sees uncertainty and cannot blindly send the intent again.
					task.Pending.BeginRequest = c.ID
					task.Pending.State = "uncertain"
					task.Pending.Updated = now
					out.Status = "dispatch-once"
				}
				if task.Revision == math.MaxUint64 {
					return ErrTaskLimit
				}
				task.Revision++
				task.Updated = now
			}
			if s.AdmissionGate != nil {
				if err = retainTaskBackendProject(tx, task, project); err != nil {
					return err
				}
			}
			if task.Pending != nil {
				if err = put(bucket(tx, "task_dispatches"), task.ID+":"+task.Pending.ID, *task.Pending); err != nil {
					return err
				}
			}
			if err = put(tasks, task.ID, task); err != nil {
				return err
			}
			out.Task = task
			return nil
		}()
		code := taskDenialCode(transitionErr)
		if transitionErr != nil {
			if code == "" {
				return transitionErr
			}
			admitted = transitionErr
			out = TaskResult{Status: code}
		}

		events, requests := bucket(tx, "task_events"), bucket(tx, "task_requests")
		if events.Stats().KeyN >= 8192 || requests.Stats().KeyN >= 16384 {
			return ErrTaskLimit
		}
		sequenceID, err := events.NextSequence()
		if err != nil {
			return err
		}
		if err = put(events, string(sequence(sequenceID)), TaskEvent{Sequence: sequenceID, At: now, Owner: owner, Project: c.Project, Task: out.Task.ID, Request: c.ID, Kind: c.Action + ":" + out.Status, Fence: out.Task.Fence}); err != nil {
			return err
		}
		return put(requests, receiptKey, taskReceipt{Hash: hash, Result: out, Code: code})
	})
	if err == nil {
		err = admitted
	}
	return out, err
}

// CheckTaskDispatch is a read-before-effect fence, not a replay permit. The
// caller must already own the unique successful begin-dispatch operation and
// recheck the actual native target immediately before native admission.
func (s *Service) CheckTaskDispatch(node, owner, taskID string, c TaskCommand) (CoordinatorTask, error) {
	var task CoordinatorTask
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		var ok bool
		var err error
		task, ok, err = get[CoordinatorTask](bucket(tx, "tasks"), taskID)
		if err != nil {
			return err
		}
		if !ok || task.Owner != owner {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, task.Project); err != nil {
			return err
		}
		if task.Handoff != nil && (!task.ValidHandoffFence() || task.Handoff.State != "destination-running" || task.Handoff.Continuation == nil || task.Pending == nil || task.Pending.Target != task.Handoff.Continuation.Ref) {
			return ErrTaskBusy
		}
		if !liveTaskLease(task, c, string(bucket(tx, "meta").Get([]byte("history_epoch"))), now) {
			return ErrTaskFence
		}
		if task.Pending == nil || task.Pending.State != "uncertain" || task.Pending.Fence != c.Fence || task.Revision != c.Revision || task.Pending.ID != c.Record || task.Pending.BeginRequest != c.ID {
			return ErrTaskConflict
		}
		return s.admitTaskBackend(tx, task, nil, "task-dispatch")
	})
	return task, err
}

func taskDenialCode(err error) string {
	switch {
	case errors.Is(err, ErrTaskBusy):
		return "busy"
	case errors.Is(err, ErrTaskConflict):
		return "conflict"
	case errors.Is(err, ErrTaskFence):
		return "stale-fence"
	}
	return ""
}
func taskDenial(code string) error {
	switch code {
	case "busy":
		return ErrTaskBusy
	case "conflict":
		return ErrTaskConflict
	case "stale-fence":
		return ErrTaskFence
	}
	return errors.New("invalid retained task denial")
}

// TaskNativeReceipt is supplied only by a qualified adapter's readback. It is
// deliberately separate from TaskCommand: an operator/model cannot turn an
// admission response or terminal paste into a native acknowledgement.
type TaskNativeReceipt struct {
	NativeTurn     string `json:"native_turn_id,omitempty"`
	Dispatch       string `json:"dispatch_id"`
	Target         Ref    `json:"target"`
	InputDigest    string `json:"input_sha256"`
	Operation      string `json:"native_operation_id"`
	NativeSession  string `json:"native_session_id"`
	NativeTask     string `json:"native_task_id"`
	NativeRevision string `json:"native_task_revision"`
	State          string `json:"state"`
	EvidenceDigest string `json:"evidence_sha256"`
	OpenCodeStep   string `json:"opencode_step,omitempty"`
}

func (s *Service) RecordTaskNativeReceipt(node, owner, id string, evidence TaskNativeReceipt) (CoordinatorTask, error) {
	var task CoordinatorTask
	if !validText(owner, 256) || !validHex(id, 32) || !validText(evidence.Dispatch, 128) || !validRef(evidence.Target) || !validHex(evidence.InputDigest, 32) || !validText(evidence.Operation, 128) || !validHex(evidence.EvidenceDigest, 32) || (evidence.State != "acknowledged" && evidence.State != "failed" && evidence.State != "uncertain") {
		return task, ErrInvalid
	}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		var ok bool
		var err error
		task, ok, err = get[CoordinatorTask](bucket(tx, "tasks"), id)
		if err != nil {
			return err
		}
		if !ok || task.Owner != owner {
			return ErrUnauthorized
		}
		if err = checkTaskAuthority(tx, node, owner, task.Project); err != nil {
			return err
		}
		dispatch, ok, err := get[TaskDispatch](bucket(tx, "task_dispatches"), id+":"+evidence.Dispatch)
		if err != nil {
			return err
		}
		spec := task.Spec
		if task.Handoff != nil {
			var valid bool
			spec, valid = task.continuationSteeringSpec()
			if !valid || dispatch.Target != task.Custodian {
				return ErrTaskConflict
			}
		}
		if !ok || dispatch.NativeTurn != evidence.NativeTurn || dispatch.Target != evidence.Target || dispatch.InputDigest != evidence.InputDigest || evidence.NativeSession != spec.NativeSession || evidence.NativeTask != spec.NativeTask || evidence.NativeRevision != spec.NativeRevision {
			return ErrTaskConflict
		}
		if dispatch.State == evidence.State && dispatch.Receipt == evidence.Operation {
			return nil
		}
		retained := task.uncertainDispatch(dispatch.ID)
		if dispatch.State != "uncertain" || dispatch.BeginRequest == "" || retained == nil || dispatch.Receipt != "" && dispatch.Receipt != evidence.Operation {
			return ErrTaskConflict
		}
		if task.Revision == math.MaxUint64 {
			return ErrTaskLimit
		}
		dispatch.State = evidence.State
		dispatch.Receipt = evidence.Operation
		dispatch.NativeReceiptDigest = evidence.EvidenceDigest
		if evidence.OpenCodeStep != "" {
			if evidence.State != "acknowledged" || dispatch.OpenCode == nil || !validOpenCodeStep(evidence.OpenCodeStep) {
				return ErrInvalid
			}
			dispatch.OpenCodeStep = evidence.OpenCodeStep
			if evidence.OpenCodeStep != "pending" {
				dispatch.OpenCodeStepDigest = evidence.EvidenceDigest
			}
			queue, err := tx.CreateBucketIfNotExists([]byte("opencode_step_queue"))
			if err != nil {
				return err
			}
			if err = queue.Put([]byte(id+":"+dispatch.ID), []byte{1}); err != nil {
				return err
			}
		}
		dispatch.Updated = now
		if task.Pending != nil && task.Pending.ID == dispatch.ID {
			if evidence.State == "uncertain" {
				task.Pending = &dispatch
			} else {
				task.Pending = nil
			}
		} else {
			for i := range task.UnresolvedAdvice {
				if task.UnresolvedAdvice[i].ID == dispatch.ID {
					if evidence.State == "uncertain" {
						task.UnresolvedAdvice[i] = dispatch
					} else {
						task.UnresolvedAdvice = append(task.UnresolvedAdvice[:i], task.UnresolvedAdvice[i+1:]...)
					}
					break
				}
			}
		}
		// This is a steering delivery fact. It never marks the coding task complete
		// or changes native execution custody, even when the reviewer lease expired.
		task.Revision++
		task.Updated = now
		events := bucket(tx, "task_events")
		if events.Stats().KeyN >= 8192 {
			return ErrTaskLimit
		}
		seq, err := events.NextSequence()
		if err != nil {
			return err
		}
		event := TaskEvent{Sequence: seq, At: now, Owner: owner, Project: task.Project, Task: id, Request: evidence.Operation, Kind: "native-steering-" + evidence.State, Fence: dispatch.Fence}
		if err = put(events, string(sequence(seq)), event); err != nil {
			return err
		}
		if err = put(bucket(tx, "task_dispatches"), id+":"+dispatch.ID, dispatch); err != nil {
			return err
		}
		return put(bucket(tx, "tasks"), id, task)
	})
	return task, err
}

type TaskInventory struct {
	Contract      string            `json:"contract"`
	AuthorityTime time.Time         `json:"authority_time"`
	Authorities   []TaskAuthority   `json:"authorities"`
	Tasks         []CoordinatorTask `json:"tasks"`
	Next          string            `json:"next_cursor,omitempty"`
}

func (s *Service) TaskInventory(node, owner, project, cursor string, limit int) (TaskInventory, error) {
	out := TaskInventory{Contract: TaskContract, Authorities: []TaskAuthority{}, Tasks: []CoordinatorTask{}}
	if !validText(owner, 256) || project != "" && !ValidProjectSelector(project) || cursor != "" && !validHex(cursor, 32) || limit < 1 || limit > 100 {
		return out, ErrInvalid
	}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		out.AuthorityTime = now
		if err := bucket(tx, "task_authorities").ForEach(func(_, raw []byte) error {
			var pin TaskAuthority
			if e := json.Unmarshal(raw, &pin); e != nil {
				return e
			}
			if pin.Owner == owner && (project == "" || pin.Project == project) {
				out.Authorities = append(out.Authorities, pin)
			}
			return nil
		}); err != nil {
			return err
		}
		c := bucket(tx, "tasks").Cursor()
		k, v := c.First()
		if cursor != "" {
			k, v = c.Seek([]byte(cursor))
			if string(k) == cursor {
				k, v = c.Next()
			}
		}
		for ; k != nil; k, v = c.Next() {
			var task CoordinatorTask
			if err := json.Unmarshal(v, &task); err != nil {
				return err
			}
			if task.Owner != owner || project != "" && task.Project != project {
				continue
			}
			if len(out.Tasks) == limit {
				out.Next = out.Tasks[len(out.Tasks)-1].ID
				break
			}
			out.Tasks = append(out.Tasks, task)
		}
		return nil
	})
	return out, err
}

func taskSubject(tx *bolt.Tx, native *NativeTaskInput, ref Ref) (Member, bool, error) {
	if native != nil {
		if native.Ref != ref {
			return Member{}, false, nil
		}
		return Member{MemberInput: native.MemberInput, Present: true}, true, nil
	}
	return get[Member](bucket(tx, "members"), ref.Key())
}
func nativeTransport(transport string) bool {
	return transport == "native-codex" || transport == "native-claude-advice" || transport == "native-pi-advice" || transport == "native-opencode-advice"
}
func validAdviceDispatch(d TaskDispatch) bool {
	if d.OpenCode != nil {
		return d.Pi == nil && d.OpenCode.Valid() && d.Action == "steer" && d.NativeTurn == "" && d.GoalResume == nil && d.NativeSenderPID == 0 && d.NativeSenderStart == "" && len(d.AdviceText) > 0 && len(d.AdviceText) <= 4096 && utf8.ValidString(d.AdviceText) && !strings.ContainsAny(d.AdviceText, "\x00\x1b") && d.InputDigest == digest([]byte(d.AdviceText))
	}

	if d.Pi != nil {
		return d.Pi.Valid() && d.Action == "steer" && d.NativeTurn == "" && d.GoalResume == nil && d.NativeSenderPID == 0 && d.NativeSenderStart == "" && len(d.AdviceText) > 0 && len(d.AdviceText) <= 4096 && utf8.ValidString(d.AdviceText) && !strings.ContainsAny(d.AdviceText, "\x00\x1b") && d.InputDigest == digest([]byte(d.AdviceText))
	}
	if d.NativeSenderPID == 0 && d.NativeSenderStart == "" && d.AdviceText == "" {
		return true
	}
	return d.NativeSenderPID > 1 && validText(d.NativeSenderStart, 128) && len(d.AdviceText) > 0 && len(d.AdviceText) <= 4096 && utf8.ValidString(d.AdviceText) && !strings.ContainsAny(d.AdviceText, "\x00\x1b")
}
func nativeTaskSubject(input NativeTaskInput, spec TaskSpec, owner, node, project string) bool {
	kindOK := spec.Transport == "native-codex" && spec.Runtime == "codex" && spec.ScopeKind == "" ||
		spec.Transport == "native-claude-advice" && spec.Runtime == "claude" && spec.ScopeKind == "conversation_advice" ||
		spec.Transport == "native-pi-advice" && spec.Runtime == "pi" && spec.ScopeKind == "conversation_advice" ||
		spec.Transport == "native-opencode-advice" && spec.Runtime == "opencode" && spec.ScopeKind == "conversation_advice"

	return kindOK && input.ScopeKind == spec.ScopeKind && input.Runtime == spec.Runtime && input.NativeSession == spec.NativeSession && input.NativeTask == spec.NativeTask && input.NativeRevision == spec.NativeRevision && input.NativeIncarnation == spec.NativeIncarnation && len(spec.NativeIncarnation) == 64 && input.Ref == spec.Original && input.Ref.Owner == owner && input.Ref.Node == node && input.Ref.Session == spec.Runtime+":"+spec.NativeSession && input.Ref.Incarnation == spec.NativeIncarnation[:32] && input.Transport == spec.Transport && input.ExecutionHost == spec.ExecutionHost && input.Active && input.Project != nil && input.Project.ID == project
}

// ReadbackCursor contains only adapter pagination, never an input retry permit.
// Its reserved key is outside the dispatch-ID namespace. It is not part of task
// inventory JSON, so native cursor internals cannot leak through owner APIs.
func (s *Service) TaskReadbackCursor(node, owner, id, dispatch string) (string, error) {
	cursor := ""
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		task, ok, e := get[CoordinatorTask](bucket(tx, "tasks"), id)
		if e != nil {
			return e
		}
		if !ok || task.Owner != owner {
			return ErrUnauthorized
		}
		if e = checkTaskAuthority(tx, node, owner, task.Project); e != nil {
			return e
		}
		if task.uncertainDispatch(dispatch) == nil {
			return ErrTaskConflict
		}
		cursor = string(bucket(tx, "task_dispatches").Get([]byte("cursor:" + id + ":" + dispatch)))
		return nil
	})
	return cursor, err
}
func (s *Service) AdvanceTaskReadback(node, owner, id, dispatch, expected, next string) error {
	if len(next) > 512 || next != "" && !validText(next, 512) {
		return ErrInvalid
	}
	return s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		task, ok, e := get[CoordinatorTask](bucket(tx, "tasks"), id)
		if e != nil {
			return e
		}
		if !ok || task.Owner != owner {
			return ErrUnauthorized
		}
		if e = checkTaskAuthority(tx, node, owner, task.Project); e != nil {
			return e
		}
		if task.uncertainDispatch(dispatch) == nil {
			return ErrTaskConflict
		}
		b := bucket(tx, "task_dispatches")
		key := []byte("cursor:" + id + ":" + dispatch)
		if string(b.Get(key)) != expected {
			return ErrTaskConflict
		}
		return b.Put(key, []byte(next))
	})
}

// NativeTaskRecord resolves native origins and exact admitted continuation
// aliases. A continuation retains its original task and remote authority.
// Callers may reuse its retained explicit key only when the rest of the spec is
// unchanged. It also returns this request's dispatch, if one was already held.
func (s *Service) NativeTaskRecord(node, owner, project string, spec TaskSpec, request string) (CoordinatorTask, *TaskDispatch, error) {
	return s.nativeTaskRecord(node, owner, project, spec, request, nil)
}

// RefreshNativeTaskRecord consumes fresh authenticated native adapter evidence.
// A daemon restart may change its endpoint incarnation without changing the
// original conversation/goal. Only that incarnation can be rebound; custody,
// scope, unresolved input and execution/resource state must remain intact.
func (s *Service) RefreshNativeTaskRecord(node, owner string, observed NativeTaskInput, spec TaskSpec) (CoordinatorTask, error) {
	if !validTaskSpec(spec) || observed.Project == nil || !nativeTaskSubject(observed, spec, owner, node, observed.Project.ID) {
		return CoordinatorTask{}, ErrUnauthorized
	}
	task, _, err := s.nativeTaskRecord(node, owner, observed.Project.ID, spec, "", &observed)
	return task, err
}

func (s *Service) nativeTaskRecord(node, owner, project string, spec TaskSpec, request string, observed *NativeTaskInput) (CoordinatorTask, *TaskDispatch, error) {
	var task CoordinatorTask
	var dispatch *TaskDispatch
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		if observed != nil {
			if _, err := managedSteeringProject(tx, owner, observed.Runtime, observed.NativeSession, observed.Project.Worktree, observed.Project); err != nil {
				return err
			}
		}
		if retained, exists, e := destinationNativeTask(tx, node, owner, project, spec); e != nil {
			return e
		} else if exists {
			task = retained
			return nil
		}

		if e := checkTaskAuthority(tx, node, owner, project); e != nil {
			return e
		}
		origin := digest([]byte(owner + "\n" + project + "\n" + spec.Original.Node + "\n" + spec.Runtime + "\n" + spec.NativeSession + "\n" + spec.NativeTask))
		id := bucket(tx, "task_origins").Get([]byte(origin))
		if id == nil {
			return nil
		}
		saved, ok, e := get[CoordinatorTask](bucket(tx, "tasks"), string(id))
		if e != nil {
			return e
		}
		if !ok || saved.Owner != owner || saved.Project != project {
			return ErrTaskConflict
		}
		expected := spec
		expected.Key = saved.Spec.Key
		a, _ := json.Marshal(expected)
		b, _ := json.Marshal(saved.Spec)
		if string(a) != string(b) {
			// Compare the complete original scope after substituting only the
			// endpoint identity. A changed goal, owner, project or
			// transferred custodian cannot inherit this retained task.
			previous := saved.Spec
			previous.NativeIncarnation = expected.NativeIncarnation
			previous.Original.Incarnation = expected.Original.Incarnation
			prior, _ := json.Marshal(previous)
			if observed == nil || string(a) != string(prior) || saved.Spec.NativeIncarnation == expected.NativeIncarnation || saved.Custodian != saved.Spec.Original || saved.Pending != nil || len(saved.UnresolvedAdvice) != 0 || saved.Handoff != nil {
				return ErrTaskConflict
			}
			if saved.Revision == math.MaxUint64 || saved.Fence == math.MaxUint64 {
				return ErrTaskLimit
			}
			events := bucket(tx, "task_events")
			if events.Stats().KeyN >= 8192 {
				return ErrTaskLimit
			}
			saved.Spec = expected
			saved.Custodian = expected.Original
			saved.Lease = nil
			saved.Revision++
			saved.Fence++
			saved.Updated = now
			seq, err := events.NextSequence()
			if err != nil {
				return err
			}
			event := TaskEvent{Sequence: seq, At: now, Owner: owner, Project: project, Task: saved.ID, Kind: "native-incarnation-rebound", Fence: saved.Fence}
			if err = put(events, string(sequence(seq)), event); err != nil {
				return err
			}
			if err = put(bucket(tx, "tasks"), saved.ID, saved); err != nil {
				return err
			}
		}
		task = saved
		if request != "" {
			row, exists, e := get[TaskDispatch](bucket(tx, "task_dispatches"), task.ID+":"+request)
			if e != nil {
				return e
			}
			if exists {
				dispatch = &row
			}
		}
		return nil
	})
	return task, dispatch, err
}

// PendingNativeTasks is a bounded internal reconciliation queue. It does not
// expose private pagination or grant any native execution authority.
func (s *Service) PendingNativeTasks(node, owner, session string) ([]CoordinatorTask, error) {
	out := []CoordinatorTask{}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		return bucket(tx, "tasks").ForEach(func(_, raw []byte) error {
			if len(out) >= 1024*(maxUnresolvedAdvice+1) {
				return nil
			}
			var task CoordinatorTask
			if e := json.Unmarshal(raw, &task); e != nil {
				return e
			}
			if (owner == "" || task.Owner == owner) && nativeTransport(task.Spec.Transport) && (session == "" || task.Spec.NativeSession == session) {
				if task.Pending != nil && task.Pending.State == "uncertain" {
					out = append(out, task)
				}
				if task.Spec.Transport == "native-claude-advice" && task.Spec.ScopeKind == "conversation_advice" {
					for i := range task.UnresolvedAdvice {
						if len(out) >= 1024*(maxUnresolvedAdvice+1) {
							break
						}
						if task.UnresolvedAdvice[i].State != "uncertain" {
							continue
						}
						copy := task
						copy.Pending = &task.UnresolvedAdvice[i]
						out = append(out, copy)
					}
				}
			}
			return nil
		})
	})
	return out, err
}

const maxUnresolvedAdvice = 8

// CanQueueIndependentAdvice applies only to conversation guidance, never native
// execution or goal resumption. Current owner/runtime policy is checked by the
// adapter again before dispatch.
func (t CoordinatorTask) CanQueueIndependentAdvice() bool {
	return t.Spec.Transport == "native-claude-advice" && t.Spec.ScopeKind == "conversation_advice" && t.Handoff == nil && (t.Pending == nil || t.independentAdvicePending() && len(t.UnresolvedAdvice) < maxUnresolvedAdvice)
}

func (t CoordinatorTask) independentAdvicePending() bool {
	return t.Spec.Transport == "native-claude-advice" && t.Spec.ScopeKind == "conversation_advice" && t.Handoff == nil && t.Pending != nil && t.Pending.Action == "steer" && t.Pending.State == "uncertain"
}

func (t *CoordinatorTask) uncertainDispatch(id string) *TaskDispatch {
	if t.Pending != nil && t.Pending.ID == id && t.Pending.State == "uncertain" {
		return t.Pending
	}
	if t.Spec.Transport == "native-claude-advice" && t.Spec.ScopeKind == "conversation_advice" && t.Handoff == nil {
		for i := range t.UnresolvedAdvice {
			if t.UnresolvedAdvice[i].ID == id && t.UnresolvedAdvice[i].State == "uncertain" {
				return &t.UnresolvedAdvice[i]
			}
		}
	}
	return nil
}
