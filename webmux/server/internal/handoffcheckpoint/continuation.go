package handoffcheckpoint

import (
	"bufio"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

// Continuation is verified pre-execution input, not a stop or start permit. Its
// private context excludes native authentication and unrelated conversations.
type Continuation struct {
	Imported      Imported
	Accounting    Accounting
	Rollout       string
	RolloutSHA256 string
	RolloutBytes  int64
	ThreadCreated int64
}

// ReadContinuation verifies the complete imported workspace/context before
// projecting its accounting and native session anchor. The caller must retain
// destination reservation, source-stop authority and the ordinary-input fence.
func ReadContinuation(ctx context.Context, store string, expected Receipt, limits Limits, assert func() error) (Continuation, error) {
	var out Continuation
	if expected.Binding.Purpose != "" {
		return out, ErrUnsupported
	}
	imported, err := VerifyImported(ctx, store, expected, limits, assert)
	if err != nil {
		return out, err
	}
	root, err := os.OpenRoot(imported.Directory)
	if err != nil {
		return out, err
	}
	defer root.Close()
	raw, err := readBounded(root, "manifest.json", maxManifest)
	if err != nil || digest(raw) != expected.ManifestSHA256 {
		return out, ErrChanged
	}
	var manifest Manifest
	if strictJSON(raw, &manifest) != nil || manifest.Binding != expected.Binding || len(manifest.Entries) < 2 {
		return out, ErrInvalid
	}
	raw, err = readBounded(root, "context/accounting.json", maxGoal)
	if err != nil || digest(raw) != expected.AccountingSHA256 {
		return out, ErrChanged
	}
	var accounting Accounting
	if strictJSON(raw, &accounting) != nil || !accounting.valid(expected.Binding) {
		return out, ErrInvalid
	}
	rollout, err := openSource(root, filepath.FromSlash("context/rollout.jsonl"))
	if err != nil {
		return out, err
	}
	defer rollout.Close()
	line, err := bufio.NewReaderSize(rollout, (1<<20)+1).ReadSlice('\n')
	if err != nil || len(line) > 1<<20 {
		return out, ErrUnsupported
	}
	var meta struct {
		Type    string `json:"type"`
		Payload struct {
			ID        string `json:"id"`
			Timestamp string `json:"timestamp"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &meta) != nil || meta.Type != "session_meta" || meta.Payload.ID != expected.Binding.Thread {
		return out, ErrInvalid
	}
	created, err := time.Parse(time.RFC3339Nano, meta.Payload.Timestamp)
	if err != nil || created.Unix() <= 0 {
		return out, ErrUnsupported
	}
	if err = guard(ctx, assert); err != nil {
		return out, err
	}
	entry := manifest.Entries[1]
	return Continuation{Imported: imported, Accounting: accounting, Rollout: manifest.Rollout, RolloutSHA256: entry.SHA256, RolloutBytes: entry.Bytes, ThreadCreated: created.Unix()}, nil
}

// Next accounts for a newly restored paused native goal. Its native counters
// start at zero, but the canonical original budget and cumulative usage do not.
// No wall-clock ordering of native goal IDs is assumed across hosts.
func (c Continuation) Next(goal Goal) (Accounting, error) {
	a, b := c.Accounting, c.Imported.Receipt.Binding
	if b.Purpose != "" || !a.valid(b) || !hexText(c.Imported.Receipt.SHA256, 32) || a.Generation == math.MaxUint64 || !goal.valid() || goal.Thread != b.Thread || goal.Objective != a.Original.Objective || goal.Status != "paused" || goal.Tokens != 0 || goal.Seconds != 0 || !reflect.DeepEqual(goal.Budget, a.RemainingBudget()) {
		return Accounting{}, ErrInvalid
	}
	return Accounting{Generation: a.Generation + 1, PreviousCheckpoint: c.Imported.Receipt.SHA256, Original: a.Original, Current: goal, PriorTokens: a.PriorTokens + a.Current.Tokens, PriorSeconds: a.PriorSeconds + a.Current.Seconds}, nil
}
