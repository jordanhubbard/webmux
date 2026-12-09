package coordination

import (
	"encoding/json"
	"time"

	bolt "go.etcd.io/bbolt"
)

type WorkInventory struct {
	Contract      string           `json:"contract"`
	HistoryEpoch  string           `json:"history_epoch"`
	AuthorityTime time.Time        `json:"authority_time"`
	Assignments   []WorkAssignment `json:"assignments"`
	Next          string           `json:"next_cursor,omitempty"`
}

// WorkInventory reads retained owner data only. It performs no native, Git,
// peer, hardware or model probe and grants no execution permission.
func (s *Service) WorkInventory(node, owner, project, cursor string, limit int) (WorkInventory, error) {
	out := WorkInventory{Contract: AssignmentContract, Assignments: []WorkAssignment{}}
	if !validText(owner, 256) || project != "" && !ValidProjectSelector(project) || cursor != "" && !validHex(cursor, 32) || limit < 1 || limit > 100 {
		return out, ErrInvalid
	}
	err := s.assignmentUpdate(node, nil, func(tx *bolt.Tx, now time.Time) error {
		out.HistoryEpoch = string(bucket(tx, "meta").Get([]byte("history_epoch")))
		out.AuthorityTime = now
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
			if row.Owner != owner || project != "" && row.Project != project {
				continue
			}
			if len(out.Assignments) == limit {
				out.Next = out.Assignments[len(out.Assignments)-1].ID
				break
			}
			out.Assignments = append(out.Assignments, row)
		}
		return nil
	})
	return out, err
}
