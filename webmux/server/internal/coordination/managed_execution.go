package coordination

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"strings"

	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	bolt "go.etcd.io/bbolt"
)

var ErrManagedExecutionConflict = errors.New("managed execution ownership conflict")

// ManagedExecution is private routing provenance, never a model/HTTP assertion
// of ownership or a source-stop proof. Only the kernel-qualified launcher adapter
// registers it. Retaining it after connection/process loss prevents a conversation
// from falling back to another native daemon that can read its shared history.
type ManagedExecution struct {
	Owner               string                   `json:"owner"`
	Thread              string                   `json:"thread_id"`
	ThreadCreated       int64                    `json:"thread_created_at"`
	NativeInstance      string                   `json:"native_instance"`
	Socket              string                   `json:"socket"`
	Directory           string                   `json:"directory"`
	Project             string                   `json:"project,omitempty"`
	Coordination        bool                     `json:"coordination,omitempty"`
	NativeHome          string                   `json:"native_home"`
	SupervisorID        string                   `json:"supervisor_id,omitempty"`
	SupervisorDirectory string                   `json:"supervisor_directory,omitempty"`
	PID                 int                      `json:"pid"`
	StartTicks          string                   `json:"start_ticks"`
	BinarySHA256        string                   `json:"binary_sha256"`
	Domain              executiondomain.Identity `json:"execution_domain"`
}

func managedHex(value string, size int) bool {
	b, err := hex.DecodeString(value)
	return err == nil && len(b) == size && value == strings.ToLower(value)
}

func (m ManagedExecution) valid() bool {
	if m.Coordination && (m.Project == "" || m.SupervisorID == "") {
		return false
	}
	if m.Project != "" && !managedHex(m.Project, 32) {
		return false
	}
	if (m.SupervisorID == "") != (m.SupervisorDirectory == "") {
		return false
	}
	if m.SupervisorID != "" && (!managedHex(m.SupervisorID, 16) || !path.IsAbs(m.SupervisorDirectory) || path.Clean(m.SupervisorDirectory) != m.SupervisorDirectory || m.SupervisorDirectory == "/" || len(m.SupervisorDirectory) > 4096 || strings.ContainsAny(m.SupervisorDirectory, "\x00\r\n")) {
		return false
	}
	if m.Owner == "" || len(m.Owner) > 256 || strings.ContainsAny(m.Owner, "\x00\r\n") || m.Thread == "" || len(m.Thread) > 192 || strings.ContainsAny(m.Thread, "\x00\r\n") || m.ThreadCreated <= 0 || m.PID <= 1 || !managedHex(m.NativeInstance, 32) || !managedHex(m.BinarySHA256, 32) || !managedHex(m.Domain.Invocation, 16) || m.Domain.Boot == "" || len(m.Domain.Boot) > 128 || m.Domain.Device == 0 || m.Domain.Inode == 0 {
		return false
	}
	if !strings.HasPrefix(m.Domain.Unit, "webmux-work-") || !strings.HasSuffix(m.Domain.Unit, ".service") || len(m.Domain.Unit) != len("webmux-work-")+32+len(".service") || !managedHex(strings.TrimSuffix(strings.TrimPrefix(m.Domain.Unit, "webmux-work-"), ".service"), 16) {
		return false
	}
	for _, value := range []string{m.Socket, m.Directory, m.NativeHome, m.Domain.Group} {
		if !path.IsAbs(value) || path.Clean(value) != value || value == "/" || len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n") {
			return false
		}
	}
	if m.StartTicks == "" || m.StartTicks == "0" || len(m.StartTicks) > 20 {
		return false
	}
	for _, digit := range m.StartTicks {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func managedKey(owner, thread string) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + thread))
	return hex.EncodeToString(sum[:])
}

func (m ManagedExecution) Revision() string {
	raw, _ := json.Marshal(m)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func managedExecutions(tx *bolt.Tx, create bool) (*bolt.Bucket, error) {
	b := tx.Bucket([]byte("managed_executions_v1"))
	if b == nil && create {
		return tx.CreateBucket([]byte("managed_executions_v1"))
	}
	return b, nil
}

// RegisterManagedExecution retains a single immutable claim. Re-registration of
// identical provenance is safe; replacement, deletion and adoption of an existing
// unowned daemon are deliberately not provided by this operation. A future
// custody transfer must be bound to the original handoff ledger, not this method.
func (s *Service) RegisterManagedExecution(m ManagedExecution) error {
	if !m.valid() {
		return ErrManagedExecutionConflict
	}
	db, err := s.database()
	if err != nil {
		return err
	}
	return db.Update(func(tx *bolt.Tx) error {
		if _, reserved, e := destinationByThread(tx, m.Thread); e != nil {
			return e
		} else if reserved {
			return ErrManagedExecutionConflict
		}
		return registerManagedExecution(tx, m)
	})
}

// ManagedExecutions remains readable in terminal mode: disabling coordination
// must not discard ownership or permit a managed conversation to resume on the
// shared daemon. A corrupt registry is an error, never an empty registry.
func (s *Service) ManagedExecutions(owner string) ([]ManagedExecution, error) {
	db, err := s.openDatabase()
	if err != nil {
		return nil, err
	}
	result := []ManagedExecution{}
	err = db.View(func(tx *bolt.Tx) error {
		b, err := managedExecutions(tx, false)
		if err != nil || b == nil {
			return err
		}
		return b.ForEach(func(key, raw []byte) error {
			var m ManagedExecution
			if json.Unmarshal(raw, &m) != nil || !m.valid() || string(key) != managedKey(m.Owner, m.Thread) {
				return ErrManagedExecutionConflict
			}
			if m.Owner == owner {
				result = append(result, m)
			}
			return nil
		})
	})
	return result, err
}

// ManagedExecutionWritable fences ordinary native input from the durable
// handoff boundary onward, including after lease expiry, mode change or restart.
// Read-only catalog/history/review inspection does not require this permission.
func (s *Service) ManagedExecutionWritable(m ManagedExecution) error {
	db, err := s.openDatabase()
	if err != nil {
		return err
	}
	return db.View(func(tx *bolt.Tx) error { return managedExecutionWritable(tx, m) })
}

func managedExecutionWritable(tx *bolt.Tx, m ManagedExecution) error {
	b, err := managedExecutions(tx, false)
	if err != nil || b == nil {
		return ErrManagedExecutionConflict
	}
	current, exists, err := get[ManagedExecution](b, managedKey(m.Owner, m.Thread))
	if err != nil || !exists || current != m || !m.valid() {
		return ErrManagedExecutionConflict
	}
	reservation, reserved, e := destinationByThread(tx, m.Thread)
	if e != nil {
		return e
	}
	if reserved && (reservation.Owner != m.Owner || reservation.Claim == nil || *reservation.Claim != m || !reservation.Published()) {
		return ErrManagedExecutionConflict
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
		if task.Handoff != nil && task.Handoff.Domain == m.Domain {
			return ErrManagedExecutionConflict
		}
		return nil
	})
}

func registerManagedExecution(tx *bolt.Tx, m ManagedExecution) error {
	b, err := managedExecutions(tx, true)
	if err != nil {
		return err
	}
	key := managedKey(m.Owner, m.Thread)
	old, exists, err := get[ManagedExecution](b, key)
	if err != nil {
		return err
	}
	if exists {
		if !old.valid() || old != m {
			return ErrManagedExecutionConflict
		}
		return nil
	}
	if b.Stats().KeyN >= 4096 {
		return ErrManagedExecutionConflict
	}
	// One service is one conversation, including across WebMux owners.
	if err := b.ForEach(func(_, raw []byte) error {
		var other ManagedExecution
		if json.Unmarshal(raw, &other) != nil || !other.valid() || other.Thread == m.Thread || other.Domain == m.Domain || other.Socket == m.Socket {
			return ErrManagedExecutionConflict
		}
		return nil
	}); err != nil {
		return err
	}
	return put(b, key, m)
}

// CompletedManagedSource identifies retained history for the stopped source of
// an accepted handoff. It grants no execution or destination access.
func (s *Service) CompletedManagedSource(owner, thread string) (ManagedExecution, error) {
	var result ManagedExecution
	db, err := s.openDatabase()
	if err != nil {
		return result, err
	}
	err = db.View(func(tx *bolt.Tx) error {
		claims, err := managedExecutions(tx, false)
		if err != nil || claims == nil {
			return ErrManagedExecutionConflict
		}
		claim, found, err := get[ManagedExecution](claims, managedKey(owner, thread))
		if err != nil || !found || !claim.valid() || claim.Owner != owner || claim.Thread != thread {
			return ErrManagedExecutionConflict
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
			h := task.Handoff
			if h == nil || h.Domain != claim.Domain {
				return nil
			}
			if result.Thread != "" || task.Owner != owner || h.Source.Owner != owner ||
				h.Source.Session != "codex:"+thread || h.State != "complete" ||
				h.Acceptance == nil || h.Result == nil || h.Stop == nil ||
				h.Acceptance.Result != h.Result.Digest() || h.Acceptance.Policy != h.AcceptancePolicy ||
				!validHex(h.Acceptance.Validation, 32) || h.Acceptance.AcceptedAt.IsZero() ||
				!h.Stop.Frozen || h.Stop.Source != claim.Domain || h.Stop.VerifiedAt.IsZero() {
				return ErrManagedExecutionConflict
			}
			result = claim
			return nil
		})
	})
	if err != nil || result.Thread == "" {
		return ManagedExecution{}, ErrManagedExecutionConflict
	}
	return result, nil
}
