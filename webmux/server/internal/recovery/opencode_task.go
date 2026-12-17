package recovery

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
)

const openCodeSnapshotDurabilityUnavailable = "native-opencode-snapshot-durability-unavailable"

// OpenCodeTaskBoundary retains only ordered metadata from the official V2
// store. A suspended turn or incomplete tool record carries no execution grant.
type OpenCodeTaskBoundary struct {
	Revision       uint64 `json:"revision" yaml:"revision"`
	LastMessage    uint64 `json:"last_message" yaml:"last_message"`
	LastIdle       uint64 `json:"last_idle" yaml:"last_idle"`
	SuspendedAt    int64  `json:"suspended_at,omitempty" yaml:"suspended_at,omitempty"`
	UnresolvedTool bool   `json:"unresolved_tool,omitempty" yaml:"unresolved_tool,omitempty"`
}

func (t *TaskCheckpoint) validateOpenCodeBoundary() error {
	n := t.NativeOpenCode
	if t.Provider != "opencode" || t.NativeGoal != nil || t.Scope != "turn" ||
		!ValidNativeID(t.Provider, t.NativeSessionID) || !validTaskID(t.TaskID) ||
		!filepath.IsAbs(t.SourceFile) || filepath.Base(t.SourceFile) != "opencode.db" ||
		t.SourceBytes != 0 || t.SourceModified != 0 || t.SourceDigest != "" || t.BoundaryOffset != 0 ||
		t.Sequence == 0 || t.Sequence > n.LastMessage || n.LastMessage > n.Revision ||
		n.LastIdle > n.LastMessage || n.SuspendedAt < 0 {
		return errors.New("invalid OpenCode task boundary")
	}
	switch t.Status {
	case "complete":
		if n.SuspendedAt != 0 || n.UnresolvedTool || n.LastIdle <= t.Sequence || n.LastIdle != n.LastMessage {
			return errors.New("invalid completed OpenCode boundary")
		}
	case "in-progress":
		if n.SuspendedAt == 0 || n.UnresolvedTool || n.LastIdle >= t.Sequence {
			return errors.New("invalid interrupted OpenCode boundary")
		}
	case "unknown", "blocked":
	default:
		return errors.New("unsupported OpenCode task status")
	}
	return nil
}

func observeOpenCodeTask(parent context.Context, a Activity, previous *TaskCheckpoint) *TaskCheckpoint {
	return inspectOpenCodeTask(parent, a, previous, false)
}

func inspectOpenCodeTask(parent context.Context, a Activity, previous *TaskCheckpoint, publish bool) *TaskCheckpoint {
	if a.NativeEvidence != "native-api" {
		return unknownTask(a, "native-opencode-identity-unavailable")
	}
	checkpoint := unknownTask(a, "native-opencode-task-boundary-unavailable")
	checkpoint.Scope, checkpoint.SourceFile = "turn", a.NativeStateFile
	boundary := &OpenCodeTaskBoundary{}
	id := a.NativeSessionID
	var completedIdle, assistantFailed bool
	err := readOpenCodeV2Store(parent, a, publish, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT id,seq FROM session_message
			WHERE session_id = ? AND type = 'user' ORDER BY seq DESC LIMIT 1`, id).
			Scan(&checkpoint.TaskID, &checkpoint.Sequence); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT MAX(seq), COALESCE(MAX(CASE WHEN type = 'idle' THEN seq END), 0)
			FROM session_message WHERE session_id = ?`, id).
			Scan(&boundary.LastMessage, &boundary.LastIdle); err != nil {
			return err
		}
		var outcome string
		if err := tx.QueryRowContext(ctx, `SELECT e.seq, COALESCE(s.time_suspended, 0), COALESCE(s.idle_outcome, '')
			FROM session_v2 s JOIN event_sequence e ON e.aggregate_id = s.id WHERE s.id = ?`, id).
			Scan(&boundary.Revision, &boundary.SuspendedAt, &outcome); err != nil {
			return err
		}
		completedIdle = boundary.SuspendedAt == 0 && boundary.LastIdle > checkpoint.Sequence &&
			boundary.LastIdle == boundary.LastMessage && outcome == "succeeded"
		if completedIdle {
			// Resubmitting an existing continuation can yield a succeeded idle
			// event even when the latest model step was aborted.
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE((
				SELECT COALESCE(json_extract(data, '$.finish') = 'error', 0)
					OR COALESCE(json_type(data, '$.error') <> 'null', 0)
				FROM session_message WHERE session_id = ? AND type = 'assistant'
					AND seq > ? AND seq < ? ORDER BY seq DESC LIMIT 1), 0)`,
				id, checkpoint.Sequence, boundary.LastIdle).Scan(&assistantFailed); err != nil {
				return err
			}
		}
		// V2 can use normalized part rows, inline assistant content, or both.
		// Only the tool status is read back. Missing, malformed and non-completed
		// statuses cannot establish that a prior tool's effects are settled.
		return tx.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM session_part p JOIN session_message m
				ON m.id = p.message_id AND m.session_id = p.session_id
			WHERE p.session_id = ?1 AND m.seq > ?2 AND p.type = 'tool'
				AND COALESCE(json_extract(p.data, '$.state.status'), '') <> 'completed'
			UNION ALL
			SELECT 1 FROM session_message m, json_each(m.data, '$.content') p
			WHERE m.session_id = ?1 AND m.seq > ?2 AND m.type = 'assistant'
				AND json_extract(p.value, '$.type') = 'tool'
				AND COALESCE(json_extract(p.value, '$.state.status'), '') <> 'completed'
		)`, id, checkpoint.Sequence).Scan(&boundary.UnresolvedTool)
	})
	if errors.Is(err, errOpenCodeStorePublication) {
		return unknownTask(a, "native-opencode-store-durability-unavailable")
	}
	if err != nil {
		return unknownTask(a, "native-opencode-store-unavailable")
	}
	checkpoint.NativeOpenCode = boundary
	switch {
	case boundary.UnresolvedTool:
		checkpoint.Status, checkpoint.Reason = "blocked", "native-opencode-tool-outcome-uncertain"
	case boundary.SuspendedAt > 0 && boundary.LastIdle < checkpoint.Sequence:
		checkpoint.Status, checkpoint.Reason = "in-progress", "native-opencode-suspended-turn"
	case completedIdle && assistantFailed:
		checkpoint.Reason = "native-opencode-assistant-result-failed"
	case completedIdle:
		checkpoint.Status, checkpoint.Reason = "complete", "native-opencode-turn-succeeded"
	}
	if checkpoint.Validate() != nil {
		return unknownTask(a, "native-opencode-task-boundary-unavailable")
	}
	if old := previous; old != nil && old.Provider == a.CLI && old.NativeSessionID == id && old.NativeOpenCode != nil {
		prior := old.NativeOpenCode
		if old.SourceFile != checkpoint.SourceFile || boundary.Revision < prior.Revision ||
			boundary.LastMessage < prior.LastMessage || boundary.LastIdle < prior.LastIdle ||
			checkpoint.Sequence < old.Sequence || (checkpoint.Sequence == old.Sequence) != (checkpoint.TaskID == old.TaskID) ||
			(boundary.Revision == prior.Revision && (*boundary != *prior || checkpoint.Status != old.Status)) {
			return unknownTask(a, "native-opencode-history-conflict")
		}
	}
	// Snapshot config can be created just before the first model request. The
	// SQLite barrier protects the task but does not flush those Git files.
	if publish && checkpoint.Status == "in-progress" && a.ExecutionBoot != nil {
		boot := currentExecutionBoot()
		if boot != nil && *boot == *a.ExecutionBoot {
			if err := verifyOpenCodeSnapshotConfig(parent, filepath.Dir(a.NativeStateFile), true); err != nil {
				checkpoint.Reason = openCodeSnapshotDurabilityUnavailable
			}
		} else if previous != nil && previous.TaskID == checkpoint.TaskID && previous.Reason == openCodeSnapshotDurabilityUnavailable {
			checkpoint.Reason = previous.Reason
		}
	}
	return checkpoint
}
