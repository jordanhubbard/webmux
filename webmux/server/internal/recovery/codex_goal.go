package recovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

// NativeGoalState retains only identity, lifecycle and the provider's millisecond
// revision from its versioned durable store. No objective or transcript is
// selected or retained.
type NativeGoalState struct {
	ID        string `json:"id" yaml:"id"`
	Store     string `json:"store" yaml:"store"`
	ThreadID  string `json:"thread_id" yaml:"thread_id"`
	CreatedAt int64  `json:"created_at" yaml:"created_at"`
	UpdatedAt int64  `json:"updated_at" yaml:"updated_at"`
	Status    string `json:"status" yaml:"status"`
	// The attributed native turn and end offset of its start record, linked
	// to this exact durable goal by an active observation or a native result.
	ObservedTurnID     string `json:"observed_turn_id,omitempty" yaml:"observed_turn_id,omitempty"`
	ObservedTurnOffset int64  `json:"observed_turn_offset,omitempty" yaml:"observed_turn_offset,omitempty"`
}

func (g *NativeGoalState) validate(id string) error {
	if g == nil || !nativeUUID.MatchString(g.ID) || !filepath.IsAbs(g.Store) || filepath.Base(g.Store) != "goals_1.sqlite" || len(g.Store) > 4096 || strings.ContainsFunc(g.Store, unicode.IsControl) || g.ThreadID != id || g.CreatedAt <= 0 || g.UpdatedAt < g.CreatedAt {
		return errors.New("invalid native goal identity")
	}
	if g.ObservedTurnID == "" && g.ObservedTurnOffset != 0 || g.ObservedTurnID != "" && (!validTaskID(g.ObservedTurnID) || g.ObservedTurnOffset <= 0) {
		return errors.New("invalid native goal turn witness")
	}
	switch g.Status {
	case "active", "paused", "blocked", "usage_limited", "budget_limited", "complete":
		return nil
	}
	return errors.New("unknown native goal status")
}

// Read the installed provider's goals_1 store directly: no coding CLI, model,
// daemon or plugin is started just to discover that completed work is idle.
// mode=ro and query_only protect the goal data; SQLite's existing WAL locking
// machinery may update its shared-memory read marks. Never use immutable mode,
// which could ignore committed WAL state. Schema drift and missing state refuse.
func readCodexGoal(parent context.Context, a Activity, home string, publish bool) (*NativeGoalState, error) {
	// A future runtime may retain an obsolete goals_1 beside a newer store.
	// Matching columns alone must never select that stale database as authority.
	switch a.CLIVersion {
	case "codex-cli 0.172.0", "codex-cli 0.174.0", "codex-cli 0.177.0", "codex-cli 0.177.1":
		// The admitted runtimes use goals_1 and its checked revision schema.
	default:
		return nil, errors.New("unqualified native goal store version")
	}
	if a.Configuration == nil || a.Configuration.Executable == nil {
		return nil, errors.New("native goal requires original executable binding")
	}
	if _, err := configuredNativeCLI(parent, "codex", a.Configuration); err != nil {
		return nil, err
	}
	return readCodexGoalStore(parent, a.NativeSessionID, home, publish)
}

// CodexManagedGoalPreventsReopen uses a caller-qualified executable to identify
// a supported durable store. This is an early refusal only. Missing or unknown
// evidence leaves the decision to the managed worker's native checks.
func CodexManagedGoalPreventsReopen(ctx context.Context, binary, directory, home, thread string) bool {
	version, err := cliTextContext(ctx, directory, binary, false, "--version")
	if err != nil {
		return false
	}
	switch version {
	case "codex-cli 0.172.0", "codex-cli 0.174.0", "codex-cli 0.177.0", "codex-cli 0.177.1", "codex-cli 0.177.3":
	default:
		return false
	}
	goal, err := readCodexGoalStore(ctx, thread, home, false)
	return err == nil && goal.Status != "paused" && goal.Status != "complete"
}

func readCodexGoalStore(parent context.Context, thread, home string, publish bool) (*NativeGoalState, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(root, "goals_1.sqlite")
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errors.New("native goal store unavailable")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		info, e := os.Lstat(path + suffix)
		if e != nil && !os.IsNotExist(e) || e == nil && !info.Mode().IsRegular() {
			return nil, errors.New("native goal store sidecar unavailable")
		}
	}
	// Do not create a missing shared-memory sidecar in a read-only observation.
	if _, err := os.Lstat(path + "-wal"); err == nil {
		if _, err := os.Lstat(path + "-shm"); err != nil {
			return nil, errors.New("native goal WAL has no readable shared memory")
		}
	}
	var store *codexGoalPublication
	if publish {
		store, err = pinCodexGoalPublication(root, before)
		if err != nil {
			return nil, err
		}
		defer store.close()
	}
	uriPath := filepath.ToSlash(path)
	if volume := filepath.VolumeName(path); volume != "" && !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	uri := url.URL{Scheme: "file", Path: uriPath}
	query := url.Values{"mode": {"ro"}, "_pragma": {"query_only(1)", "busy_timeout(100)"}}
	uri.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, errors.New("native goal store unavailable")
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, errors.New("native goal store unavailable")
	}
	defer tx.Rollback()
	var kind string
	if tx.QueryRowContext(ctx, "SELECT type FROM sqlite_schema WHERE name='thread_goals'").Scan(&kind) != nil || kind != "table" {
		return nil, errors.New("unsupported native goal store schema")
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info(thread_goals)")
	if err != nil {
		return nil, errors.New("unsupported native goal store schema")
	}
	columns := map[string]string{}
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var def any
		if rows.Scan(&cid, &name, &typ, &notNull, &def, &pk) != nil {
			rows.Close()
			return nil, errors.New("unsupported native goal store schema")
		}
		columns[name] = strings.ToUpper(typ) + ":" + strconv.Itoa(notNull) + ":" + strconv.Itoa(pk)
	}
	scanErr := rows.Err()
	rows.Close()
	if scanErr != nil {
		return nil, errors.New("unsupported native goal store schema")
	}
	for name, want := range map[string]string{"thread_id": "TEXT:1:1", "goal_id": "TEXT:1:0", "status": "TEXT:1:0", "created_at_ms": "INTEGER:1:0", "updated_at_ms": "INTEGER:1:0"} {
		if columns[name] != want {
			return nil, errors.New("unsupported native goal store schema")
		}
	}
	const lookup = "SELECT thread_id,goal_id,status,created_at_ms,updated_at_ms FROM thread_goals WHERE thread_id = ?"
	readGoal := func(row *sql.Row) (NativeGoalState, error) {
		goal := NativeGoalState{Store: path}
		if err := row.Scan(&goal.ThreadID, &goal.ID, &goal.Status, &goal.CreatedAt, &goal.UpdatedAt); err != nil {
			return goal, err
		}
		return goal, goal.validate(thread)
	}
	goal, err := readGoal(tx.QueryRowContext(ctx, lookup, thread))
	if err != nil {
		return nil, errors.New("native goal row unavailable or invalid")
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(before, after) {
		return nil, errors.New("native goal store replaced during observation")
	}
	if publish {
		// Keep SQLite's read transaction open while flushing the files so its
		// snapshot is pinned. Then release it and compare a new snapshot.
		if err := store.sync(ctx); err != nil {
			return nil, err
		}
		if err := tx.Rollback(); err != nil {
			return nil, err
		}
		fresh, err := readGoal(db.QueryRowContext(ctx, lookup, thread))
		if err != nil || fresh != goal || store.verify() != nil {
			return nil, errors.New("native goal store changed during publication")
		}
	}
	return &goal, nil
}

// Stock Codex's goal tool reports timestamps in seconds. A result must match
// both the previously witnessed exact store identity and the current store.
type codexGoalCompletion struct {
	ThreadID  string `json:"threadId"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	Status    string `json:"status"`
}

func codexGoalCompleteRequest(arguments json.RawMessage) bool {
	var encoded string
	var request struct {
		Status string `json:"status"`
	}
	return json.Unmarshal(arguments, &encoded) == nil &&
		json.Unmarshal([]byte(encoded), &request) == nil && request.Status == "complete"
}

func decodeCodexGoalCompletion(line []byte) codexGoalCompletion {
	var record struct {
		Payload struct {
			Output string `json:"output"`
		} `json:"payload"`
	}
	var result struct {
		Goal codexGoalCompletion `json:"goal"`
	}
	if json.Unmarshal(line, &record) != nil || json.Unmarshal([]byte(record.Payload.Output), &result) != nil {
		return codexGoalCompletion{}
	}
	return result.Goal
}

func (c codexGoalCompletion) matches(goal *NativeGoalState) bool {
	return c.Status == "complete" && goal.Status == "complete" && c.CreatedAt > 0 &&
		c.ThreadID == goal.ThreadID && c.CreatedAt == goal.CreatedAt/1000 && c.UpdatedAt == goal.UpdatedAt/1000
}

func reconcileCodexGoal(ctx context.Context, a Activity, checkpoint, previous *TaskCheckpoint, hintOffset int64, hintSequence uint64, hintTurn, turnTrigger, lastTurn string, turnOffset int64, completion codexGoalCompletion, home string, publish bool) *TaskCheckpoint {
	goal, err := readCodexGoal(ctx, a, home, publish)
	if err != nil {
		checkpoint.Status, checkpoint.Reason = "unknown", "native-goal-store-unavailable"
		return checkpoint
	}
	if previous != nil && previous.NativeGoal != nil {
		old := previous.NativeGoal
		if goal.CreatedAt < old.CreatedAt || goal.CreatedAt == old.CreatedAt && goal.ID != old.ID || goal.ID == old.ID && (goal.UpdatedAt < old.UpdatedAt || goal.UpdatedAt == old.UpdatedAt && goal.Status == "active" && old.Status != "active") {
			checkpoint.Status, checkpoint.Reason = "unknown", "native-goal-history-conflict"
			return checkpoint
		}
		if goal.ID == old.ID && goal.CreatedAt == old.CreatedAt && goal.Store == old.Store {
			goal.ObservedTurnID, goal.ObservedTurnOffset = old.ObservedTurnID, old.ObservedTurnOffset
		}
	}
	// The previous checkpoint authenticates the journal before this turn. A
	// completion between observations also requires the native turn's matched
	// tool result and successful completion boundary.
	completedByTurn := checkpoint.Status == "complete" && checkpoint.Scope == "turn" &&
		checkpoint.TaskID == lastTurn && completion.matches(goal)
	if (goal.Status == "active" || completedByTurn) && turnTrigger == "goal" && validTaskID(lastTurn) && turnOffset > hintOffset &&
		previous != nil && previous.Status == "in-progress" && previous.Scope == "goal" && previous.NativeGoal != nil &&
		previous.NativeGoal.ID == goal.ID && previous.NativeGoal.CreatedAt == goal.CreatedAt && previous.NativeGoal.Store == goal.Store &&
		previous.NativeGoal.Status == "active" && turnOffset > previous.SourceBytes {
		goal.ObservedTurnID, goal.ObservedTurnOffset = lastTurn, turnOffset
	}
	checkpoint.NativeGoal = goal
	knownContinuation := turnTrigger == "goal" && goal.ObservedTurnID != "" && goal.ObservedTurnID == lastTurn && goal.ObservedTurnOffset == turnOffset
	if knownContinuation && (checkpoint.Status == "paused" || checkpoint.Status == "blocked") {
		return checkpoint // the goal's later stop cannot erase an explicit turn interruption/error
	}
	// A later explicit user turn is independent of a stopped prior goal. Its
	// structured attribution and distinct turn identity establish that boundary.
	if goal.Status != "active" && checkpoint.Scope == "turn" && checkpoint.TaskID != hintTurn && checkpoint.BoundaryOffset > hintOffset && !knownContinuation {
		if turnTrigger != "user" {
			checkpoint.Status, checkpoint.Reason = "unknown", "native-goal-later-turn-ambiguous"
		}
		return checkpoint
	}
	if goal.Status == "active" && (checkpoint.Status == "paused" || checkpoint.Status == "blocked") {
		return checkpoint // explicit turn interruption/errors do not revive work
	}
	checkpoint.TaskID, checkpoint.Scope = "goal:"+strconv.FormatInt(goal.CreatedAt, 10), "goal"
	checkpoint.BoundaryOffset, checkpoint.Sequence = hintOffset, hintSequence
	switch goal.Status {
	case "active":
		checkpoint.Status, checkpoint.Reason = "in-progress", "native-goal-store-active"
	case "complete":
		checkpoint.Status, checkpoint.Reason = "complete", "native-goal-store-complete"
	case "paused":
		checkpoint.Status, checkpoint.Reason = "paused", "native-goal-store-paused"
	default:
		checkpoint.Status, checkpoint.Reason = "blocked", "native-goal-store-stopped"
	}
	return checkpoint
}
