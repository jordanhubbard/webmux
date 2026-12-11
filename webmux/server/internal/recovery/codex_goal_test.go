package recovery

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goalStoreID = "32a3c367-e606-4ad4-8864-9505e91309a4"

func attributedStart(id, trigger string) string {
	data, _ := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "task_started", "turn_id": id, "turn_attribution": map[string]string{"turn_id": id, "turn_trigger": trigger}}})
	return string(data) + "\n"
}
func nativeGoalHint(turn string) string {
	data, _ := json.Marshal(map[string]any{"type": "response_item", "payload": map[string]any{"type": "function_call_output", "name": "goal_objective", "namespace": "agent", "output": "private-goal-objective-not-authority", "internal_chat_message_metadata_passthrough": map[string]string{"turn_id": turn}}})
	return string(data) + "\n"
}
func nativeGoalFixture(t *testing.T, records ...string) (Activity, *sql.DB, string) {
	t.Helper()
	a, source := taskJournalFixture(t, records...)
	a.CLIVersion = "codex-cli 0.172.0"
	a.Configuration = captureNativeConfiguration("codex")
	binary := filepath.Join(t.TempDir(), "entrypoint")
	if err := os.WriteFile(binary, []byte("not an executable format; metadata reads must never execute this"), 0700); err != nil {
		t.Fatal(err)
	}
	bindNativeExecutable(a.Configuration, binary)
	home := os.Getenv("CODEX_HOME")
	storePath := filepath.Join(home, "goals_1.sqlite")
	uriPath := filepath.ToSlash(storePath)
	if filepath.VolumeName(storePath) != "" && !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	uri := url.URL{Scheme: "file", Path: uriPath}
	uri.RawQuery = "_pragma=journal_mode(WAL)&_pragma=busy_timeout(100)"
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	schema := `CREATE TABLE thread_goals(thread_id TEXT PRIMARY KEY NOT NULL,goal_id TEXT NOT NULL,objective TEXT NOT NULL,status TEXT NOT NULL,token_budget INTEGER,tokens_used INTEGER NOT NULL DEFAULT 0,time_used_seconds INTEGER NOT NULL DEFAULT 0,created_at_ms INTEGER NOT NULL,updated_at_ms INTEGER NOT NULL)`
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO thread_goals(thread_id,goal_id,objective,status,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?)", a.NativeSessionID, goalStoreID, "private-persisted-objective", "active", 1000000, 1000001); err != nil {
		t.Fatal(err)
	}
	return a, db, source
}
func setGoalStatus(t *testing.T, db *sql.DB, status string, updated int64) {
	t.Helper()
	if _, err := db.Exec("UPDATE thread_goals SET status=?,updated_at_ms=? WHERE thread_id=?", status, updated, taskNativeID); err != nil {
		t.Fatal(err)
	}
}

func TestNativeGoalPublicationPersistsActiveWAL(t *testing.T) {
	a, _, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
	wal := filepath.Join(os.Getenv("CODEX_HOME"), "goals_1.sqlite-wal")
	before, err := os.ReadFile(wal)
	if err != nil || len(before) == 0 {
		t.Fatalf("fixture must have uncheckpointed goal data: %v", err)
	}
	task := inspectNativeTask(t.Context(), a, nil, true)
	if task.Status != "in-progress" || task.Scope != "goal" || !task.AllowsAutomaticNative(&a) {
		t.Fatalf("could not publish the verified goal: %+v", task)
	}
	after, err := os.ReadFile(wal)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("publishing changed the provider WAL: %v", err)
	}
}

func TestNativeGoalPublicationRejectsAnAdvancedWAL(t *testing.T) {
	a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
	home, err := filepath.EvalSymlinks(os.Getenv("CODEX_HOME"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(home, "goals_1.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := pinCodexGoalPublication(home, info)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	setGoalStatus(t, db, "complete", 1000002)
	if err := store.verify(); err == nil {
		t.Fatal("accepted goal evidence after SQLite appended a new revision")
	}
	task := observeNativeTask(t.Context(), a, nil)
	if task.Status != "complete" || task.AllowsAutomaticNative(&a) {
		t.Fatalf("new goal revision was not observed as complete: %+v", task)
	}
}

func TestNativeGoalStorePreservesActiveGoalAfterTurnCompletion(t *testing.T) {
	for _, version := range []string{"codex-cli 0.172.0", "codex-cli 0.174.0", "codex-cli 0.177.0", "codex-cli 0.177.1"} {
		t.Run(version, func(t *testing.T) {
			a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"), taskBoundary("task_complete", "one"))
			a.CLIVersion = version
			task := observeNativeTask(context.Background(), a, nil)
			if task.Status != "in-progress" || task.Scope != "goal" || task.NativeGoal == nil || task.NativeGoal.ID != goalStoreID || task.Validate() != nil {
				t.Fatalf("completed turn hid active native goal: %+v", task)
			}
			data, _ := json.Marshal(task)
			if strings.Contains(string(data), "private-") {
				t.Fatal("retained native objective", string(data))
			}
			clone := task.Clone()
			clone.NativeGoal.Status = "complete"
			if task.NativeGoal.Status != "active" {
				t.Fatal("shared mutable goal metadata")
			}
			for i, status := range []string{"paused", "blocked", "usage_limited", "budget_limited", "complete"} {
				setGoalStatus(t, db, status, 1000002+int64(i))
				got := observeNativeTask(context.Background(), a, task)
				want := "blocked"
				if status == "paused" {
					want = "paused"
				}
				if status == "complete" {
					want = "complete"
				}
				if got.Status != want || got.Scope != "goal" || got.Validate() != nil {
					t.Fatalf("goal lifecycle ignored %s: %+v", status, got)
				}
				if got.AllowsAutomaticNative(&a) {
					t.Fatal("stopped native goal allowed automatic execution")
				}
				task = got
			}
			// Read actual committed WAL state without closing/checkpointing the live writer.
			var persisted string
			if err := db.QueryRow("SELECT status FROM thread_goals WHERE thread_id=?", a.NativeSessionID).Scan(&persisted); err != nil || persisted != "complete" {
				t.Fatal(persisted, err)
			}
		})
	}
}

func TestNativeGoalStoreHistoryAndUnknownFence(t *testing.T) {
	a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"), taskBoundary("task_complete", "one"))
	active := observeNativeTask(context.Background(), a, nil)
	setGoalStatus(t, db, "complete", 1000010)
	complete := observeNativeTask(context.Background(), a, active)
	if complete.Status != "complete" {
		t.Fatal(complete)
	}
	setGoalStatus(t, db, "active", 1000009)
	older := observeNativeTask(context.Background(), a, complete)
	if older.Status != "unknown" || older.NativeGoal == nil || older.NativeGoal.Status != "complete" {
		t.Fatal("old store revived completion", older)
	}
	setGoalStatus(t, db, "active", 1000010)
	ambiguous := observeNativeTask(context.Background(), a, older)
	if ambiguous.Status != "unknown" {
		t.Fatal("same revision revived stopped goal", ambiguous)
	}
	if _, err := db.Exec("DELETE FROM thread_goals"); err != nil {
		t.Fatal(err)
	}
	missing := observeNativeTask(context.Background(), a, ambiguous)
	if missing.Status != "unknown" || missing.NativeGoal == nil || missing.NativeGoal.Status != "complete" {
		t.Fatal("missing row discarded stop fence", missing)
	}
}

func TestNativeGoalStoreExactThreadAndUnknownSchema(t *testing.T) {
	for _, version := range []string{"codex-cli 0.172.0", "codex-cli 0.174.0", "codex-cli 0.177.0", "codex-cli 0.177.1"} {
		t.Run(version, func(t *testing.T) {
			for _, mode := range []string{"foreign thread", "schema", "missing", "corrupt", "unbound executable", "paused recording source", "future runtime", "unqualified next runtime", "unqualified patch"} {
				t.Run(mode, func(t *testing.T) {
					a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
					a.CLIVersion = version
					switch mode {
					case "unqualified patch":
						a.CLIVersion = "codex-cli 0.177.2"
					case "unqualified next runtime":
						a.CLIVersion = "codex-cli 0.175.0"
					case "future runtime":
						a.CLIVersion = "codex-cli 0.173.0"
					case "foreign thread":
						_, _ = db.Exec("UPDATE thread_goals SET thread_id='another-thread'")
					case "schema":
						_, _ = db.Exec("ALTER TABLE thread_goals RENAME COLUMN updated_at_ms TO unknown_revision")
					case "missing":
						db.Close()
						if err := os.Remove(filepath.Join(os.Getenv("CODEX_HOME"), "goals_1.sqlite")); err != nil {
							t.Fatal(err)
						}
					case "corrupt":
						db.Close()
						if err := os.WriteFile(filepath.Join(os.Getenv("CODEX_HOME"), "goals_1.sqlite"), []byte("not SQLite"), 0600); err != nil {
							t.Fatal(err)
						}
					case "unbound executable":
						a.Configuration.Executable = nil
						a.Configuration.Version = 1
					case "paused recording source":
						a.NativeEvidence = "unavailable"
					}
					got := observeNativeTask(context.Background(), a, nil)
					if got.Status != "unknown" || got.AllowsAutomaticNative(&a) {
						t.Fatal("unknown/foreign goal accepted", got)
					}
				})
			}
		})
	}
}

func TestNativeGoalStoreStoppedGoalThenNewUserTurn(t *testing.T) {
	for _, trigger := range []string{"user", "goal", ""} {
		t.Run(trigger, func(t *testing.T) {
			a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"), taskBoundary("task_complete", "one"), attributedStart("two", trigger))
			setGoalStatus(t, db, "complete", 1000010)
			got := observeNativeTask(context.Background(), a, nil)
			if trigger == "user" {
				if got.Status != "in-progress" || got.Scope != "turn" || got.TaskID != "two" {
					t.Fatal("old goal completion hid new explicit user task", got)
				}
			} else if got.Status != "unknown" {
				t.Fatal("ambiguous later task borrowed prior goal authority", got)
			}
		})
	}
}

func TestNativeGoalHintDoesNotGrantAuthorityOrLaunchProvider(t *testing.T) {
	a, _ := taskJournalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
	got := observeNativeTask(context.Background(), a, nil)
	if got.Status != "unknown" {
		t.Fatal("hint supplied goal execution authority", got)
	}
	a, _ = taskJournalFixture(t, attributedStart("one", "user"), `{"type":"event_msg","payload":{"type":"exec_command_end","output":"goal_objective private-persisted-objective"}}`+"\n", taskBoundary("task_complete", "one"))
	got = observeNativeTask(context.Background(), a, nil)
	if got.Status != "complete" || got.NativeGoal != nil {
		t.Fatal("tool output changed lifecycle", got)
	}
}

func TestNativeGoalRevisionRecheckedBeforeConsumption(t *testing.T) {
	for _, change := range []string{"paused-before", "revision-before", "complete-after", "revision-after"} {
		t.Run(change, func(t *testing.T) {
			request := waitingFixture(t)
			a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
			if err := RecordHostEvent(Event{Kind: "cli", CLI: a.CLI, Version: a.CLIVersion, Configuration: a.Configuration, SessionID: a.NativeSessionID, StateFile: a.NativeStateFile, NativeEvidence: a.NativeEvidence, Cwd: a.Cwd, Instance: a.ShellInstance}); err != nil {
				t.Fatal(err)
			}
			proof := taskFromRPC(t, RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey})
			if proof.NativeGoal == nil || proof.Scope != "goal" {
				t.Fatal("fixture did not bind native goal", proof)
			}
			request.Action.Kind, request.Action.Task, request.Action.Revision = NativeTaskAction, proof, hostSnapshot(t).Revision
			if change == "paused-before" {
				setGoalStatus(t, db, "paused", 1000020)
			}
			if change == "revision-before" {
				setGoalStatus(t, db, "active", 1000020)
			}
			calls := 0
			_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
				calls++
				if change == "complete-after" {
					setGoalStatus(t, db, "complete", 1000020)
				}
				if change == "revision-after" {
					setGoalStatus(t, db, "active", 1000020)
				}
				return preparedAction{Kind: "native"}, nil
			})
			expectedCalls := 0
			if strings.HasSuffix(change, "after") {
				expectedCalls = 1
			}
			if err == nil || calls != expectedCalls || len(hostSnapshot(t).Consumed) != 0 || hostSnapshot(t).Control.Mode != "waiting" {
				t.Fatal("stale native goal was consumed", change, calls, err)
			}
		})
	}
}

func TestNativeGoalCheckpointCannotLoseSignedAuthority(t *testing.T) {
	a, _, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
	task := sealTaskCheckpoint(observeNativeTask(context.Background(), a, nil), testHostKey)
	if !authenticTaskCheckpoint(task, testHostKey) {
		t.Fatal("new goal proof not authenticated")
	}
	oldReader := task.Clone()
	oldReader.NativeGoal = nil
	if authenticTaskCheckpoint(oldReader, testHostKey) {
		t.Fatal("dropping unknown goal metadata retained execution authority")
	}
	task.NativeGoal.UpdatedAt++
	if authenticTaskCheckpoint(task, testHostKey) {
		t.Fatal("changed goal revision retained execution authority")
	}
}

// A stopped goal's later automatic turn is known only if that exact boundary
// was observed while this same durable goal was active. Turn IDs can recur.
func TestNativeGoalStoreBindsObservedContinuationBeforeCompletion(t *testing.T) {
	for _, version := range []string{"codex-cli 0.172.0", "codex-cli 0.174.0", "codex-cli 0.177.0", "codex-cli 0.177.1"} {
		t.Run(version, func(t *testing.T) {
			a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
			a.CLIVersion = version
			baseline := observeNativeTask(context.Background(), a, nil)
			appendGoalJournal(t, a, attributedStart("two", "goal"))
			if version == "codex-cli 0.172.0" {
				appendGoalJournal(t, a, nativeGoalHint("two"))
			}
			active := sealTaskCheckpoint(observeNativeTask(context.Background(), a, baseline), testHostKey)
			if active.Status != "in-progress" || active.Scope != "goal" || active.NativeGoal == nil || active.NativeGoal.ObservedTurnID != "two" {
				t.Fatal("no active goal witness", active)
			}
			raw, err := json.Marshal(active)
			if err != nil {
				t.Fatal(err)
			}
			var restored TaskCheckpoint
			if err := json.Unmarshal(raw, &restored); err != nil || !authenticTaskCheckpoint(&restored, testHostKey) {
				t.Fatal("lost durable goal witness", err)
			}
			setGoalStatus(t, db, "complete", 1000010)
			appendGoalJournal(t, a, taskBoundary("task_complete", "two"))
			complete := observeNativeTask(context.Background(), a, &restored)
			if complete.Status != "complete" || complete.Scope != "goal" || complete.NativeGoal == nil || complete.NativeGoal.ID != goalStoreID || complete.Validate() != nil || complete.AllowsAutomaticNative(&a) {
				t.Fatal("observed goal continuation lost completion", complete)
			}
			var wire map[string]any
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Fatal(err)
			}
			metadata := wire["native_goal"].(map[string]any)
			if metadata["observed_turn_id"] != "two" {
				t.Fatal("turn witness not serialized")
			}
			metadata["observed_turn_id"] = "other-turn"
			tamperedRaw, _ := json.Marshal(wire)
			var tampered TaskCheckpoint
			if err := json.Unmarshal(tamperedRaw, &tampered); err != nil || authenticTaskCheckpoint(&tampered, testHostKey) {
				t.Fatal("turn witness not authenticated", err)
			}
			metadata["observed_turn_id"] = "two"
			metadata["observed_turn_offset"] = active.SourceBytes + 1
			tamperedRaw, _ = json.Marshal(wire)
			if err := json.Unmarshal(tamperedRaw, &tampered); err != nil || tampered.Validate() == nil {
				t.Fatal("turn witness outside journal accepted", err)
			}
			// Re-observing that completed prefix is stable and remains idle.
			repeated := observeNativeTask(context.Background(), a, complete)
			if repeated.Status != "complete" || repeated.Scope != "goal" || repeated.AllowsAutomaticNative(&a) {
				t.Fatal("completion lost on readback", repeated)
			}
			// The same turn ID at a different byte boundary cannot borrow the witness.
			appendGoalJournal(t, a, attributedStart("two", "goal"), taskBoundary("task_complete", "two"))
			later := observeNativeTask(context.Background(), a, repeated)
			if later.Status != "unknown" || later.AllowsAutomaticNative(&a) {
				t.Fatal("later automatic turn borrowed a completed goal", later)
			}
		})
	}
}

func appendGoalJournal(t *testing.T, a Activity, records ...string) {
	t.Helper()
	f, err := os.OpenFile(a.NativeStateFile, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.WriteString(strings.Join(records, ""))
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatal(writeErr, closeErr)
	}
}

func TestNativeGoalUnwitnessedContinuationCannotBorrowCompletion(t *testing.T) {
	for _, mode := range []string{"no prior observation", "no active turn observation", "replaced goal"} {
		t.Run(mode, func(t *testing.T) {
			a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
			a.CLIVersion = "codex-cli 0.174.0"
			previous := observeNativeTask(context.Background(), a, nil)
			appendGoalJournal(t, a, attributedStart("two", "goal"), nativeGoalHint("two"))
			if mode == "replaced goal" {
				previous = observeNativeTask(context.Background(), a, previous)
			}
			if mode == "no prior observation" {
				previous = nil
			}
			setGoalStatus(t, db, "complete", 1000010)
			if mode == "replaced goal" {
				if _, err := db.Exec("UPDATE thread_goals SET goal_id=?,created_at_ms=1000020,updated_at_ms=1000021", "f3c084be-ac57-4d35-99c9-830ea17ebd40"); err != nil {
					t.Fatal(err)
				}
			}
			appendGoalJournal(t, a, taskBoundary("task_complete", "two"))
			got := observeNativeTask(context.Background(), a, previous)
			if got.Status != "unknown" || got.AllowsAutomaticNative(&a) {
				t.Fatal("unwitnessed turn borrowed goal authority", got)
			}
		})
	}
}

func TestNativeGoalContinuationDoesNotEraseExplicitTurnStop(t *testing.T) {
	for _, stop := range []string{"paused", "blocked"} {
		t.Run(stop, func(t *testing.T) {
			a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
			a.CLIVersion = "codex-cli 0.174.0"
			previous := observeNativeTask(context.Background(), a, nil)
			appendGoalJournal(t, a, attributedStart("two", "goal"))
			previous = observeNativeTask(context.Background(), a, previous)
			setGoalStatus(t, db, "complete", 1000010)
			record := taskBoundary("turn_aborted", "two")
			if stop == "blocked" {
				data, err := json.Marshal(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "task_complete", "turn_id": "two", "error": map[string]string{"message": "owned failure"}}})
				if err != nil {
					t.Fatal(err)
				}
				record = string(data) + "\n"
			}
			appendGoalJournal(t, a, record)
			got := observeNativeTask(context.Background(), a, previous)
			if got.Status != stop || got.AllowsAutomaticNative(&a) {
				t.Fatal("goal completion erased explicit turn stop", got)
			}
		})
	}
}

func TestNativeGoalCompletionBetweenObservations(t *testing.T) {
	for _, name := range []string{"matched completion", "wrong turn", "foreign thread", "wrong update time", "unrelated tool", "different goal", "explicit turn stop"} {
		t.Run(name, func(t *testing.T) {
			a, db, _ := nativeGoalFixture(t, attributedStart("one", "user"), nativeGoalHint("one"))
			a.CLIVersion = "codex-cli 0.177.1"
			previous := observeNativeTask(t.Context(), a, nil)
			if previous.Status != "in-progress" || previous.NativeGoal == nil {
				t.Fatal("missing previously witnessed goal", previous)
			}
			turn, thread, tool, updated := "two", a.NativeSessionID, "update_goal", int64(1001)
			switch name {
			case "wrong turn":
				turn = "one"
			case "foreign thread":
				thread = "11111111-1111-4111-8111-111111111111"
			case "wrong update time":
				updated++
			case "unrelated tool":
				tool = "get_goal"
			case "different goal":
				if _, err := db.Exec("UPDATE thread_goals SET goal_id=?,created_at_ms=?", "11111111-1111-4111-8111-111111111111", 1000002); err != nil {
					t.Fatal(err)
				}
			}
			encode := func(payload map[string]any) string {
				raw, err := json.Marshal(map[string]any{"type": "response_item", "payload": payload})
				if err != nil {
					t.Fatal(err)
				}
				return string(raw) + "\n"
			}
			call := encode(map[string]any{
				"type": "function_call", "name": tool, "namespace": "goals", "call_id": "finish", "status": "completed",
				"arguments": `{"status":"complete"}`,
				"internal_chat_message_metadata_passthrough": map[string]string{"turn_id": "two"},
			})
			output, err := json.Marshal(map[string]any{"goal": map[string]any{
				"threadId": thread, "status": "complete", "createdAt": 1000, "updatedAt": updated,
			}})
			if err != nil {
				t.Fatal(err)
			}
			reply := encode(map[string]any{
				"type": "function_call_output", "call_id": "finish", "output": string(output),
				"internal_chat_message_metadata_passthrough": map[string]string{"turn_id": turn},
			})
			terminal := "task_complete"
			if name == "explicit turn stop" {
				terminal = "turn_aborted"
			}
			appendGoalJournal(t, a, attributedStart("two", "goal"), call, reply, taskBoundary(terminal, "two"))
			setGoalStatus(t, db, "complete", 1001001)
			got := observeNativeTask(t.Context(), a, previous)
			if name != "matched completion" {
				if got.Status == "complete" && got.Scope == "goal" || got.AllowsAutomaticNative(&a) {
					t.Fatal("unqualified completion changed goal authority", got)
				}
				return
			}
			if got.Status != "complete" || got.Scope != "goal" || got.TaskID != previous.TaskID ||
				got.NativeGoal == nil || got.NativeGoal.ID != goalStoreID || got.NativeGoal.ObservedTurnID != "two" ||
				got.AllowsAutomaticNative(&a) {
				t.Fatal("missed the matched completion of the witnessed goal", got)
			}
			idle := observeNativeTask(t.Context(), a, got)
			if idle.Status != "complete" || idle.AllowsAutomaticNative(&a) {
				t.Fatal("completed goal became eligible again", idle)
			}
		})
	}
}
