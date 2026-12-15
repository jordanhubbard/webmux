package session

import (
	"errors"
	"testing"
)

func TestCheckpointEditsAndDiscardSurviveBrokerRestart(t *testing.T) {
	b, _, s := controlFixture(t, true)
	const owner = "owner"
	b.mu.Lock()
	e := b.entries[s.ID]
	e.value.Recovery.Task = syntheticUnfinishedTask(t)
	b.mu.Unlock()

	initial, err := b.Checkpoints(owner, s.ID)
	if err != nil || !initial.CanCreate || len(initial.Items) != 1 || !initial.Items[0].Automatic {
		t.Fatalf("initial checkpoints = %+v, %v", initial, err)
	}
	auto := initial.Items[0].ID
	if err := b.EditCheckpoint("other", s.ID, auto, "", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other owner delete = %v", err)
	}
	if err := b.EditCheckpoint(owner, s.ID, "", " Before update ", false); err != nil {
		t.Fatal(err)
	}
	list, err := b.Checkpoints(owner, s.ID)
	if err != nil || len(list.Items) != 2 || list.Items[1].Name != "Before update" || list.Items[1].CreatedAt == "" {
		t.Fatalf("created checkpoint = %+v, %v", list, err)
	}
	saved := list.Items[1].ID
	if err := b.EditCheckpoint(owner, s.ID, saved, "Deploy checkpoint", false); err != nil {
		t.Fatal(err)
	}
	if err := b.EditCheckpoint(owner, s.ID, auto, "", true); err != nil {
		t.Fatal(err)
	}
	if err := b.MarkCleanShutdown(); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	next, worker := reopen(t, b)
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	syncRestored(t, next, s.ID)
	syncRestored(t, next, s.ID)
	worker.mu.Lock()
	actions := worker.actions
	worker.mu.Unlock()
	if actions != 0 {
		t.Fatalf("deleted checkpoint launched %d recovery actions", actions)
	}
	// New shell activity no longer identifies the saved Codex conversation.
	next.mu.Lock()
	next.entries[s.ID].value.Recovery.Activity = nil
	next.mu.Unlock()
	list, err = next.Checkpoints(owner, s.ID)
	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "Deploy checkpoint" || !list.Items[0].CanRestore {
		t.Fatalf("reopened checkpoints = %+v, %v", list, err)
	}
	view, err := next.RecoverySummary(owner, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	action, err := uuid()
	if err != nil {
		t.Fatal(err)
	}
	input := RecoveryRequest{
		ID: action, Kind: "native", Confirm: true, Instance: view.Instance,
		Revision: view.State.Revision, HostRevision: view.HostRevision,
	}
	if _, err := next.RestoreCheckpoint(owner, s.ID, auto, input); !errors.Is(err, ErrRecoveryConflict) {
		t.Fatalf("restoring deleted checkpoint = %v", err)
	}
	if result, err := next.RestoreCheckpoint(owner, s.ID, saved, input); err != nil || result.Outcome != "consumed" {
		t.Fatalf("restoring saved checkpoint = %+v, %v", result, err)
	}
	worker.mu.Lock()
	kind, original := worker.lastKind, worker.lastCheckpoint
	task := worker.lastTask
	worker.mu.Unlock()
	if kind != "native-checkpoint-v1" || original == nil ||
		original.NativeSessionID != "cadc08a9-0d73-4b44-af10-084a60b44f5b" ||
		original.Cwd != "/workspace" || original.Command != "" || task != nil {
		t.Fatalf("restore did not retain the original idle conversation: kind=%s, activity=%+v, task=%+v", kind, original, task)
	}
	if err := next.EditCheckpoint(owner, s.ID, saved, "", true); err != nil {
		t.Fatal(err)
	}
	list, err = next.Checkpoints(owner, s.ID)
	if err != nil || len(list.Items) != 0 {
		t.Fatalf("deleted checkpoints = %+v, %v", list, err)
	}
}

func TestCheckpointManagementRetainsLocalOwnerBoundaries(t *testing.T) {
	b, _, s := controlFixture(t, true)
	const owner = "owner"
	b.mu.Lock()
	e := b.entries[s.ID]
	e.value.LocalOwnerManaged = true
	e.value.LocalOwnerAvailable = true
	e.value.Recovery.Task = syntheticUnfinishedTask(t)
	b.mu.Unlock()

	list, err := b.Checkpoints(owner, s.ID)
	if err != nil || !list.CanCreate || len(list.Items) != 1 || !list.Items[0].Automatic {
		t.Fatalf("local owner checkpoints = %+v, %v", list, err)
	}
	if err := b.EditCheckpoint(owner, s.ID, "", "Before restart", false); err != nil {
		t.Fatal(err)
	}
	if err := b.EditCheckpoint(owner, s.ID, list.Items[0].ID, "", true); err != nil {
		t.Fatal(err)
	}
	for _, unavailable := range []bool{true, false} {
		b.mu.Lock()
		e.value.LocalOwnerAvailable = !unavailable
		if !unavailable {
			e.value.LocalStop = &LocalStopIntent{Outcome: "requested"}
		}
		b.mu.Unlock()
		if err := b.EditCheckpoint(owner, s.ID, "", "Unexpected", false); err == nil {
			t.Fatal("checkpoint created while the local owner was unavailable or stopping")
		}
		guarded, err := b.Checkpoints(owner, s.ID)
		if err != nil || guarded.CanCreate || len(guarded.Items) != 0 {
			t.Fatalf("guarded local owner checkpoints = %+v, %v", guarded, err)
		}
	}
}
