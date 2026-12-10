//go:build linux || darwin

package recovery

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOpenCodePublicationRefusesChangedFiles(t *testing.T) {
	for _, test := range []struct {
		name       string
		initialWAL bool
		change     func(string) error
	}{
		{"unchanged", true, nil},
		{"new WAL", false, func(path string) error { return os.WriteFile(path+"-wal", []byte("new data"), 0600) }},
		{"truncated WAL", true, func(path string) error { return os.Truncate(path+"-wal", 0) }},
		{"replaced database", false, func(path string) error {
			if err := os.Rename(path, path+".old"); err != nil {
				return err
			}
			return os.WriteFile(path, []byte("fixture"), 0600)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "opencode.db")
			if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			if test.initialWAL {
				if err := os.WriteFile(path+"-wal", []byte("existing data"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			publication, err := openOpenCodePublication(path, info, test.initialWAL)
			if err != nil {
				t.Fatal(err)
			}
			defer publication.close()
			if test.change == nil {
				if err := publication.sync(t.Context()); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err := test.change(path); err != nil {
				t.Fatal(err)
			}
			if err := publication.sync(t.Context()); !errors.Is(err, errOpenCodeStorePublication) {
				t.Fatalf("changed OpenCode storage reached publication: %v", err)
			}
		})
	}
}

func TestOpenCodeV2TaskCheckpoint(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", t.TempDir())
	if err := os.Mkdir(filepath.Join(home, "opencode"), 0700); err != nil {
		t.Fatal(err)
	}
	config := captureNativeConfiguration("opencode")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bindNativeExecutable(config, executable)
	path := recordedOpenCodeV2Store(config)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	execute := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}

	const id = "ses_checkpoint_fixture"
	const private = "private-output-must-stay-native"
	execute(`CREATE TABLE session_v2 (id TEXT PRIMARY KEY, directory TEXT, time_suspended INTEGER, idle_outcome TEXT);
		CREATE TABLE event_sequence (aggregate_id TEXT PRIMARY KEY, seq INTEGER);
		CREATE TABLE session_message (id TEXT PRIMARY KEY, session_id TEXT, seq INTEGER, type TEXT, data TEXT);
		CREATE TABLE session_part (message_id TEXT, session_id TEXT, type TEXT, data TEXT);
		CREATE TABLE kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);`)
	execute(`INSERT INTO session_v2 VALUES (?, ?, NULL, 'succeeded')`, id, cwd)
	execute(`INSERT INTO event_sequence VALUES (?, 10)`, id)
	execute(`INSERT INTO session_message VALUES ('msg_completed_turn', ?, 4, 'user', '{}'),
		('msg_completed_assistant', ?, 6, 'assistant', '{"content":[]}'),
		('msg_idle', ?, 10, 'idle', '{}')`, id, id, id)

	if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
		t.Fatal(err)
	}
	state, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error {
		state.CLI = &Event{Kind: "cli", CLI: "opencode", Version: openCodeV2Version, NativeEvidence: "native-api",
			SessionID: id, StateFile: path, Cwd: cwd, Configuration: config}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	refresh := func(want, taskID string) *TaskCheckpoint {
		t.Helper()
		next, err := reconcileHostTask(t.Context(), testHostSession, testHostKey, state)
		if err != nil {
			t.Fatal(err)
		}
		state = next
		task := next.Task
		if task == nil || task.Status != want || task.TaskID != taskID || task.Validate() != nil ||
			!authenticTaskCheckpoint(task, testHostKey) {
			t.Fatalf("wanted a signed %s checkpoint for %q, got %+v", want, taskID, task)
		}
		activity := cachedActivity(next)
		activity.NativeEvidence = "process-state"
		if task.AllowsAutomaticNative(&activity) {
			t.Fatal("OpenCode observation granted automatic execution")
		}
		raw, err := json.Marshal(task)
		if err != nil || strings.Contains(string(raw), private) {
			t.Fatalf("invalid or non-private task checkpoint: %v", err)
		}
		return task
	}
	refresh("complete", "msg_completed_turn")

	execute(`UPDATE session_v2 SET time_suspended = 1000 WHERE id = ?`, id)
	execute(`UPDATE event_sequence SET seq = 13 WHERE aggregate_id = ?`, id)
	execute(`INSERT INTO session_message VALUES ('msg_later_turn', ?, 13, 'user', '{}')`, id)
	inProgress := refresh("in-progress", "msg_later_turn")
	activity := cachedActivity(state)
	activity.Platform = runtime.GOOS
	waiting := &Event{Mode: "waiting", ExecutionBoot: hashExecutionBoot("fixture-host", "after")}
	if inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("a legacy OpenCode checkpoint without supervised ownership gained automatic recovery")
	}
	activity.ExecutionBoot = hashExecutionBoot("fixture-host", "before")
	if inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("an OpenCode checkpoint without a native profile gained automatic recovery")
	}
	activity.Configuration.OpenCodeProfile = strings.Repeat("b", 64)
	if inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("an OpenCode checkpoint without a startup plugin proof gained automatic recovery")
	}
	activity.Configuration.OpenCodePluginProof = strings.Repeat("c", 64)
	if !inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("the original supervised OpenCode task could not recover on the same host")
	}
	t.Run("loader override before preflight", func(t *testing.T) {
		t.Setenv("LD_LIBRARY_PATH", cwd)
		_, err := prepareNativeResumeContext(t.Context(), NativeResume{
			Activity: activity, Task: inProgress, WaitingBoot: waiting.ExecutionBoot,
		})
		if !errors.Is(err, errOpenCodeAutomaticLoader) {
			t.Fatalf("preflight with an external loader search path: %v", err)
		}
	})
	t.Run("snapshot Git configuration before preflight", func(t *testing.T) {
		dir := filepath.Join(filepath.Dir(path), "snapshot", "fixture", "worktree")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		write := func(name, contents string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
				t.Fatal(err)
			}
		}
		const config = "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n\tworktree = /fixture/worktree\n\n[include]\n\tpath = opencode.gitconfig\n"
		const settings = "[core]\n\tautocrlf = false\n\tlongpaths = true\n\tsymlinks = true\n\tfsmonitor = false\n\tuntrackedCache = true\n" +
			"\t# A split index cannot name its shared file once manyFiles skips index checksums.\n\tsplitIndex = false\n[feature]\n\tmanyFiles = true\n[index]\n\tversion = 4\n\tthreads = true\n"
		write("config", config)
		write("opencode.gitconfig", settings)
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); err != nil {
			t.Fatalf("native snapshot: %v", err)
		}
		if err := verifyOpenCodeSnapshotConfig(t.Context(), filepath.Dir(path), true); err != nil {
			t.Fatalf("publish native snapshot config: %v", err)
		}
		write("config", config+"\n[core]\n\tfsmonitor = /fixture/hook\n")
		_, err := prepareNativeResumeContext(t.Context(), NativeResume{
			Activity: activity, Task: inProgress, WaitingBoot: waiting.ExecutionBoot,
		})
		if !errors.Is(err, errOpenCodeSnapshotConfig) {
			t.Fatalf("a snapshot with a configured hook reached native probes: %v", err)
		}
		onHost := activity
		onHost.ExecutionBoot = currentExecutionBoot()
		if !onHost.ExecutionBoot.valid() {
			t.Fatal("host lacks execution boot evidence")
		}
		waitingOnHost := *waiting
		waitingOnHost.ExecutionBoot = onHost.ExecutionBoot
		durable := inspectOpenCodeTask(t.Context(), onHost, inProgress, true)
		if durable.Status != "in-progress" || durable.TaskID != inProgress.TaskID ||
			durable.Reason != openCodeSnapshotDurabilityUnavailable || durable.Validate() != nil ||
			durable.AllowsAutomaticNativeOnHost(&onHost, &waitingOnHost) {
			t.Fatalf("failed snapshot publication lost the task or authorized automatic execution: %+v", durable)
		}
		write("config", config)
		write("opencode.gitconfig", settings+"\n")
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); !errors.Is(err, errOpenCodeSnapshotConfig) {
			t.Fatalf("changed native settings: %v", err)
		}
		write("opencode.gitconfig", settings)
		resolved := inspectOpenCodeTask(t.Context(), onHost, durable, true)
		if resolved.TaskID != durable.TaskID || !resolved.AllowsAutomaticNativeOnHost(&onHost, &waitingOnHost) {
			t.Fatalf("verified snapshot publication could not restore eligibility: %+v", resolved)
		}
	})
	t.Run("remote startup configuration before preflight", func(t *testing.T) {
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); err != nil {
			t.Fatalf("default store: %v", err)
		}
		execute(`INSERT INTO kv VALUES ('wellknown:sources', ?)`, "[]")
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); err != nil {
			t.Fatalf("empty inventory: %v", err)
		}
		for _, value := range []string{`["https://fixture.invalid"]`, "null", "invalid"} {
			execute(`UPDATE kv SET value = ? WHERE key = 'wellknown:sources'`, value)
			_, err := prepareNativeResumeContext(t.Context(), NativeResume{
				Activity: activity, Task: inProgress, WaitingBoot: waiting.ExecutionBoot,
			})
			if !errors.Is(err, errOpenCodeAutomaticRemote) {
				t.Fatalf("inventory %q reached native probes: %v", value, err)
			}
			if err := validateOpenCodeV2State(t.Context(), activity); err != nil {
				t.Fatalf("inventory %q prevented exact manual recovery: %v", value, err)
			}
		}
		execute(`DROP TABLE kv`)
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); !errors.Is(err, errOpenCodeStoreUnavailable) {
			t.Fatalf("unverifiable inventory: %v", err)
		}
	})
	foreign := &Event{Mode: "waiting", ExecutionBoot: hashExecutionBoot("different-host", "after")}
	if inProgress.AllowsAutomaticNativeOnHost(&activity, foreign) {
		t.Fatal("a different execution host gained native continuation authority")
	}
	entry := openCodeMessageID("webmux-recovery/v1:" + id + ":" + inProgress.TaskID)
	if err := reserveOpenCodeWake(activity, entry); err != nil {
		t.Fatal(err)
	}
	if err := reserveOpenCodeWake(activity, entry); err == nil {
		t.Fatal("a replacement worker acquired an already consumed native wake")
	}

	execute(`UPDATE event_sequence SET seq = 16 WHERE aggregate_id = ?`, id)
	execute(`INSERT INTO session_message VALUES ('msg_later_assistant', ?, 16, 'assistant', '{"content":[]}')`, id)
	execute(`INSERT INTO session_part VALUES ('msg_later_assistant', ?, 'tool', ?)`, id,
		`{"type":"tool","state":{"status":"running","input":"`+private+`"}}`)
	afterTool := refresh("blocked", "msg_later_turn")
	if afterTool.Reason != "native-opencode-tool-outcome-uncertain" {
		t.Fatalf("unexpected blocked reason: %s", afterTool.Reason)
	}

	execute(`UPDATE event_sequence SET seq = 17 WHERE aggregate_id = ?`, id)
	execute(`UPDATE session_part SET data = '{"type":"tool","state":{"status":"completed"}}'`)
	execute(`UPDATE session_message SET data = '{"content":[{"type":"tool","state":{"status":"pending"}}]}'
		WHERE id = 'msg_later_assistant'`)
	refresh("blocked", "msg_later_turn")

	execute(`UPDATE event_sequence SET seq = 18 WHERE aggregate_id = ?`, id)
	execute(`UPDATE session_message SET data = '{"content":[]}' WHERE id = 'msg_later_assistant'`)
	refresh("in-progress", "msg_later_turn")

	execute(`UPDATE session_v2 SET time_suspended = NULL WHERE id = ?`, id)
	execute(`UPDATE event_sequence SET seq = 21 WHERE aggregate_id = ?`, id)
	execute(`UPDATE session_message SET data = ? WHERE id = 'msg_later_assistant'`,
		`{"content":[],"finish":"error","error":{"type":"aborted","message":"`+private+`"}}`)
	execute(`INSERT INTO session_message VALUES ('msg_later_idle', ?, 21, 'idle', '{}')`, id)
	if got := refresh("unknown", "msg_later_turn"); got.Reason != "native-opencode-assistant-result-failed" {
		t.Fatalf("an aborted assistant result was hidden by the succeeded idle boundary: %s", got.Reason)
	}

	execute(`UPDATE event_sequence SET seq = 25 WHERE aggregate_id = ?`, id)
	execute(`INSERT INTO session_message VALUES ('msg_retry_assistant', ?, 23, 'assistant', '{"content":[],"finish":"stop"}'),
		('msg_retry_idle', ?, 25, 'idle', '{}')`, id, id)
	refresh("complete", "msg_later_turn")

	request := RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey, TaskEvidence: true}
	assertWireTask := func(expectOpenCode bool) {
		t.Helper()
		request.OpenCodeTaskEvidence = expectOpenCode
		response := HostRPC(t.Context(), request)
		if response.Error != "" {
			t.Fatal(response.Error)
		}
		for _, event := range response.Events {
			if event.Kind != "task" {
				continue
			}
			if !Verify(event, testHostKey) || event.Task == nil || (event.Task.NativeOpenCode != nil) != expectOpenCode {
				t.Fatal("OpenCode task negotiation returned incompatible signed metadata")
			}
			return
		}
		t.Fatal("host snapshot omitted negotiated task evidence")
	}
	assertWireTask(false)
	assertWireTask(true)

	execute(`DELETE FROM session_message WHERE seq >= 13`)
	execute(`UPDATE event_sequence SET seq = 10 WHERE aggregate_id = ?`, id)
	if got := refresh("unknown", ""); got.Reason != "native-opencode-history-conflict" {
		t.Fatalf("reverted native projection was not recognized: %s", got.Reason)
	}
	if state.TaskHistory == nil || state.TaskHistory.TaskID != "msg_later_turn" {
		t.Fatal("a reverted projection displaced the later authenticated checkpoint")
	}
}
