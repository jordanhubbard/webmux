package coordination

import (
	"encoding/json"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"
)

const WorkerContract = "webmux-local-work/v1"

// WorkerView is deliberately not a fleet view or an execution permit. Retained
// tasks describe existing custody; messages and self-reports cannot create it.
type WorkerView struct {
	Assignments           []WorkAssignment `json:"assignments,omitempty"`
	AssignmentOffer       *WorkOffer       `json:"assignment_offer,omitempty"`
	AssignmentsIncomplete bool             `json:"assignments_incomplete,omitempty"`
	Contract              string           `json:"contract"`
	AuthorityTime         time.Time        `json:"authority_time"`
	HistoryEpoch          string           `json:"history_epoch"`
	Self                  Member           `json:"self"`
	RetainedTasks         []WorkerTask     `json:"retained_tasks"`
	TasksIncomplete       bool             `json:"tasks_incomplete"`
	Inbox                 []Message        `json:"inbox"`
	NextCursor            uint64           `json:"next_cursor"`
	LegacyClaims          []Claim          `json:"legacy_claims"`
	LegacyReservations    []Reservation    `json:"legacy_reservations"`
	ExecutionAdmission    bool             `json:"execution_admission"`
}

// No steering lease, native credential, dispatch body or other worker is exposed.
type WorkerTask struct {
	ID             string   `json:"id"`
	Scope          string   `json:"scope"`
	ScopeKind      string   `json:"scope_kind,omitempty"`
	Requirements   []string `json:"requirements"`
	ExecutionState string   `json:"execution_state"`
	Revision       uint64   `json:"revision"`
	PendingInput   bool     `json:"pending_input"`
}

// LocalWork reads retained state only. The caller supplies a fresh broker
// inventory, but no repository, remote host, peer or model probe is necessary.
// Authentication and the exact custodian filter share one transaction.
func (s *Service) LocalWork(node, token string, inputs []MemberInput, after uint64) (WorkerView, error) {
	out := WorkerView{Contract: WorkerContract, RetainedTasks: []WorkerTask{}, Inbox: []Message{}, LegacyClaims: []Claim{}, LegacyReservations: []Reservation{}, NextCursor: after}
	db, err := s.database()
	if err != nil {
		return out, err
	}
	var admitted error
	err = db.Update(func(tx *bolt.Tx) error {
		now := s.Now()
		if err := initialize(tx, node, now); err != nil {
			return err
		}
		now, err := authorityTime(tx, now)
		if err != nil {
			return err
		}
		if err := syncMembers(tx, node, inputs, now); err != nil {
			return err
		}
		if !enabled(tx) {
			admitted = ErrDisabled
			return nil
		}
		self, err := authenticate(tx, token)
		if err != nil {
			admitted = err
			return nil
		}
		var assignmentErr error
		out.Assignments, out.AssignmentOffer, out.AssignmentsIncomplete, assignmentErr = localAssignments(tx, self)
		if assignmentErr != nil {
			return assignmentErr
		}
		out.Self, out.AuthorityTime = self, now
		out.HistoryEpoch = string(bucket(tx, "meta").Get([]byte("history_epoch")))
		if tasks := bucket(tx, "tasks"); tasks != nil {
			if err := taskTables(tx); err != nil {
				return err
			}
			if err := tasks.ForEach(func(_, raw []byte) error {
				var task CoordinatorTask
				if err := json.Unmarshal(raw, &task); err != nil {
					return err
				}
				if task.Custodian != self.Ref || task.Owner != self.Ref.Owner || task.Project == "" || task.Project != projectID(self) {
					return nil
				}
				if len(out.RetainedTasks) == 100 {
					out.TasksIncomplete = true
					return nil
				}
				out.RetainedTasks = append(out.RetainedTasks, WorkerTask{ID: task.ID, Scope: task.Spec.Scope, ScopeKind: task.Spec.ScopeKind, Requirements: task.Spec.Requirements, ExecutionState: task.ExecutionState, Revision: task.Revision, PendingInput: task.Pending != nil})
				return nil
			}); err != nil {
				return err
			}
		}
		inbox := bucket(tx, "inboxes").Bucket([]byte(self.Ref.Key()))
		if inbox != nil && after != ^uint64(0) {
			cursor := inbox.Cursor()
			key, raw := cursor.Seek(sequence(after + 1))
			for scanned := 0; key != nil && scanned < 100; key, raw = cursor.Next() {
				scanned++
				var id string
				if err := json.Unmarshal(raw, &id); err != nil {
					return err
				}
				message, exists, err := get[Message](bucket(tx, "messages"), id)
				if err != nil || !exists || message.To != self.Ref {
					return fmt.Errorf("invalid local work inbox reference")
				}
				out.NextCursor = message.Index
				if visibleToMember(message, self) {
					out.Inbox = append(out.Inbox, message)
				}
			}
		}
		// Include this worker's legacy records even after expiry or project change:
		// a quiet local view must not suggest that an old execution lease is valid.
		claims, err := readAll[Claim](bucket(tx, "claims"))
		if err != nil {
			return err
		}
		for _, claim := range claims {
			if claim.Actor == self.Ref {
				out.LegacyClaims = append(out.LegacyClaims, claim)
			}
		}
		reservations, err := readAll[Reservation](bucket(tx, "reservations"))
		if err != nil {
			return err
		}
		for _, reservation := range reservations {
			if reservation.Actor == self.Ref {
				out.LegacyReservations = append(out.LegacyReservations, reservation)
			}
		}
		return nil
	})
	if err != nil {
		return WorkerView{}, err
	}
	return out, admitted
}

// WorkerReport intentionally cannot claim ownership, reserve capacity, send a
// handoff, change task custody or assert native execution completion.
type WorkerReport struct {
	ID     string `json:"request_id"`
	Action string `json:"action"`
	Text   string `json:"text,omitempty"`
	Record string `json:"record_id,omitempty"`
}

func (r WorkerReport) Request() (Request, error) {
	request := Request{ID: r.ID, Action: r.Action, Text: r.Text, Record: r.Record}
	switch r.Action {
	case "work":
		if r.Record != "" {
			return Request{}, ErrInvalid
		}
	case "delivered", "acknowledge", "complete":
		if r.Text != "" {
			return Request{}, ErrInvalid
		}
	default:
		return Request{}, ErrInvalid
	}
	if !validateRequest(request) {
		return Request{}, ErrInvalid
	}
	return request, nil
}
