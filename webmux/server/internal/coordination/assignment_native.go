package coordination

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// WorkNativeIdentity is supplied by the enrolled execution-host adapter. The
// CLI invocation and native daemon/task have separate incarnation fences.
type WorkNativeIdentity struct {
	Runtime  string `json:"runtime"`
	Session  string `json:"session_id"`
	Task     string `json:"task_id"`
	Revision string `json:"revision"`
	Instance string `json:"instance"`
}

func validWorkNative(n *WorkNativeIdentity) bool {
	if n == nil || n.Runtime != "codex" || !validText(n.Session, 256) || !validHex(n.Revision, 32) || !validHex(n.Instance, 32) || !strings.HasPrefix(n.Task, "goal:") {
		return false
	}
	created, err := strconv.ParseInt(strings.TrimPrefix(n.Task, "goal:"), 10, 64)
	return err == nil && created > 0 && n.Task == "goal:"+strconv.FormatInt(created, 10)
}

func sameWorkNative(a, b *WorkNativeIdentity) bool {
	return validWorkNative(a) && validWorkNative(b) && *a == *b
}

// WorkNativeCompletion never crosses a request/model JSON boundary. Quiet is
// independently observed native goal completion plus idle execution, not a
// worker report, CLI exit, timeout or absence of logs.
type WorkNativeCompletion struct {
	Native         WorkNativeIdentity
	Project        string
	Worktree       string
	ExecutionHost  string
	ObservedAt     time.Time
	ExpiresAt      time.Time
	Quiet          bool
	EvidenceDigest string
}

// PendingWorkCompletion is a bounded deterministic maintenance page. The cursor
// advances even past unreachable workers; no provider/model is needed.
func (s *Service) PendingWorkCompletion(node, cursor string, limit int) ([]WorkAssignment, string, error) {
	rows := []WorkAssignment{}
	next := ""
	if cursor != "" && !validHex(cursor, 32) || limit < 1 || limit > 32 {
		return rows, next, ErrInvalid
	}
	err := s.taskUpdate(node, func(tx *bolt.Tx, now time.Time) error {
		if len(bucket(tx, "meta").Get([]byte("assignment_schema"))) == 0 {
			anyHistory := false
			for _, name := range assignmentBuckets {
				anyHistory = anyHistory || bucket(tx, name) != nil
			}
			if !anyHistory {
				return nil
			}
		}
		if err := assignmentTables(tx); err != nil {
			return err
		}
		c := bucket(tx, "work_assignments").Cursor()
		k, v := c.First()
		if cursor != "" {
			k, v = c.Seek([]byte(cursor))
			if string(k) == cursor {
				k, v = c.Next()
			}
		}
		for ; k != nil; k, v = c.Next() {
			var row WorkAssignment
			if err := json.Unmarshal(v, &row); err != nil {
				return err
			}
			if row.State != "reported" || !validWorkNative(row.Native) || row.Worker == nil || row.StopEvidence != "" {
				continue
			}
			if len(rows) == limit {
				next = rows[len(rows)-1].ID
				break
			}
			rows = append(rows, row)
		}
		return nil
	})
	return rows, next, err
}
