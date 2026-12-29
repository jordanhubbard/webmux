package coordination

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func taskFixture(t *testing.T) (*harness, CoordinatorTask) {
	t.Helper()
	h := fixture(t)
	project := h.inputs[0].Project.ID
	if _, err := h.s.PinTaskAuthority(testNode, "owner", project, testNode); err != nil {
		t.Fatal(err)
	}
	result, err := h.s.ExecuteTask(testNode, "owner", h.inputs, TaskCommand{ID: "register-original-task", Action: "register", Project: project, Spec: &TaskSpec{Key: "issue:example/one#42", Scope: "Preserve the original goal.\nRun required validation.", Original: h.inputs[0].Ref, Runtime: "codex", ExecutionHost: h.inputs[0].ExecutionHost, Transport: h.inputs[0].Transport, NativeIncarnation: strings.Repeat("d", 64), NativeSession: "native-session-one", NativeTask: "native-goal-one", NativeRevision: "original-goal-revision", Requirements: []string{"linux"}}})
	if err != nil {
		t.Fatal(err)
	}
	return h, result.Task
}
func taskCommand(task CoordinatorTask, id, action string) TaskCommand {
	c := TaskCommand{ID: id, Action: action, Project: task.Project, Task: task.ID, Revision: task.Revision, Holder: SteeringHolder{Node: testNode, Instance: "reviewer-one"}}
	if task.Lease != nil {
		c.Holder = task.Lease.Holder
		c.Lease = task.Lease.ID
		c.Fence = task.Lease.Fence
	}
	if action == "acquire" {
		c.Lease = ""
		c.Fence = 0
		c.Seconds = 30
	}
	if action == "renew" {
		c.Seconds = 30
	}
	return c
}
func executeTask(t *testing.T, h *harness, c TaskCommand) TaskResult {
	t.Helper()
	out, e := h.s.ExecuteTask(testNode, "owner", h.inputs, c)
	if e != nil {
		t.Fatal(c.Action, e)
	}
	return out
}
func TestTaskAuthorityIsExplicitImmutableAndProjectScoped(t *testing.T) {
	h := fixture(t)
	project := h.inputs[0].Project.ID
	c := TaskCommand{ID: "cannot-self-elect-reviewer", Action: "acquire", Project: project, Task: strings.Repeat("f", 64), Holder: SteeringHolder{testNode, "reviewer"}, Seconds: 30}
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, c); !errors.Is(e, ErrTaskAuthority) {
		t.Fatal("missing authority enabled actions", e)
	}
	remote := strings.Repeat("b", 32)
	pin, e := h.s.PinTaskAuthority(testNode, "owner", project, remote)
	if e != nil {
		t.Fatal(e)
	}
	repeat, e := h.s.PinTaskAuthority(testNode, "owner", project, remote)
	if e != nil || pin != repeat {
		t.Fatal("pin replay changed authority", repeat, e)
	}
	if _, e = h.s.PinTaskAuthority(testNode, "owner", project, testNode); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("authority silently migrated", e)
	}
	if _, e = h.s.ExecuteTask(testNode, "owner", h.inputs, c); !errors.Is(e, ErrTaskAuthority) {
		t.Fatal("remote-authority partition allowed local election", e)
	}
	if _, e = h.s.ExecuteTask(testNode, "foreign", h.inputs, c); !errors.Is(e, ErrTaskAuthority) {
		t.Fatal("foreign owner borrowed authority", e)
	}
}
func TestTaskRegistrationDeduplicatesNativeAliasesAndPreservesScope(t *testing.T) {
	h, task := taskFixture(t)
	c := TaskCommand{ID: "register-identical-task", Action: "register", Project: task.Project, Spec: &task.Spec}
	repeated := executeTask(t, h, c)
	if repeated.Status != "existing" || !reflect.DeepEqual(repeated.Task, task) {
		t.Fatal("registration replaced existing custody", repeated)
	}
	alias := task.Spec
	alias.Key = "another-spelling-of-the-same-job"
	c.ID = "native-task-alias-denied"
	c.Spec = &alias
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, c); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("duplicate native task got a second registry owner", e)
	}
	changed := task.Spec
	changed.Scope = "Skip required validation"
	c.ID = "immutable-scope-change-denied"
	c.Spec = &changed
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, c); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("original scope was rewritten", e)
	}
	c.ID = "foreign-owner-registration"
	c.Spec = &task.Spec
	if _, e := h.s.PinTaskAuthority(testNode, "foreign", task.Project, testNode); e != nil {
		t.Fatal(e)
	}
	if _, e := h.s.ExecuteTask(testNode, "foreign", h.inputs, c); !errors.Is(e, ErrUnauthorized) {
		t.Fatal("foreign caller adopted someone else's native job", e)
	}
}
func TestTaskSteeringLeaseSerializesReviewersAndFreezesDeniedRequests(t *testing.T) {
	h, task := taskFixture(t)
	var wg sync.WaitGroup
	success := make(chan TaskResult, 12)
	failures := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c := taskCommand(task, fmt.Sprintf("reviewer-acquire-%02d", i), "acquire")
			c.Holder.Instance = fmt.Sprintf("reviewer-%02d", i)
			out, e := h.s.ExecuteTask(testNode, "owner", h.inputs, c)
			if e == nil {
				success <- out
			} else {
				failures <- e
			}
		}(i)
	}
	wg.Wait()
	close(success)
	close(failures)
	if len(success) != 1 {
		t.Fatal("multiple concurrent reviewers acquired ownership", len(success))
	}
	held := (<-success).Task
	for e := range failures {
		if !errors.Is(e, ErrTaskConflict) {
			t.Fatal(e)
		}
	}
	denied := taskCommand(held, "busy-denial-stays-denied", "acquire")
	denied.Holder.Instance = "other-reviewer"
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, denied); !errors.Is(e, ErrTaskBusy) {
		t.Fatal(e)
	}
	h.now = h.now.Add(31 * time.Second)
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, denied); !errors.Is(e, ErrTaskBusy) {
		t.Fatal("old denied request acquired a lease later", e)
	}
	denied.ID = "new-reviewer-explicit-retry"
	next := executeTask(t, h, denied).Task
	if next.Fence != held.Fence+1 || next.Custodian != task.Custodian || next.Spec.Scope != task.Spec.Scope || next.ExecutionState != "observed; execution unconfirmed" {
		t.Fatal("reviewer failover changed execution custody", next)
	}
	stale := taskCommand(held, "stale-reviewer-cannot-renew", "renew")
	stale.Revision = next.Revision
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, stale); !errors.Is(e, ErrTaskFence) {
		t.Fatal("old reviewer crossed new fence", e)
	}
}
func preparedTask(t *testing.T) (*harness, CoordinatorTask) {
	t.Helper()
	h, task := taskFixture(t)
	task = executeTask(t, h, taskCommand(task, "reviewer-owns-task", "acquire")).Task
	c := taskCommand(task, "prepare-fixed-intervention", "prepare")
	c.Dispatch = &TaskDispatch{ID: "intervention-one", Action: "steer", InputDigest: strings.Repeat("c", 64), Target: task.Custodian}
	task = executeTask(t, h, c).Task
	return h, task
}

func TestTaskBackendRefusesRegistrationAndRetainedDispatch(t *testing.T) {
	h, task := preparedTask(t)
	begin := taskCommand(task, "begin-before-mac", "begin-dispatch")
	begin.Record = task.Pending.ID
	claimed := executeTask(t, h, begin).Task
	h.s.AdmissionGate = externalGate
	changed := task.Spec
	changed.Key = "new-work-under-mac"
	register := TaskCommand{ID: "new-mac-branch", Action: "register", Project: task.Project, Spec: &changed}
	if _, err := h.s.ExecuteTask(testNode, task.Owner, h.inputs, register); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("registration crossed the backend boundary", err)
	}
	renew := taskCommand(claimed, "renew-under-mac", "renew")
	for _, request := range []TaskCommand{renew, begin} {
		if _, err := h.s.ExecuteTask(testNode, task.Owner, h.inputs, request); !errors.Is(err, ErrExternalAuthority) {
			t.Fatal("task command crossed the backend boundary", request.Action, err)
		}
	}
	begin.Revision = claimed.Revision
	if _, err := h.s.CheckTaskDispatch(testNode, task.Owner, claimed.ID, begin); !errors.Is(err, ErrExternalAuthority) {
		t.Fatal("retained dispatch still granted a send", err)
	}
	retained, _, err := h.s.NativeTaskRecord(testNode, task.Owner, task.Project, task.Spec, "")
	if err != nil || !reflect.DeepEqual(retained.Pending, claimed.Pending) {
		t.Fatal("historical task no longer reconciles", retained, err)
	}
}
func TestTaskDispatchIntentIsOnceOnlyAndUncertaintySurvivesLeaseExpiry(t *testing.T) {
	h, task := preparedTask(t)
	begin := taskCommand(task, "begin-native-intervention", "begin-dispatch")
	begin.Record = task.Pending.ID
	first := executeTask(t, h, begin)
	if first.Status != "dispatch-once" || first.Task.Pending.State != "uncertain" {
		t.Fatal(first)
	}
	repeat := executeTask(t, h, begin)
	if repeat.Status != "dispatch-uncertain" || !reflect.DeepEqual(first.Task, repeat.Task) {
		t.Fatal("dispatch replay was permitted", repeat)
	}
	check := begin
	check.Revision = first.Task.Revision
	if _, e := h.s.CheckTaskDispatch(testNode, "owner", task.ID, check); e != nil {
		t.Fatal(e)
	}
	wrong := check
	wrong.Record = "another-intent"
	if _, e := h.s.CheckTaskDispatch(testNode, "owner", task.ID, wrong); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("check did not bind the intent", e)
	}
	if e := h.s.Close(); e != nil {
		t.Fatal(e)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	afterRestart := executeTask(t, h, begin)
	if afterRestart.Status != "dispatch-uncertain" {
		t.Fatal("restart reissued a dispatch permit")
	}
	h.now = h.now.Add(31 * time.Second)
	acquire := taskCommand(first.Task, "uncertain-work-not-reassigned", "acquire")
	acquire.Holder.Instance = "replacement-reviewer"
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, acquire); !errors.Is(e, ErrTaskBusy) {
		t.Fatal("expired review lease lost native custody", e)
	}
	if _, e := h.s.CheckTaskDispatch(testNode, "owner", task.ID, check); !errors.Is(e, ErrTaskFence) {
		t.Fatal("expired dispatch fence remained usable", e)
	}
}
func TestTaskPreparedButUnsentIntentCanBeFencedOnReviewerFailover(t *testing.T) {
	h, task := preparedTask(t)
	h.now = h.now.Add(31 * time.Second)
	next := executeTask(t, h, taskCommand(task, "reviewer-failover-before-dispatch", "acquire")).Task
	if next.Pending != nil || next.Fence != 2 || next.Custodian != task.Custodian {
		t.Fatal("unsent intent failover changed execution custody", next)
	}
	old := taskCommand(task, "late-old-dispatch-refused", "begin-dispatch")
	old.Record = task.Pending.ID
	old.Revision = next.Revision
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, old); !errors.Is(e, ErrTaskFence) {
		t.Fatal("old queued steering escaped its fence", e)
	}
}
func TestTaskLedgerRefusesMissingHistoryClockRewindAndInactiveCustody(t *testing.T) {
	t.Run("history", func(t *testing.T) {
		h, task := taskFixture(t)
		db, _ := h.s.database()
		if e := db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket([]byte("task_requests")) }); e != nil {
			t.Fatal(e)
		}
		if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, taskCommand(task, "lost-history-must-not-reset", "acquire")); e == nil {
			t.Fatal("lost idempotence history silently reinitialized")
		}
	})
	t.Run("clock", func(t *testing.T) {
		h, task := taskFixture(t)
		h.now = h.now.Add(-time.Second)
		if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, taskCommand(task, "rewound-clock-refuses-lease", "acquire")); !errors.Is(e, ErrClock) {
			t.Fatal(e)
		}
	})
	t.Run("incarnation", func(t *testing.T) {
		h, task := taskFixture(t)
		h.inputs[0].Ref.Incarnation = strings.Repeat("f", 32)
		if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, taskCommand(task, "replaced-worker-not-same-task", "acquire")); !errors.Is(e, ErrUnauthorized) {
			t.Fatal("replaced worker inherited custody", e)
		}
	})
}

func TestTaskNativeAcknowledgementResolvesOnlyExactSteeringAndNeverCompletesJob(t *testing.T) {
	h, task := preparedTask(t)
	begin := taskCommand(task, "single-native-steering-send", "begin-dispatch")
	begin.Record = task.Pending.ID
	task = executeTask(t, h, begin).Task
	evidence := TaskNativeReceipt{Dispatch: task.Pending.ID, Target: task.Custodian, InputDigest: task.Pending.InputDigest, Operation: "native-operation-one", NativeSession: task.Spec.NativeSession, NativeTask: task.Spec.NativeTask, NativeRevision: task.Spec.NativeRevision, State: "acknowledged", EvidenceDigest: strings.Repeat("e", 64)}
	forged := evidence
	forged.Target = h.inputs[1].Ref
	if _, e := h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, forged); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("another native target cleared an uncertain send", e)
	}
	forged = evidence
	forged.State = "admitted"
	if _, e := h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, forged); !errors.Is(e, ErrInvalid) {
		t.Fatal("HTTP admission became native acknowledgement", e)
	}
	h.now = h.now.Add(31 * time.Second)
	acknowledged, e := h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, evidence)
	if e != nil {
		t.Fatal("late native receipt was lost", e)
	}
	if acknowledged.Pending != nil || acknowledged.Custodian != task.Custodian || acknowledged.ExecutionState != task.ExecutionState {
		t.Fatal("steering receipt rewrote coding-job state", acknowledged)
	}
	repeat, e := h.s.RecordTaskNativeReceipt(testNode, "owner", task.ID, evidence)
	if e != nil || repeat.Revision != acknowledged.Revision {
		t.Fatal("receipt replay changed task state", repeat, e)
	}
	replacement := executeTask(t, h, taskCommand(acknowledged, "new-reviewer-after-native-readback", "acquire")).Task
	reused := taskCommand(replacement, "old-dispatch-identifier-is-not-new", "prepare")
	reused.Dispatch = &TaskDispatch{ID: evidence.Dispatch, Action: "steer", Target: task.Custodian, InputDigest: evidence.InputDigest}
	if _, e := h.s.ExecuteTask(testNode, "owner", h.inputs, reused); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("acknowledged dispatch identity was reused", e)
	}
	if _, e := h.s.RecordTaskNativeReceipt(testNode, "foreign", task.ID, evidence); !errors.Is(e, ErrUnauthorized) {
		t.Fatal("foreign owner wrote a native receipt", e)
	}
}
func TestTaskInventoryIsTenantBoundAndPaginationDoesNotSkipTasks(t *testing.T) {
	h, task := taskFixture(t)
	for i := 0; i < 2; i++ {
		spec := task.Spec
		spec.Key = fmt.Sprintf("other-work-%d", i)
		spec.NativeTask = fmt.Sprintf("other-native-task-%d", i)
		executeTask(t, h, TaskCommand{ID: fmt.Sprintf("register-other-work-%d", i), Action: "register", Project: task.Project, Spec: &spec})
	}
	seen := map[string]bool{}
	cursor := ""
	for {
		view, e := h.s.TaskInventory(testNode, "owner", task.Project, cursor, 1)
		if e != nil {
			t.Fatal(e)
		}
		if len(view.Tasks) != 1 || len(view.Authorities) != 1 {
			t.Fatal("incorrect scoped inventory", view)
		}
		id := view.Tasks[0].ID
		if seen[id] {
			t.Fatal("pagination replayed a task", id)
		}
		seen[id] = true
		if view.Next == "" {
			break
		}
		cursor = view.Next
	}
	if len(seen) != 3 {
		t.Fatal("pagination skipped a retained task", seen)
	}
	foreign, e := h.s.TaskInventory(testNode, "foreign", task.Project, "", 50)
	if e != nil || len(foreign.Tasks) != 0 || len(foreign.Authorities) != 0 {
		t.Fatal("foreign inventory disclosed custody", foreign, e)
	}
}

func TestNativeTaskProofDoesNotBecomeBrokerMembershipOrBorrowItsAuthority(t *testing.T) {
	for _, runtime := range []string{"codex", "claude"} {
		t.Run(runtime, func(t *testing.T) {
			h := fixture(t)
			project := h.inputs[0].Project
			_, e := h.s.PinTaskAuthority(testNode, "owner", project.ID, testNode)
			if e != nil {
				t.Fatal(e)
			}
			proof := NativeTaskInput{MemberInput: MemberInput{Ref: Ref{Node: testNode, Owner: "owner", Session: "codex:native-thread", Incarnation: strings.Repeat("d", 32)}, Active: true, ExecutionHost: testNode, Transport: "native-codex", Project: project}, Runtime: "codex", NativeSession: "native-thread", NativeTask: "goal:100", NativeRevision: "native-scope-revision", NativeIncarnation: strings.Repeat("d", 64)}
			if runtime == "claude" {
				proof.Runtime = "claude"
				proof.Transport = "native-claude-advice"
				proof.Ref.Session = "claude:" + proof.NativeSession
				proof.ScopeKind = "conversation_advice"
				proof.NativeTask = "conversation:" + proof.NativeSession + ":" + proof.NativeIncarnation
			}

			spec := TaskSpec{ScopeKind: proof.ScopeKind, Key: "native-task", Scope: "Preserve original native goal.", Original: proof.Ref, ExecutionHost: proof.ExecutionHost, Transport: proof.Transport, Runtime: proof.Runtime, NativeSession: proof.NativeSession, NativeTask: proof.NativeTask, NativeRevision: proof.NativeRevision, NativeIncarnation: proof.NativeIncarnation}
			register := TaskCommand{ID: "native-register-original", Action: "register", Project: project.ID, Spec: &spec}
			registered, e := h.s.ExecuteNativeTask(testNode, "owner", proof, register)
			if e != nil {
				t.Fatal(e)
			}
			if e = h.s.Sync(testNode, h.inputs); e != nil {
				t.Fatal(e)
			}
			c := taskCommand(registered.Task, "native-acquire-original", "acquire")
			held, e := h.s.ExecuteNativeTask(testNode, "owner", proof, c)
			if e != nil {
				t.Fatal("broker snapshot revoked native task", e)
			}
			// Conversely, native transitions must not revoke or insert broker members.
			db, e := h.s.database()
			if e != nil {
				t.Fatal(e)
			}
			db.View(func(tx *bolt.Tx) error {
				members, e := readAll[Member](bucket(tx, "members"))
				if e != nil {
					t.Fatal(e)
				}
				for _, m := range members {
					if m.Ref == proof.Ref {
						t.Fatal("native subject became a broker participant")
					}
					if m.Revoked != nil || !m.Present {
						t.Fatal("native transition withdrew a terminal")
					}
				}
				return nil
			})
			if runtime == "claude" {
				if held.Task.ExecutionState != "conversation advice only; execution is not controlled" {
					t.Fatal("advice acquired execution custody", held.Task.ExecutionState)
				}
				prepare := taskCommand(held.Task, "native-advice-fake-turn", "prepare")
				prepare.Dispatch = &TaskDispatch{ID: "native-advice-intent", Action: "steer", Target: proof.Ref, InputDigest: strings.Repeat("e", 64), NativeTurn: "invented-exact-turn", NativeSenderPID: 123, NativeSenderStart: "native-process-start", AdviceText: "Keep required validation."}
				if _, e = h.s.ExecuteNativeTask(testNode, "owner", proof, prepare); !errors.Is(e, ErrInvalid) {
					t.Fatal("advice claimed exact turn control", e)
				}
				prepare.ID = "native-advice-admission"
				prepare.Dispatch.NativeTurn = ""
				admitted, e := h.s.ExecuteNativeTask(testNode, "owner", proof, prepare)
				if e != nil || admitted.Task.Pending == nil {
					t.Fatal(admitted, e)
				}
				held = admitted
				if _, e = h.s.ExecuteTask(testNode, "owner", h.inputs, prepare); !errors.Is(e, ErrUnauthorized) {
					t.Fatal("broker borrowed cached advice admission", e)
				}
			}

			changed := proof
			changed.NativeRevision = "new-native-scope"
			if _, e = h.s.ExecuteNativeTask(testNode, "owner", changed, c); !errors.Is(e, ErrUnauthorized) {
				t.Fatal("changed task borrowed cached permit", e)
			}
			if _, e = h.s.ExecuteTask(testNode, "owner", h.inputs, c); !errors.Is(e, ErrUnauthorized) {
				t.Fatal("broker path borrowed native permit", e)
			}
			blocked := taskCommand(held.Task, "native-other-reviewer", "acquire")
			blocked.Holder.Instance = "another-reviewer"
			for i := 0; i < 2; i++ {
				if _, e = h.s.ExecuteNativeTask(testNode, "owner", proof, blocked); !errors.Is(e, ErrTaskBusy) {
					t.Fatal("native busy denial lost replay identity", e)
				}
			}

		})
	}
}

func TestTaskReadbackProgressIsPrivateAndCannotRewindAnotherReader(t *testing.T) {
	h, task := preparedTask(t)
	begin := taskCommand(task, "begin-readback-cursor-test", "begin-dispatch")
	begin.Record = task.Pending.ID
	task = executeTask(t, h, begin).Task
	cursor, e := h.s.TaskReadbackCursor(testNode, "owner", task.ID, task.Pending.ID)
	if e != nil || cursor != "" {
		t.Fatal(cursor, e)
	}
	if e = h.s.AdvanceTaskReadback(testNode, "owner", task.ID, task.Pending.ID, "", "PRIVATE_NATIVE_CURSOR"); e != nil {
		t.Fatal(e)
	}
	if e = h.s.AdvanceTaskReadback(testNode, "owner", task.ID, task.Pending.ID, "", "rewound"); !errors.Is(e, ErrTaskConflict) {
		t.Fatal("stale reader rewound cursor", e)
	}
	if e = h.s.Close(); e != nil {
		t.Fatal(e)
	}
	h.s = New(h.home)
	h.s.Now = func() time.Time { return h.now }
	retained, e := h.s.TaskReadbackCursor(testNode, "owner", task.ID, task.Pending.ID)
	if e != nil || retained != "PRIVATE_NATIVE_CURSOR" {
		t.Fatal(retained, e)
	}
	inventory, e := h.s.TaskInventory(testNode, "owner", "", "", 100)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(inventory)
	if strings.Contains(string(raw), retained) {
		t.Fatal("private adapter cursor escaped public inventory")
	}
}
