//go:build unix

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

func nativePermitFixture(t *testing.T) *nativeCodexHTTPFixture {
	t.Helper()
	return nativeTaskSubjectFixture(t, true)
}
func nativeTaskSubjectFixture(t *testing.T, pin bool) *nativeCodexHTTPFixture {
	t.Helper()
	f := newNativeCodexHTTPFixture(t)
	repo := t.TempDir()
	coordinationGit(t, repo, "init")
	coordinationGit(t, repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "--allow-empty", "-m", "root")
	coordinationGit(t, repo, "remote", "add", "origin", "https://example.test/team/native-task.git")
	f.taskCwd.Store(repo)
	f.profile.AllowMessages = true
	if e := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); e != nil {
		t.Fatal(e)
	}
	if pin {
		admin := token(t, f.s, "owner")
		pinned := request(f.handler, "POST", "/api/coordinator/task-authorities", `{"session_id":"codex:public-one","authority_server_id":"local"}`, admin)
		requireStatus(t, pinned, 200)
	}
	return f
}
func sendNativePermit(f *nativeCodexHTTPFixture, id string) (string, error) {
	f.s.operation.effects.RLock()
	defer f.s.operation.effects.RUnlock()
	return f.s.steerNativeCoordinatorTask(context.Background(), "owner", "public-one", "Preserve the original goal and required validation.", id)
}
func nativePermitTasks(t *testing.T, f *nativeCodexHTTPFixture) plane.TaskInventory {
	t.Helper()
	node, _ := f.s.coordinationNode()
	inventory, e := f.s.sessionCoord.service.TaskInventory(node, "owner", "", "", 100)
	if e != nil {
		t.Fatal(e)
	}
	return inventory
}

func TestNativePermitAcknowledgesWithoutBrokerRecordingAndNeverReplays(t *testing.T) {
	f := nativePermitFixture(t)
	before := len(f.s.sessions.List("owner"))
	detail, e := sendNativePermit(f, "native-review-original")
	if e != nil || !strings.Contains(detail, "native_turn=task-turn-one") {
		t.Fatal(detail, e)
	}
	again, e := sendNativePermit(f, "native-review-original")
	if e != nil || !strings.Contains(again, "retained native acknowledgement") {
		t.Fatal("retry did not retain ACK", again, e)
	}
	f.queuedMu.Lock()
	sends := len(f.steered)
	f.queuedMu.Unlock()
	if sends != 1 {
		t.Fatal("native input repeated", sends)
	}
	inventory := nativePermitTasks(t, f)
	if len(inventory.Tasks) != 1 || inventory.Tasks[0].Pending != nil || inventory.Tasks[0].Custodian.Session != "codex:public-one" || inventory.Tasks[0].ExecutionState != "observed; execution unconfirmed" {
		t.Fatal(inventory)
	}
	if len(f.s.sessions.List("owner")) != before {
		t.Fatal("native steering launched a broker session")
	}
	for _, method := range f.methods() {
		if method == "thread/start" || method == "thread/resume" || strings.Contains(method, "queue/") {
			t.Fatal("native steering altered job lifecycle", method)
		}
	}
}
func TestNativePermitLostAckUsesReadbackAfterNativeConnectionLoss(t *testing.T) {
	f := nativePermitFixture(t)
	f.loseSteerReply.Store(true)
	if _, e := sendNativePermit(f, "native-review-lost-ack"); e == nil {
		t.Fatal("lost ACK became success")
	}
	first := nativePermitTasks(t, f)
	if len(first.Tasks) != 1 || first.Tasks[0].Pending == nil || first.Tasks[0].Pending.NativeTurn != "task-turn-one" {
		t.Fatal(first)
	}
	detail, e := sendNativePermit(f, "native-review-lost-ack")
	if e != nil || !strings.Contains(detail, "recovered without resend") {
		t.Fatal(detail, e)
	}
	f.queuedMu.Lock()
	sends := len(f.steered)
	f.queuedMu.Unlock()
	if sends != 1 {
		t.Fatal("lost native ACK resent input", sends)
	}
	final := nativePermitTasks(t, f)
	if final.Tasks[0].Pending != nil || final.Tasks[0].Custodian != first.Tasks[0].Custodian {
		t.Fatal("readback changed custody", final)
	}
}
func TestNativePermitRefusesChangedTaskAndNativeRejectionWithoutUncertainty(t *testing.T) {
	for _, kind := range []string{"changed-task", "native-rejected", "policy-disabled"} {
		t.Run(kind, func(t *testing.T) {
			f := nativePermitFixture(t)
			switch kind {
			case "changed-task":
				var calls atomic.Int64
				f.taskHook.Store(func() {
					if calls.Add(1) >= 3 {
						f.taskGoalCreation.Store(101)
					}
				})
			case "native-rejected":
				f.rejectSteer.Store(true)
			case "policy-disabled":
				f.profile.AllowMessages = false
				if e := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); e != nil {
					t.Fatal(e)
				}
			}
			_, e := sendNativePermit(f, "native-refused-original")
			var refused *evaluator.SteeringRefused
			if !errors.As(e, &refused) {
				t.Fatal("definite no-input result became uncertainty", e)
			}
			f.queuedMu.Lock()
			sends := len(f.steered)
			f.queuedMu.Unlock()
			if sends != 0 {
				t.Fatal("refused native input was accepted")
			}
			inventory := nativePermitTasks(t, f)
			if len(inventory.Tasks) != 1 || inventory.Tasks[0].Pending != nil {
				t.Fatal("known no-input result left an uncertain claim", inventory)
			}
		})
	}
}
func TestNativeAdoptionReusesExplicitWorkKeyDuringAutonomousSteering(t *testing.T) {
	f := nativePermitFixture(t)
	admin := token(t, f.s, "owner")
	result := request(f.handler, "POST", "/api/coordinator/tasks/adopt", `{"session_id":"codex:public-one","request_id":"explicit-native-intake","work_key":"issue:example/native#7"}`, admin)
	requireStatus(t, result, 200)
	if _, e := sendNativePermit(f, "native-after-explicit-key"); e != nil {
		t.Fatal(e)
	}
	inventory := nativePermitTasks(t, f)
	if len(inventory.Tasks) != 1 || inventory.Tasks[0].Spec.Key != "issue:example/native#7" {
		t.Fatal("native intake aliased task ownership", inventory)
	}
	raw, _ := json.Marshal(inventory)
	if strings.Contains(string(raw), "cursor:") {
		t.Fatal("private native readback cursor leaked")
	}
}

func TestNativeReceiptObservationResolvesOldGoalWithoutNewModelAction(t *testing.T) {
	f := nativePermitFixture(t)
	f.loseSteerReply.Store(true)
	if _, e := sendNativePermit(f, "native-background-readback"); e == nil {
		t.Fatal("lost reply became ACK")
	}
	f.taskGoalCreation.Store(101) // Original goal may finish/change before late readback.
	f.profile.AllowMessages = false
	if e := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); e != nil {
		t.Fatal(e)
	}
	calls := 0
	f.s.observeNativeTaskReceipts(context.Background(), "owner", "public-one", func(task plane.CoordinatorTask) error {
		calls++
		if task.Spec.NativeTask != "goal:100" {
			t.Fatal("reconciliation rebound original task")
		}
		return nil
	})
	inventory := nativePermitTasks(t, f)
	if calls != 1 || inventory.Tasks[0].Pending != nil {
		t.Fatal("background readback did not resolve original input", calls, inventory)
	}
	f.queuedMu.Lock()
	count := len(f.steered)
	f.queuedMu.Unlock()
	if count != 1 {
		t.Fatal("reconciliation resent steering")
	}
}

func TestNativeReceiptMaintenanceWithoutProviderAfterThreadUnloads(t *testing.T) {
	f := nativePermitFixture(t)
	f.loseSteerReply.Store(true)
	if _, err := sendNativePermit(f, "native-unloaded-readback"); err == nil {
		t.Fatal("lost reply became ACK")
	}
	f.statusType.Store("notLoaded")
	f.taskGoalCreation.Store(101)
	f.profile.AllowMessages = false
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	engine, err := f.s.evaluatorFor("owner")
	if err != nil {
		t.Fatal(err)
	}
	before := engine.View().Calls
	f.s.maintainNativeTaskReceipts(context.Background())
	inventory := nativePermitTasks(t, f)
	if len(inventory.Tasks) != 1 || inventory.Tasks[0].Pending != nil {
		t.Fatal("unloaded readback did not resolve pending receipt", inventory)
	}
	view := engine.View()
	receipts := 0
	for _, entry := range view.Entries {
		if entry.Kind == "native_receipt" {
			receipts++
		}
	}
	if receipts != 1 || view.Calls != before {
		t.Fatal("readback audit missing or model called", view)
	}
	f.queuedMu.Lock()
	count := len(f.steered)
	f.queuedMu.Unlock()
	if count != 1 {
		t.Fatal("readback resent native input", count)
	}
}

func TestNativeCoordinatorAdviceExposesMissingAuthorityAndPendingReceipt(t *testing.T) {
	for _, kind := range []string{"unpinned", "local", "uncertain", "scope-changed"} {
		t.Run(kind, func(t *testing.T) {
			f := nativeTaskSubjectFixture(t, kind != "unpinned")
			if kind == "uncertain" || kind == "scope-changed" {
				f.loseSteerReply.Store(kind == "uncertain")
				_, err := sendNativePermit(f, "native-advice-original")
				if (err != nil) != (kind == "uncertain") {
					t.Fatal(err)
				}
				if kind == "scope-changed" {
					f.taskGoalCreation.Store(101)
				}
			}
			f.s.operation.effects.RLock()
			source, err := f.s.coordinatorNativeSource(context.Background(), "owner", "public-one")
			f.s.operation.effects.RUnlock()
			if err != nil {
				t.Fatal(err)
			}
			// A different goal has a distinct origin and can be independently adopted;
			// changing the revision of the same goal must instead retain the conflict.
			if kind == "scope-changed" {
				source.task.ID = "goal:100"
				source.task.Revision = "changed-scope"
			}
			advice, ready, reason := f.s.nativeCoordinatorAdvice(context.Background(), "owner", codexNativeThread{ID: "public-one", Cwd: f.taskCwd.Load().(string)}, source.task, source.assert)
			if kind == "local" {
				if !ready || reason != "" || advice["authority_node_id"] == nil {
					t.Fatal(advice, ready, reason)
				}
			} else if ready || reason == "" {
				t.Fatal("known refusal advertised as steerable", advice, reason)
			}
			if kind == "uncertain" && advice["pending_dispatch"] == nil {
				t.Fatal("model cannot see retained uncertainty", advice)
			}
		})
	}
}

func TestNativePermitSameReviewerRenewsBeforeDistinctBoundedAction(t *testing.T) {
	f := nativePermitFixture(t)
	if _, err := sendNativePermit(f, "native-first-action"); err != nil {
		t.Fatal(err)
	}
	before := nativePermitTasks(t, f).Tasks[0]
	if _, err := sendNativePermit(f, "native-distinct-action"); err != nil {
		t.Fatal("same reviewer could not reuse its acknowledged lease", err)
	}
	after := nativePermitTasks(t, f).Tasks[0]
	if after.Fence != before.Fence || after.Lease.ID != before.Lease.ID || after.Pending != nil || after.Custodian != before.Custodian {
		t.Fatal("renewal changed custody/fence or left pending", before, after)
	}
	f.queuedMu.Lock()
	count := len(f.steered)
	f.queuedMu.Unlock()
	if count != 2 {
		t.Fatal("distinct admitted input count", count)
	}
	if _, err := sendNativePermit(f, "native-distinct-action"); err != nil {
		t.Fatal(err)
	}
	f.queuedMu.Lock()
	count = len(f.steered)
	f.queuedMu.Unlock()
	if count != 2 {
		t.Fatal("retained request replayed", count)
	}
}

func TestNativeReviewerRecoversSameGoalAfterDaemonRestart(t *testing.T) {
	f := nativePermitFixture(t)
	f.s.operation.effects.RLock()
	defer f.s.operation.effects.RUnlock()
	source, err := f.s.coordinatorNativeSource(context.Background(), "owner", "public-one")
	if err != nil {
		t.Fatal(err)
	}
	// Seed the ledger from the previous endpoint, leaving the live enrolled API
	// as the independent source of the current conversation, goal and turn.
	old := source
	old.task.Instance = strings.Repeat("a", 64)
	old.spec = nativeCoordinatorSpec(source.node, "owner", "public-one", old.task)
	old.input.NativeIncarnation = old.task.Instance
	old.input.Ref = old.spec.Original
	registered, err := f.s.registerNativeCoordinatorTask("owner", "previous-daemon-register", "", old)
	if err != nil {
		t.Fatal(err)
	}
	advice, ready, reason := f.s.nativeCoordinatorAdvice(context.Background(), "owner", codexNativeThread{ID: "public-one", Cwd: f.taskCwd.Load().(string)}, source.task, source.assert)
	if !ready || reason != "" {
		t.Fatal("fresh active original goal remained unsteerable", advice, reason)
	}
	receipt, err := f.s.steerNativeCoordinatorTask(context.Background(), "owner", "public-one", "Preserve the original goal and required validation.", "fresh-input-after-restart")
	if err != nil || receipt == "" {
		t.Fatal("recovered reviewer could not steer", receipt, err)
	}
	tasks := nativePermitTasks(t, f).Tasks
	if len(tasks) != 1 || tasks[0].ID != registered.Task.ID || tasks[0].Spec.NativeIncarnation != source.task.Instance || tasks[0].Spec.NativeRevision != registered.Task.Spec.NativeRevision {
		t.Fatal("recovery duplicated or changed the goal", tasks)
	}
}
