package coordination

import (
	"encoding/json"
	"reflect"
	"time"

	bolt "go.etcd.io/bbolt"
)

const MigrationProposalContract = "webmux-migration-proposal/v1"
const migrationPlans = "migration_plans_v1"
const migrationAdmissions = "migration_admissions_v1"

// MigrationProposal is a request for the same original task to move. It is not
// source-stop, readiness, execution-custody or completion evidence.
type MigrationProposal struct {
	Contract    string             `json:"contract"`
	ID          string             `json:"id"`
	Task        string             `json:"original_task_id"`
	Project     string             `json:"project"`
	Owner       string             `json:"owner"`
	Source      Ref                `json:"source"`
	Spec        TaskSpec           `json:"original_spec"`
	Route       HandoffSourceRoute `json:"destination_route"`
	Destination Ref                `json:"destination"`
	Policy      string             `json:"acceptance_policy_sha256"`
	Automatic   bool               `json:"automatic"`
}

func (p MigrationProposal) identity() string {
	raw, _ := json.Marshal([]any{p.Task, p.Project, p.Owner, p.Source, p.Spec, p.Route, p.Policy, p.Automatic})
	return digest(raw)
}
func (p MigrationProposal) Valid() bool {
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > 14<<10 {
		return false
	}
	return p.Contract == MigrationProposalContract && validHex(p.Task, 32) && ValidProjectSelector(p.Project) && validText(p.Owner, 256) && validRef(p.Source) && p.Source.Owner == p.Owner && validTaskSpec(p.Spec) && p.Spec.ScopeKind == "" && p.Spec.Runtime == "codex" && p.Spec.Transport == "native-codex" && p.Spec.Original == p.Source && p.Source.Session == "codex:"+p.Spec.NativeSession && p.Source.Incarnation == p.Spec.NativeIncarnation[:32] && p.Route.Valid() && p.Route.Owner == p.Owner && p.Route.Node != p.Source.Node && validHex(p.Policy, 32) && p.ID == p.identity() && p.Destination == (Ref{Node: p.Route.Node, Owner: p.Owner, Session: "handoff:" + p.ID, Incarnation: p.ID[:32]})
}
func (p MigrationProposal) Matches(task CoordinatorTask) bool {
	return p.Valid() && task.ID == p.Task && task.Owner == p.Owner && task.Authority == p.Source.Node && task.Project == p.Project && reflect.DeepEqual(task.Spec, p.Spec)
}

type MigrationPlan struct {
	ReceiverClosed bool              `json:"receiver_closed,omitempty"`
	Request        string            `json:"request_id"`
	Proposal       MigrationProposal `json:"proposal"`
	Created        time.Time         `json:"created_at"`
}

func (r MigrationPlan) valid() bool {
	return r.Proposal.Valid() && validText(r.Request, 128) && len(r.Request) >= 8 && !r.Created.IsZero()
}

// MigrationAdmission fixes receiver-local launch allocation BEFORE the source
// is stopped. Context proves private preparation only; native readiness still
// requires the later independently observed paused continuation.
type MigrationAdmission struct {
	Proposal      MigrationProposal  `json:"proposal"`
	SourceRoute   HandoffSourceRoute `json:"source_route"`
	Launch        DestinationLaunch  `json:"launch"`
	Configuration string             `json:"configuration_sha256"`
	Context       string             `json:"prepared_context_sha256,omitempty"`
	Created       time.Time          `json:"created_at"`
}

func (r MigrationAdmission) valid() bool {
	p := r.Proposal
	return p.Valid() && r.SourceRoute.Valid() && r.SourceRoute.Node == p.Source.Node && r.SourceRoute.Owner == p.Owner && r.Launch.valid() && r.Launch.SourceRoute == r.SourceRoute && validHex(r.Configuration, 32) && (r.Context == "" || validHex(r.Context, 32)) && !r.Created.IsZero()
}
func migrationTable(tx *bolt.Tx, name string, create bool) (*bolt.Bucket, error) {
	b := tx.Bucket([]byte(name))
	if b == nil && create {
		return tx.CreateBucket([]byte(name))
	}
	return b, nil
}
func migrationPut(tx *bolt.Tx, name, key string, value any) error {
	b, err := migrationTable(tx, name, true)
	if err != nil {
		return err
	}
	if b.Stats().KeyN >= 1024 && b.Get([]byte(key)) == nil {
		return ErrTaskLimit
	}
	if err = bucket(tx, "meta").Put([]byte("task_schema"), []byte("2")); err != nil {
		return err
	}
	return put(b, key, value)
}

// Destination migration cannot use a peer's checkout as its MAC policy
// subject. Select a matching receiver-local repository and keep that proof in
// the private ledger for the later preparation and start transactions.
func (s *Service) admitMigrationDestination(tx *bolt.Tx, node string, task CoordinatorTask, action string) error {
	if s.AdmissionGate == nil {
		return nil
	}
	members, err := readAll[Member](bucket(tx, "members"))
	if err != nil {
		return err
	}
	var observed *Binding
	for _, member := range members {
		if member.Ref.Owner != task.Owner || member.Ref.Node != node || member.ExecutionHost != node ||
			!member.Present || !member.Active || member.Revoked != nil || projectID(member) != task.Project {
			continue
		}
		if observed != nil && (observed.Repository != member.Project.Repository || observed.Source != member.Project.Source) {
			return ErrTaskConflict
		}
		observed = member.Project
	}
	if observed != nil {
		if err := s.admitTaskBackend(tx, task, observed, action); err != nil {
			return err
		}
		return retainTaskBackendProject(tx, task, observed)
	}
	proof, err := retainedTaskBackendProject(tx, task)
	if err != nil {
		return err
	}
	return s.admit(task.Owner, proof, action)
}
func (s *Service) ProposeNativeMigration(node, owner, taskID string, observed NativeTaskInput, route HandoffSourceRoute, policy string, automatic bool, request string) (MigrationPlan, error) {
	var out MigrationPlan
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		task, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), taskID)
		if err != nil || !ok || task.Owner != owner || task.Authority != node || task.Handoff != nil || task.Pending != nil || !nativeTaskSubject(observed, task.Spec, owner, node, task.Project) {
			return ErrTaskConflict
		}
		if err = checkTaskAuthority(tx, node, owner, task.Project); err != nil {
			return err
		}
		if err = s.admitTaskBackend(tx, task, observed.Project, "task-migrate"); err != nil {
			return err
		}
		if err = checkHandoffAssignments(tx, task); err != nil {
			return err
		}
		// No PID adoption: an original supervisor-backed managed claim must already
		// exist, and the execution adapter reattaches its kernel peer before effects.
		managed, err := managedExecutions(tx, false)
		if err != nil || managed == nil {
			return ErrManagedExecutionConflict
		}
		owned := false
		err = managed.ForEach(func(_, raw []byte) error {
			var m ManagedExecution
			if json.Unmarshal(raw, &m) != nil || !m.valid() {
				return ErrManagedExecutionConflict
			}
			owned = owned || m.Owner == owner && m.Thread == task.Spec.NativeSession && m.NativeInstance == task.Spec.NativeIncarnation && m.SupervisorID != ""
			return nil
		})
		if err != nil {
			return err
		}
		if !owned {
			return ErrManagedExecutionConflict
		}
		if !validText(request, 128) || len(request) < 8 {
			return ErrInvalid
		}
		p := MigrationProposal{Contract: MigrationProposalContract, Task: task.ID, Project: task.Project, Owner: owner, Source: task.Spec.Original, Spec: task.Spec, Route: route, Policy: policy, Automatic: automatic}
		p.ID = p.identity()
		p.Destination = Ref{Node: route.Node, Owner: owner, Session: "handoff:" + p.ID, Incarnation: p.ID[:32]}
		if !p.Valid() {
			return ErrInvalid
		}
		key := digest([]byte(owner + "\n" + task.ID))
		b, err := migrationTable(tx, migrationPlans, true)
		if err != nil {
			return err
		}
		if err = b.ForEach(func(_, raw []byte) error {
			var row MigrationPlan
			if json.Unmarshal(raw, &row) != nil || !row.valid() {
				return ErrTaskConflict
			}
			if row.Proposal.Owner == owner && row.Request == request && row.Proposal.ID != p.ID {
				return ErrTaskConflict
			}
			return nil
		}); err != nil {
			return err
		}
		prior, exists, err := get[MigrationPlan](b, key)
		if err != nil {
			return err
		}
		if exists {
			if !prior.valid() || !reflect.DeepEqual(prior.Proposal, p) {
				return ErrTaskConflict
			}
			out = prior
			return nil
		}
		out = MigrationPlan{Proposal: p, Request: request, Created: now}
		return migrationPut(tx, migrationPlans, key, out)
	})
	return out, err
}
func (s *Service) MigrationPlans(owner string) ([]MigrationPlan, error) {
	rows := []MigrationPlan{}
	db, err := s.openDatabase()
	if err != nil {
		return nil, err
	}
	err = db.View(func(tx *bolt.Tx) error {
		b, err := migrationTable(tx, migrationPlans, false)
		if err != nil || b == nil {
			return err
		}
		return b.ForEach(func(k, raw []byte) error {
			var r MigrationPlan
			if json.Unmarshal(raw, &r) != nil || !r.valid() || string(k) != digest([]byte(r.Proposal.Owner+"\n"+r.Proposal.Task)) {
				return ErrTaskConflict
			}
			if r.Proposal.Owner == owner {
				rows = append(rows, r)
			}
			return nil
		})
	})
	return rows, err
}
func (s *Service) MigrationPlan(owner, id string) (MigrationPlan, error) {
	rows, err := s.MigrationPlans(owner)
	if err != nil {
		return MigrationPlan{}, err
	}
	for _, r := range rows {
		if r.Proposal.ID == id {
			return r, nil
		}
	}
	return MigrationPlan{}, ErrTaskConflict
}
func (s *Service) ReserveMigrationAdmission(node, owner string, p MigrationProposal, route HandoffSourceRoute, launch DestinationLaunch, configuration string) (MigrationAdmission, error) {
	var out MigrationAdmission
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		candidate := MigrationAdmission{Proposal: p, SourceRoute: route, Launch: launch, Configuration: configuration, Created: now}
		if !candidate.valid() || p.Route.Node != node || p.Owner != owner {
			return ErrInvalid
		}
		if err := checkTaskAuthority(tx, p.Source.Node, owner, p.Project); err != nil {
			return err
		}
		task := CoordinatorTask{ID: p.Task, Project: p.Project, Owner: owner}
		if err := s.admitMigrationDestination(tx, node, task, "migration-admit"); err != nil {
			return err
		}
		b, err := migrationTable(tx, migrationAdmissions, true)
		if err != nil {
			return err
		}
		prior, exists, err := get[MigrationAdmission](b, p.ID)
		if err != nil {
			return err
		}
		if exists {
			if !prior.valid() || !reflect.DeepEqual(prior.Proposal, p) || prior.SourceRoute != route || prior.Launch != launch || prior.Configuration != configuration {
				return ErrTaskConflict
			}
			out = prior
			return nil
		}
		err = b.ForEach(func(_, raw []byte) error {
			var r MigrationAdmission
			if json.Unmarshal(raw, &r) != nil || !r.valid() {
				return ErrTaskConflict
			}
			if r.Proposal.Spec.NativeSession == p.Spec.NativeSession {
				return ErrTaskBusy
			}
			return nil
		})
		if err != nil {
			return err
		}
		if _, exists, err := destinationByThread(tx, p.Spec.NativeSession); err != nil {
			return err
		} else if exists {
			return ErrTaskBusy
		}
		if m, err := managedExecutions(tx, false); err != nil {
			return err
		} else if m != nil {
			err = m.ForEach(func(_, raw []byte) error {
				var r ManagedExecution
				if json.Unmarshal(raw, &r) != nil || !r.valid() {
					return ErrManagedExecutionConflict
				}
				if r.Thread == p.Spec.NativeSession {
					return ErrTaskBusy
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		out = candidate
		return migrationPut(tx, migrationAdmissions, p.ID, out)
	})
	return out, err
}
func (s *Service) MigrationAdmission(owner, id string) (MigrationAdmission, error) {
	var out MigrationAdmission
	db, err := s.openDatabase()
	if err != nil {
		return out, err
	}
	err = db.View(func(tx *bolt.Tx) error {
		b, err := migrationTable(tx, migrationAdmissions, false)
		if err != nil || b == nil {
			return ErrTaskConflict
		}
		r, ok, err := get[MigrationAdmission](b, id)
		if err != nil || !ok || !r.valid() || r.Proposal.ID != id || r.Proposal.Owner != owner {
			return ErrTaskConflict
		}
		out = r
		return nil
	})
	return out, err
}
func (s *Service) RecordMigrationAdmissionContext(node, owner, id, configuration, prepared string) (MigrationAdmission, error) {
	var out MigrationAdmission
	err := s.taskUpdate(node, func(tx *bolt.Tx, _ time.Time) error {
		b, err := migrationTable(tx, migrationAdmissions, false)
		if err != nil || b == nil {
			return ErrTaskConflict
		}
		r, ok, err := get[MigrationAdmission](b, id)
		if err != nil || !ok || !r.valid() || r.Proposal.Owner != owner || r.Proposal.Route.Node != node || r.Configuration != configuration || !validHex(prepared, 32) {
			return ErrTaskConflict
		}
		if r.Context != "" {
			if r.Context != prepared {
				return ErrTaskConflict
			}
			out = r
			return nil
		}
		r.Context = prepared
		out = r
		return migrationPut(tx, migrationAdmissions, id, r)
	})
	return out, err
}

// MigrationTask reads the canonical original alongside its retained proposal.
// Unlike NativeHandoffTask, preflight may read it before a handoff exists.
func (s *Service) MigrationTask(node, owner, id string) (CoordinatorTask, error) {
	var out CoordinatorTask
	plan, err := s.MigrationPlan(owner, id)
	if err != nil {
		return out, err
	}
	if plan.Proposal.Source.Node != node {
		return out, ErrUnauthorized
	}
	db, err := s.openDatabase()
	if err != nil {
		return out, err
	}
	err = db.View(func(tx *bolt.Tx) error {
		b := bucket(tx, "tasks")
		if b == nil {
			return ErrTaskConflict
		}
		task, ok, err := get[CoordinatorTask](b, plan.Proposal.Task)
		if err != nil || !ok || !plan.Proposal.Matches(task) {
			return ErrTaskConflict
		}
		if h := task.Handoff; h != nil && (h.ID != id || h.Source != plan.Proposal.Source || !task.ValidHandoffFence() || h.Destination != plan.Proposal.Destination || h.DestinationRoute != plan.Proposal.Route || h.AcceptancePolicy != plan.Proposal.Policy) {
			return ErrTaskConflict
		}
		out = task
		return nil
	})
	return out, err
}

func (r MigrationAdmission) Valid() bool { return r.valid() }

// RecordMigrationReceiverClosed retires only transport maintenance after the
// original task has one accepted result. It grants no execution permission.
func (s *Service) RecordMigrationReceiverClosed(node, owner, id string) error {
	plan, err := s.MigrationPlan(owner, id)
	if err != nil {
		return err
	}
	return s.taskUpdate(node, func(tx *bolt.Tx, _ time.Time) error {
		task, ok, err := get[CoordinatorTask](bucket(tx, "tasks"), plan.Proposal.Task)
		if err != nil || !ok || !plan.Proposal.Matches(task) || task.Handoff == nil {
			return ErrTaskConflict
		}
		h := task.Handoff
		if h.ID != id || h.State != "complete" || h.Result == nil || h.Acceptance == nil || h.Acceptance.Result != h.Result.Digest() || h.Acceptance.Policy != plan.Proposal.Policy {
			return ErrTaskConflict
		}
		b, err := migrationTable(tx, migrationPlans, false)
		if err != nil || b == nil {
			return ErrTaskConflict
		}
		key := digest([]byte(owner + "\n" + task.ID))
		fresh, ok, err := get[MigrationPlan](b, key)
		if err != nil || !ok || !fresh.valid() || fresh.Proposal.ID != id {
			return ErrTaskConflict
		}
		if fresh.ReceiverClosed {
			return nil
		}
		fresh.ReceiverClosed = true
		return migrationPut(tx, migrationPlans, key, fresh)
	})
}
