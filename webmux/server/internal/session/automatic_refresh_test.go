package session

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

// The extra wire field is ignored by pre-fix readers. It represents a worker's
// explicit before-consumption refusal, never an ambiguous transport outcome.
type refreshControlProcess struct{ *controlProcess }

func (p *refreshControlProcess) RecoveryRPC(ctx context.Context, request recovery.RPCRequest) recovery.RPCResponse {
	response := p.controlProcess.RecoveryRPC(ctx, request)
	if request.Operation == "action" && response.Error != "" && response.Outcome == "rejected" {
		raw, _ := json.Marshal(response)
		var fields map[string]any
		_ = json.Unmarshal(raw, &fields)
		fields["retry"] = "refresh-same-task"
		fields["refusal_stage"] = "checkpoint-publication"
		raw, _ = json.Marshal(fields)
		_ = json.Unmarshal(raw, &response)
	}
	return response
}
func TestPlannedRecoveryRefreshesExplicitlyRejectedSameTask(t *testing.T) {
	log, err := os.CreateTemp(t.TempDir(), "refusal-*.log")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	const privateError = "refused at private fixture path with native session details"
	b, store, _ := fixture(t)
	b.logger = slog.New(slog.NewTextHandler(log, nil))
	enableLogging(t, store)
	p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting", nativeEvidence: "process-state", configuration: boundTaskConfiguration(t), task: syntheticUnfinishedTask(t)}
	wrapped := &refreshControlProcess{p}
	b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
		p.key = request.RecoveryKey
		return wrapped, nil
	}
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	e := b.entries[s.ID]
	r := e.run
	b.mu.Unlock()
	e.logOperation.Lock()
	p.mu.Lock()
	p.actionError = privateError
	p.actionOutcome = "rejected"
	p.mu.Unlock()
	b.mu.Lock()
	r.startupTaskRecovery = true
	b.uncleanExit = false
	b.mu.Unlock()
	e.logOperation.Unlock()
	b.syncRecovery(e, r)
	p.mu.Lock()
	first := p.actions
	p.actionError = ""
	p.task.SourceBytes++
	p.task.SourceDigest = "1111111111111111111111111111111111111111111111111111111111111111"
	p.revision++
	p.mu.Unlock()
	if first != 1 {
		t.Fatal("first automatic action not rejected once", first)
	}
	b.syncRecovery(e, r)
	p.mu.Lock()
	actions := p.actions
	p.mu.Unlock()
	b.mu.Lock()
	intent := e.value.Recovery.Intent
	b.mu.Unlock()
	if actions != 2 || intent == nil || intent.Outcome != "consumed" {
		t.Fatalf("fresh same task stayed stranded after explicit rejection: actions=%d intent=%+v", actions, intent)
	}
	output, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	lines := string(output)
	if strings.Count(lines, "automatic recovery action rejected") != 1 ||
		!strings.Contains(lines, "stage=checkpoint-publication refresh_requested=true") || strings.Contains(lines, privateError) {
		t.Fatalf("incorrect or unredacted refusal diagnostic: %s", output)
	}
}

func TestAutomaticRefreshRequiresOriginalSubjectAndDefiniteLineage(t *testing.T) {
	for _, name := range []string{"advanced", "unchanged", "complete", "paused", "blocked", "unknown", "new task", "reused boundary", "worker", "manual intent", "uncertain", "consumed", "policy pause", "profile", "runtime", "rewritten"} {
		t.Run(name, func(t *testing.T) {
			task := syntheticUnfinishedTask(t)
			configuration := boundTaskConfiguration(t)
			configuration.Roots["HOME"] = "/original-home"
			a := &recovery.Activity{CLI: "codex", NativeSessionID: task.NativeSessionID, NativeStateFile: task.SourceFile, Cwd: "/original", NativeEvidence: "process-state", Configuration: configuration}
			state := &recovery.State{Activity: a, Task: task.Clone(), Intent: &recovery.Intent{ID: "original-intent", Outcome: "rejected"}}
			control := &recovery.Event{Mode: "waiting", Instance: "original-worker"}
			r := &run{recoveryRevision: 8, autoRefresh: &automaticRefresh{intent: "original-intent", instance: control.Instance, hostRevision: 7, task: task.Clone(), activity: automaticSubject(a)}}
			recording := true
			switch name {
			case "unchanged":
				r.recoveryRevision = 7
			case "complete", "paused", "blocked", "unknown":
				state.Task.Status = name
			case "new task":
				state.Task.TaskID = "other-task"
			case "reused boundary":
				state.Task.Sequence++
				state.Task.SourceBytes++
				state.Task.BoundaryOffset++
			case "worker":
				control.Instance = "replacement-worker"
			case "manual intent":
				state.Intent.ID = "manual-intent"
			case "uncertain", "consumed":
				state.Intent.Outcome = name
			case "policy pause":
				recording = false
			case "profile":
				state.Activity.Configuration.Roots["HOME"] = "/different-home"
			case "runtime":
				state.Activity.Configuration.Executable = &recovery.NativeExecutable{Path: "/new-runtime", SHA256: "different"}
			case "rewritten":
				state.Task.SourceDigest = "1111111111111111111111111111111111111111111111111111111111111111"
			}
			if got := r.sameTaskRefresh(state, control, recording); got != (name == "advanced") {
				t.Fatal("incorrect refresh admission", name, got)
			}
		})
	}
}

func TestAutomaticRecoveryDoesNotRefreshLegacyOrUncertainRefusals(t *testing.T) {
	for _, outcome := range []string{"rejected", "uncertain", ""} {
		t.Run(outcome, func(t *testing.T) {
			b, p, s := controlFixture(t, true)
			b.mu.Lock()
			e := b.entries[s.ID]
			r := e.run
			b.mu.Unlock()
			e.logOperation.Lock()
			p.mu.Lock()
			p.actionError = "preflight failed or reply lost"
			p.actionOutcome = outcome
			p.mu.Unlock()
			b.mu.Lock()
			r.startupTaskRecovery = true
			b.mu.Unlock()
			e.logOperation.Unlock()
			b.syncRecovery(e, r)
			p.mu.Lock()
			p.actionError = ""
			p.task.SourceBytes++
			p.revision++
			p.mu.Unlock()
			b.syncRecovery(e, r)
			p.mu.Lock()
			actions := p.actions
			p.mu.Unlock()
			if actions != 1 {
				t.Fatal("unproven refusal retried", outcome, actions)
			}
		})
	}
}

func TestAutomaticRefreshBindsNativeGoalIncarnation(t *testing.T) {
	for _, change := range []string{"revision", "identity", "store", "older"} {
		t.Run(change, func(t *testing.T) {
			task := syntheticUnfinishedTask(t)
			task.NativeGoal = &recovery.NativeGoalState{ID: "32a3c367-e606-4ad4-8864-9505e91309a4", Store: filepath.Join(t.TempDir(), "goals_1.sqlite"), ThreadID: task.NativeSessionID, CreatedAt: 1000, UpdatedAt: 1001, Status: "active"}
			a := &recovery.Activity{CLI: "codex", Configuration: boundTaskConfiguration(t), NativeSessionID: task.NativeSessionID, NativeEvidence: "process-state"}
			state := &recovery.State{Activity: a, Task: task.Clone(), Intent: &recovery.Intent{ID: "original", Outcome: "rejected"}}
			control := &recovery.Event{Mode: "waiting", Instance: "worker"}
			r := &run{recoveryRevision: 8, autoRefresh: &automaticRefresh{intent: "original", instance: "worker", hostRevision: 7, task: task.Clone(), activity: automaticSubject(a)}}
			switch change {
			case "revision":
				state.Task.NativeGoal.UpdatedAt++
			case "identity":
				state.Task.NativeGoal.ID = "6d238b42-9ce6-4fd8-aea7-6ae5ad63972c"
			case "store":
				state.Task.NativeGoal.Store = filepath.Join(t.TempDir(), "goals_1.sqlite")
			case "older":
				state.Task.NativeGoal.UpdatedAt--
			}
			if got := r.sameTaskRefresh(state, control, true); got != (change == "revision") {
				t.Fatal("wrong native goal incarnation refreshed", change, got)
			}
		})
	}
}

type interveningIntentProcess struct {
	*refreshControlProcess
	intervene func()
}

func (p *interveningIntentProcess) RecoveryRPC(ctx context.Context, request recovery.RPCRequest) recovery.RPCResponse {
	response := p.refreshControlProcess.RecoveryRPC(ctx, request)
	if request.Operation == "action" && p.intervene != nil {
		p.intervene()
	}
	return response
}
func TestAutomaticRejectionCannotOverwriteInterveningManualIntent(t *testing.T) {
	b, store, _ := fixture(t)
	enableLogging(t, store)
	p := &controlProcess{fakeProcess: fake(), revision: 7, mode: "waiting", nativeEvidence: "process-state", configuration: boundTaskConfiguration(t), task: syntheticUnfinishedTask(t), actionError: "stale evidence", actionOutcome: "rejected"}
	wrapped := &interveningIntentProcess{refreshControlProcess: &refreshControlProcess{p}}
	b.launch = func(request terminal.LaunchRequest, _ string) (process, error) {
		p.key = request.RecoveryKey
		return wrapped, nil
	}
	s, err := b.Create("owner", CreateRequest{Transport: "local", Hostname: "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	e := b.entries[s.ID]
	r := e.run
	b.mu.Unlock()
	e.logOperation.Lock()
	wrapped.intervene = func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		e.value.Recovery.Intent = &recovery.Intent{ID: "new-manual-intent", Hash: "manual-hash", Outcome: "requested"}
	}
	b.mu.Lock()
	r.startupTaskRecovery = true
	b.mu.Unlock()
	e.logOperation.Unlock()
	b.syncRecovery(e, r)
	b.mu.Lock()
	defer b.mu.Unlock()
	if e.value.Recovery.Intent.ID != "new-manual-intent" || e.value.Recovery.Intent.Outcome != "requested" || r.autoRefresh != nil {
		t.Fatal("old response replaced manual lineage", e.value.Recovery.Intent, r.autoRefresh)
	}
}
