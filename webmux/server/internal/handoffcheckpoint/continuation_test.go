package handoffcheckpoint

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func continuationFixture(t *testing.T) (Continuation, string) {
	t.Helper()
	source, store, destination := sourceFixture(t)
	rollout := filepath.Join(source.NativeHome, filepath.FromSlash(source.Rollout))
	raw, err := os.ReadFile(rollout)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte(`"cwd":"/old/source"`), []byte(`"timestamp":"2026-12-08T01:02:03.456Z","cwd":"/old/source"`), 1)
	if err = os.WriteFile(rollout, raw, 0600); err != nil {
		t.Fatal(err)
	}
	capsule, err := Capture(context.Background(), store, source, allow)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Import(context.Background(), destination, capsule.Receipt, bytes.NewReader(raw), Limits{}, allow); err != nil {
		t.Fatal(err)
	}
	c, err := ReadContinuation(context.Background(), destination, capsule.Receipt, Limits{}, allow)
	if err != nil {
		t.Fatal(err)
	}
	return c, destination
}
func TestContinuationRetainsOriginalAccountingAcrossClockSkewAndExhaustion(t *testing.T) {
	c, _ := continuationFixture(t)
	goal := c.Accounting.Current
	goal.Created--
	goal.Tokens, goal.Seconds = 0, 0
	goal.Budget = c.Accounting.RemainingBudget()
	a, err := c.Next(goal)
	if err != nil || a.Generation != 1 || a.PreviousCheckpoint != c.Imported.Receipt.SHA256 || !reflect.DeepEqual(a.Original, c.Accounting.Original) || a.PriorTokens != 120 || a.PriorSeconds != 30 || a.Current.Created >= a.Original.Created || *a.Current.Budget != 880 {
		t.Fatal(a, err)
	}
	b := c.Imported.Receipt.Binding
	b.CurrentGoal = goal.id()
	b.NativeRevision = digest(mustJSON([]any{b.Thread, goal.id(), digest([]byte(goal.Objective))}))
	if !a.valid(b) {
		t.Fatal("continuation cannot be checkpointed", a, b)
	}
	a.Current.Tokens = 880
	c.Accounting = a
	c.Imported.Receipt.Binding = b
	c.Imported.Receipt.SHA256 = strings.Repeat("f", 64)
	goal.Created--
	goal.Budget = a.RemainingBudget()
	next, err := c.Next(goal)
	if err != nil || next.Generation != 2 || next.PriorTokens != 1000 || *next.Current.Budget != 0 || *next.RemainingBudget() != 0 {
		t.Fatal("original budget reset", next, err)
	}
}
func mustJSON(v any) []byte { raw, _ := json.Marshal(v); return raw }
func TestContinuationRejectsScopeCountersBudgetAndChangedReadiness(t *testing.T) {
	for _, kind := range []string{"objective", "budget", "tokens", "seconds", "active", "thread", "overflow", "workspace", "accounting", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			c, store := continuationFixture(t)
			goal := c.Accounting.Current
			goal.Tokens, goal.Seconds = 0, 0
			goal.Budget = c.Accounting.RemainingBudget()
			switch kind {
			case "objective":
				goal.Objective = "different scope"
			case "budget":
				n := int64(1000)
				goal.Budget = &n
			case "tokens":
				goal.Tokens = 1
			case "seconds":
				goal.Seconds = 1
			case "active":
				goal.Status = "active"
			case "thread":
				goal.Thread = "another-thread"
			case "overflow":
				c.Accounting.Generation = math.MaxUint64
				c.Accounting.PreviousCheckpoint = strings.Repeat("e", 64)
				c.Accounting.PriorTokens = 120
				c.Accounting.PriorSeconds = 30
				n := int64(880)
				c.Accounting.Current.Budget = &n
			case "workspace", "accounting", "revoked":
				check := allow
				if kind == "workspace" {
					os.WriteFile(filepath.Join(c.Imported.Workspace, "untracked.txt"), []byte("changed"), 0600)
				}
				if kind == "accounting" {
					os.WriteFile(filepath.Join(c.Imported.Context, "accounting.json"), []byte(`{}`), 0600)
				}
				if kind == "revoked" {
					check = func() error { return ErrChanged }
				}
				if _, err := ReadContinuation(context.Background(), store, c.Imported.Receipt, Limits{}, check); err == nil {
					t.Fatal("changed continuation admitted")
				}
				return
			}
			if _, err := c.Next(goal); err == nil {
				t.Fatal("invalid native accounting admitted", kind)
			}
		})
	}
}
