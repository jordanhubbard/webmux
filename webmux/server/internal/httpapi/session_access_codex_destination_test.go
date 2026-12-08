package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
)

func reserveRoutingDestination(t *testing.T, s *plane.Service, thread string) plane.DestinationHandoff {
	t.Helper()
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	original := plane.Ref{Node: a, Owner: "owner", Session: "codex:" + thread, Incarnation: strings.Repeat("c", 32)}
	scope, _ := json.Marshal([]any{thread, "goal:100", strings.Repeat("d", 64)})
	sha := sha256.Sum256(scope)
	revision := hex.EncodeToString(sha[:])
	now := time.Now().UTC()
	domain := executiondomain.Identity{Unit: "webmux-work-" + strings.Repeat("e", 32) + ".service", Invocation: strings.Repeat("f", 32), Boot: "boot", Device: 3, Inode: 4}
	domain.Group = "/private/" + domain.Unit
	task := plane.CoordinatorTask{Contract: plane.TaskContract, ID: strings.Repeat("1", 64), Authority: a, Owner: "owner", Project: "repository:one", Revision: 4, Fence: 1, Created: now, Updated: now, Custodian: original, Spec: plane.TaskSpec{Key: "original", Scope: "Preserve original task", Runtime: "codex", Transport: "native-codex", Original: original, ExecutionHost: "source", NativeSession: thread, NativeTask: "goal:100", NativeRevision: revision, NativeIncarnation: strings.Repeat("c", 64)}}
	task.Handoff = &plane.TaskHandoff{ID: "handoff-routing-test", State: "source-stopped", Fence: 1, Source: original, Destination: plane.Ref{Node: b, Owner: "owner", Session: "receiver", Incarnation: strings.Repeat("2", 32)}, Domain: domain, Checkpoint: strings.Repeat("3", 64), GoalAccounting: strings.Repeat("4", 64), AcceptancePolicy: strings.Repeat("5", 64), Stop: &executiondomain.StopReceipt{Source: domain, Frozen: true, VerifiedAt: now, Verification: "pinned-cgroup-empty-after-manager-stop"}, Created: now, Updated: now}
	cp := checkpoint.Receipt{Contract: checkpoint.Contract, SHA256: task.Handoff.Checkpoint, ManifestSHA256: strings.Repeat("6", 64), AccountingSHA256: task.Handoff.GoalAccounting, Bytes: 1024, Entries: 2, Binding: checkpoint.Binding{Task: task.ID, Owner: "owner", SourceNode: a, Thread: thread, OriginalGoal: "goal:100", CurrentGoal: "goal:100", NativeRevision: revision, ScopeSHA256: revision, NativeIncarnation: task.Spec.NativeIncarnation}}
	launch := plane.DestinationLaunch{Binary: "/private/codex", BinarySHA256: strings.Repeat("7", 64), AccountHome: "/private/account", NativeHome: "/private/native", RuntimeBase: "/private/runtime", SupervisorDirectory: "/private/supervisor", ImportStore: "/private/capsules"}
	if _, err := s.PinTaskAuthority(b, "owner", task.Project, a); err != nil {
		t.Fatal(err)
	}
	r, err := s.ReserveHandoffDestination(b, "owner", task, cp, launch)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestManagedCodexDestinationQuarantineBlocksSharedHistoryAndHeldInput(t *testing.T) {
	r, base, _, _ := managedRoutingFixture(t)
	ctx := context.Background()
	allow := func() error { return nil }
	row, _, err := r.Read(ctx, "owner", "ordinary", allow)
	if err != nil {
		t.Fatal(err)
	}
	// Capture a closure before the reservation; it must recheck at dispatch.
	held, err := r.CoordinatorTask(ctx, "owner", row, allow)
	if err != nil {
		t.Fatal(err)
	}
	before, err := r.Check("owner", allow)
	if err != nil {
		t.Fatal(err)
	}
	reserveRoutingDestination(t, r.server.sessionCoord.service, row.ID)
	after, err := r.Check("owner", allow)
	if err != nil || before == after {
		t.Fatal("reservation did not invalidate prior views", err)
	}
	reads, writes := base.reads, base.writes
	if _, _, err = r.Read(ctx, "owner", row.ID, allow); err == nil {
		t.Fatal("reserved history readable")
	}
	if _, err = r.QueueObserved(ctx, "owner", row, "message", "Resume paused goal", allow); err == nil {
		t.Fatal("reserved conversation writable")
	}
	if _, err = r.Task(ctx, "owner", row, allow); err == nil {
		t.Fatal("reserved task exposed")
	}
	if _, err = r.PendingReviews(ctx, "owner", row.ID, allow); err == nil {
		t.Fatal("reserved reviews exposed")
	}
	if _, err = r.CoordinatorTask(ctx, "owner", row, allow); err == nil {
		t.Fatal("reserved coordinator exposed")
	}
	if _, err = held.Steer(ctx, "id", "Resume", allow); err == nil {
		t.Fatal("held input crossed reservation")
	}
	if base.reads != reads || base.writes != writes {
		t.Fatal("quarantined request reached shared endpoint")
	}
	inventory, err := r.Inventory(ctx, "owner", allow)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range inventory.Pages {
		for _, v := range page {
			if v.ID == row.ID {
				t.Fatal("inventory exposed reserved history")
			}
		}
	}
	loaded, err := r.Loaded(ctx, "owner", allow)
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range loaded.Pages {
		for _, v := range page {
			if v.ID == row.ID {
				t.Fatal("loaded catalog exposed reserved history")
			}
		}
	}
	listed, err := r.List(ctx, "owner", "", allow)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range listed.Threads {
		if v.ID == row.ID {
			t.Fatal("list exposed reserved history")
		}
	}
	activity, err := r.Activity(ctx, "owner", allow)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range activity.Rows {
		if v.Thread.ID == row.ID {
			t.Fatal("reviewer activity exposed reserved history")
		}
	}
	if !inventory.Partial || !loaded.Partial || !activity.Partial {
		t.Fatal("quarantine reported complete coverage")
	}
	fences, err := r.server.sessionCoord.service.DestinationRoutingFences("another-owner")
	if err != nil || len(fences) != 1 || fences[0].Published() {
		t.Fatal("foreign owner shared history not excluded", err)
	}
}
