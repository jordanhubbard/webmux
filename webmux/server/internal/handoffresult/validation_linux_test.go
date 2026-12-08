//go:build linux

package handoffresult

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

func allow() error { return nil }
func validationFixture(t *testing.T, script string) (plane.CoordinatorTask, Finalized, checkpoint.Imported, Policy, string) {
	t.Helper()
	work, home, store, destination, run := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, dir := range []string{work, home, store, destination, run} {
		if e := os.Chmod(dir, 0700); e != nil {
			t.Fatal(e)
		}
	}
	// Go's temporary path may use a platform alias; the Linux policy requires its
	// canonical private owner directory, matching production helper directories.
	var err error
	run, err = filepath.EvalSymlinks(run)
	if err != nil {
		t.Fatal(err)
	}
	goal := checkpoint.Goal{Thread: "original-thread", Created: 1000, Objective: "Preserve scope and required validation.", Status: "paused", Tokens: 22, Seconds: 1}
	nativeGoal := "goal:1000"
	objective := sha256.Sum256([]byte(goal.Objective))
	scopeRaw, _ := json.Marshal([]any{goal.Thread, nativeGoal, hex.EncodeToString(objective[:])})
	scope := sha256.Sum256(scopeRaw)
	binding := checkpoint.Binding{Purpose: checkpoint.ResultPurpose, Task: strings.Repeat("a", 64), Owner: "owner", SourceNode: strings.Repeat("b", 32), Thread: goal.Thread, OriginalGoal: nativeGoal, CurrentGoal: nativeGoal, NativeRevision: hex.EncodeToString(scope[:]), NativeIncarnation: strings.Repeat("c", 64), ScopeSHA256: hex.EncodeToString(scope[:])}
	rollout := "sessions/2026/12/08/rollout-original-thread.jsonl"
	if err = os.MkdirAll(filepath.Join(home, "sessions/2026/12/08"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, rollout), []byte(`{"type":"session_meta","payload":{"id":"original-thread"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(work, "wanted.txt"), []byte("done"), 0600); err != nil {
		t.Fatal(err)
	}
	current := goal
	current.Status = "complete"
	info, err := os.Stat(work)
	if err != nil {
		t.Fatal(err)
	}
	capsule, err := checkpoint.Capture(context.Background(), store, checkpoint.Source{Binding: binding, Accounting: checkpoint.Accounting{Original: goal, Current: current}, Directory: work, ExpectedDirectory: info, NativeHome: home, Rollout: rollout}, allow)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(capsule.Path)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := checkpoint.Import(context.Background(), destination, capsule.Receipt, bytes.NewReader(raw), checkpoint.Limits{}, allow)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := binaryDigest("/usr/bin/python3")
	if err != nil {
		t.Fatal(err)
	}
	p := Policy{Contract: PolicyContract, Scope: binding.ScopeSHA256, Seconds: 5, Checks: []Check{{Command: []string{"/usr/bin/python3", "-c", script}, BinarySHA256: hash}}}
	result := plane.HandoffResult{Checkpoint: capsule.Receipt.SHA256, Accounting: capsule.Receipt.AccountingSHA256}
	task := plane.CoordinatorTask{ID: binding.Task, Owner: "owner", Spec: plane.TaskSpec{NativeRevision: binding.ScopeSHA256}, Handoff: &plane.TaskHandoff{State: "result-ready", AcceptancePolicy: p.Digest(), Result: &result}}
	return task, Finalized{Result: result, Capsule: capsule}, imported, p, run
}
func TestIndependentValidationOnceAndLostReply(t *testing.T) {
	script := `from pathlib import Path; p=Path('count'); p.write_text(str(int(p.read_text())+1) if p.exists() else '1'); assert Path('wanted.txt').read_text() == 'done'; print('validated')`
	task, result, imported, p, run := validationFixture(t, script)
	first, err := Validate(context.Background(), task, result, imported, p, run, allow)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Validate(context.Background(), task, result, imported, p, run, allow)
	if err != nil || again.Digest() != first.Digest() {
		t.Fatal("lost reply did not reconcile", again, err)
	}
	count, err := os.ReadFile(filepath.Join(imported.Workspace, "count"))
	if err != nil || string(count) != "1" {
		t.Fatal("validation command replayed", string(count), err)
	}
	original, err := os.ReadFile(result.Capsule.Path)
	if err != nil || len(original) == 0 {
		t.Fatal("sealed result changed", err)
	}
}
func TestFailedOrChangedValidationCannotProduceAcceptance(t *testing.T) {
	for _, kind := range []string{"command-fails", "policy", "executable", "worktree", "unknown-attempt", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			script := `from pathlib import Path; Path('executed').write_text('once'); assert Path('wanted.txt').read_text() == 'done'`
			if kind == "command-fails" {
				script += `; raise SystemExit(7)`
			}
			task, result, imported, p, run := validationFixture(t, script)
			assert := allow
			switch kind {
			case "policy":
				p.Seconds++
			case "executable":
				p.Checks[0].BinarySHA256 = strings.Repeat("e", 64)
				task.Handoff.AcceptancePolicy = p.Digest()
			case "worktree":
				imported.Workspace = filepath.Dir(imported.Workspace)
			case "unknown-attempt":
				os.WriteFile(filepath.Join(run, "validation-started"), []byte("prior uncertain attempt"), 0600)
			case "revoked":
				assert = func() error { return ErrValidation }
			}
			if _, err := Validate(context.Background(), task, result, imported, p, run, assert); err == nil {
				t.Fatal("invalid validation accepted", kind)
			}
			if kind != "command-fails" {
				if _, err := os.Stat(filepath.Join(imported.Workspace, "executed")); !os.IsNotExist(err) {
					t.Fatal("rejected policy executed", kind, err)
				}
			} else {
				if _, err := Validate(context.Background(), task, result, imported, p, run, allow); err == nil {
					t.Fatal("failed validation produced acceptance")
				}
			}
		})
	}
}
