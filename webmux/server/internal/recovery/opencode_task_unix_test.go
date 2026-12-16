//go:build linux || darwin

package recovery

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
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
		CREATE TABLE automation (id TEXT PRIMARY KEY, last_message_id TEXT, status TEXT, action TEXT);
		CREATE TABLE session_inbox (id TEXT PRIMARY KEY, session_id TEXT);
		CREATE TABLE kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE credential (id TEXT, integration_id TEXT, value TEXT, active INTEGER, time_created INTEGER);`)
	execute(`INSERT INTO session_v2 VALUES (?, ?, NULL, 'succeeded')`, id, cwd)
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		t.Run("catalog proof follows the actual cache entry", func(t *testing.T) {
			t.Setenv("OPENCODE_MODELS_PATH", "")
			t.Setenv("OPENCODE_MODELS_URL", "http://127.0.0.1:2345")
			activity := Activity{
				CLIVersion: openCodeV2Version, NativeSessionID: id,
				NativeStateFile: path, Cwd: cwd, Configuration: config,
			}
			cacheKey := openCodeCatalogCacheKey(openCodeCatalogSource())
			t.Cleanup(func() {
				if _, err := db.Exec(`DELETE FROM kv WHERE key = ?`, cacheKey); err != nil {
					t.Error(err)
				}
			})
			capture := func(want string) string {
				t.Helper()
				catalog, err := readOpenCodeStartupCatalog(t.Context(), activity)
				if err != nil || string(catalog) != want {
					t.Fatalf("unexpected catalog %q: %v", catalog, err)
				}
				return bindOpenCodeCatalogProof("fixture key", "startup proof", catalog)
			}
			missing := capture(openCodeBundledCatalog)
			write := func(body string, updated int) {
				t.Helper()
				entry, err := json.Marshal(map[string]any{"body": body, "updatedAt": updated})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`INSERT OR REPLACE INTO kv VALUES (?, ?)`, cacheKey, string(entry)); err != nil {
					t.Fatal(err)
				}
			}
			write(`{"first":{}}`, 1)
			first := capture(`{"first":{}}`)
			if missing == first {
				t.Fatal("a newly published cache entry inherited the bundled proof")
			}
			write(`{"first":{}}`, 2)
			if capture(`{"first":{}}`) != first {
				t.Fatal("cache timestamp changed the proof for identical content")
			}
			write(`{"replacement":{}}`, 3)
			if capture(`{"replacement":{}}`) == first {
				t.Fatal("changed content inherited the original catalog proof")
			}
			write(`null`, 4)
			if _, err := readOpenCodeStartupCatalog(t.Context(), activity); err == nil {
				t.Fatal("admitted malformed cache contents")
			}
		})
	}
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
	t.Run("stored provider key changes under the same connection", func(t *testing.T) {
		write := func(query string) {
			t.Helper()
			if _, err := db.ExecContext(t.Context(), query); err != nil {
				t.Fatal(err)
			}
		}
		write(`INSERT INTO credential VALUES ('active', 'fixture', '{"type":"key","key":"original"}', 1, 1),
		  ('other', 'fixture', '{"type":"key","key":"inactive"}', 0, 2)`)
		connections := map[string]openCodeProfileConnection{
			"fixture": {Kind: "credential", Reference: "active", Method: "key"},
		}
		bind := func() string {
			t.Helper()
			if err := bindOpenCodeStoredKeys(t.Context(), activity, connections, testHostKey); err != nil {
				t.Fatal(err)
			}
			return connections["fixture"].KeyProof
		}
		first := bind()
		write(`UPDATE credential SET value='{"type":"key","key":"inactive-changed"}' WHERE id='other'`)
		if !validBootDigest(first) || bind() != first {
			t.Fatal("inactive keys affected the verified active credential")
		}
		write(`UPDATE credential SET value='{"type":"key","key":"replacement"}' WHERE id='active'`)
		if bind() == first {
			t.Fatal("replacing the key under the same identity preserved the proof")
		}
		write(`UPDATE credential SET active=(id='other')`)
		if err := bindOpenCodeStoredKeys(t.Context(), activity, connections, testHostKey); !errors.Is(err, errOpenCodeStoreUnavailable) {
			t.Fatalf("changed native selection was not refused: %v", err)
		}
	})
	waiting := &Event{Mode: "waiting", ExecutionBoot: hashExecutionBoot("fixture-host", "after")}
	if inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("a legacy OpenCode checkpoint without supervised ownership gained automatic recovery")
	}
	activity.ExecutionBoot = hashExecutionBoot("fixture-host", "before")
	if inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("an OpenCode checkpoint without a native profile gained automatic recovery")
	}
	activity.Configuration.OpenCodeProfile = openCodeProfilePrefix + strings.Repeat("b", 64)
	if inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("an OpenCode checkpoint without a startup plugin proof gained automatic recovery")
	}
	activity.Configuration.OpenCodePluginProof = strings.Repeat("c", 64)
	if !inProgress.AllowsAutomaticNativeOnHost(&activity, waiting) {
		t.Fatal("the original supervised OpenCode task could not recover on the same host")
	}
	legacy := activity
	legacy.Configuration = activity.Configuration.Clone()
	for _, prefix := range []string{"", "v6:", "v7:", "v8:"} {
		legacy.Configuration.OpenCodeProfile = prefix + strings.Repeat("b", 64)
		if !legacy.NativeRecoverable() || inProgress.AllowsAutomaticNativeOnHost(&legacy, waiting) {
			t.Fatalf("legacy profile %q must stay available for manual review only", prefix)
		}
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
	const snapshotConfig = "[core]\n\trepositoryformatversion = 0\n\tfilemode = true\n\tbare = false\n\tworktree = /fixture/worktree\n\n[include]\n\tpath = opencode.gitconfig\n"
	const snapshotSettings = "[core]\n\tautocrlf = false\n\tlongpaths = true\n\tsymlinks = true\n\tfsmonitor = false\n\tuntrackedCache = true\n" +
		"\t# A split index cannot name its shared file once manyFiles skips index checksums.\n\tsplitIndex = false\n[feature]\n\tmanyFiles = true\n[index]\n\tversion = 4\n\tthreads = true\n"
	checkStartup := func(t *testing.T, expected error, change func() error, loseWakeReply bool, stagedProject string) {
		t.Helper()
		t.Setenv("WEBMUX_RECOVERY_KEY", testHostKey)
		t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
		proof, err := openCodePluginProof(cwd, testHostKey, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		config := *activity.Configuration
		store := currentOpenCodeStoreIdentity(path)
		config.OpenCodePluginProof = bindOpenCodeStoreProof(testHostKey, proof, nil, store)
		recovery := activity
		recovery.Configuration = &config
		snapshots := make(map[string]openCodeSnapshotFiles)
		if err := openCodeAutomaticStartup(t.Context(), recovery, snapshots); err != nil {
			t.Fatal(err)
		}

		entry := openCodeMessageID("webmux-recovery/v1:" + id + ":" + inProgress.TaskID)
		var item openCodeInboxItem
		item.ID, item.Session, item.Type, item.Delivery = entry, id, "synthetic", "queue"
		item.Payload.Text = openCodeRecoveryInstruction
		var staged atomic.Bool
		var wakeRequests atomic.Int32
		base := "/api/session/" + id
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			write := func(value any) {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": value})
			}
			switch r.Method + " " + r.URL.Path {
			case "GET " + base:
				write(map[string]any{"id": id, "projectID": "original-project", "location": map[string]string{"directory": cwd}})
			case "GET /api/location":
				project := "original-project"
				if staged.Load() && stagedProject != "" {
					project = stagedProject
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"directory": cwd, "project": map[string]string{"id": project}})
			case "GET /api/session/active":
				write(map[string]any{})
			case "GET /api/config":
				_, _ = io.WriteString(w, "[]")
			case "GET /api/provider", "GET /api/skill":
				write([]any{})
			case "GET /api/agent":
				_, _ = io.WriteString(w, `{"data":[{"permissions":["ask"]}]}`)
			case "GET /api/plugin":
				_, _ = io.WriteString(w, `{"data":[{"id":"builtin","state":{"status":"active"},"source":{"type":"builtin"}}]}`)
			case "GET /api/model":
				_, _ = io.WriteString(w, `{"data":[{"id":"fixture","modelID":"fixture","providerID":"fixture"}]}`)
			case "GET /api/integration":
				_, _ = io.WriteString(w, `{"data":[]}`)
			case "GET " + base + "/inbox":
				if staged.Load() {
					write([]openCodeInboxItem{item})
				} else {
					write([]openCodeInboxItem{})
				}
			case "POST " + base + "/synthetic":
				if err := change(); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				staged.Store(true)
				write(item)
			case "PATCH " + base + "/inbox/" + entry:
				wakeRequests.Add(1)
				if loseWakeReply {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
					return
				}
				w.WriteHeader(http.StatusNoContent)
			default:
				http.NotFound(w, r)
			}
		}))
		defer api.Close()
		observer := &openCodeObserver{base: api.URL, done: make(chan struct{}), client: api.Client(), directory: cwd, session: id}
		config.OpenCodeProfile, err = observer.profile(t.Context(), testHostKey, "", recovery, nil)
		if err != nil {
			t.Fatal(err)
		}
		attempt := &openCodeContinuation{activity: recovery, checkpoint: inProgress, snapshots: snapshots, store: store}
		err = observer.continueInterruptedTask(t.Context(), attempt)
		wantWake, wantOutcome := int32(0), "refused"
		if loseWakeReply {
			wantWake, wantOutcome = 1, "uncertain"
		}
		if !errors.Is(err, expected) || !staged.Load() || wakeRequests.Load() != wantWake || attempt.outcome != wantOutcome {
			t.Fatalf("native startup recovery: err=%v, staged=%v, wake requests=%d, outcome=%q",
				err, staged.Load(), wakeRequests.Load(), attempt.outcome)
		}
		marker := filepath.Join(filepath.Dir(path), ".webmux-owners", "wake-"+entry)
		if stagedProject != "" {
			if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a replacement project reserved a native wake: %v", err)
			}
			return
		}
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("the original wake marker was not retained: %v", err)
		}
		if err := reserveOpenCodeWake(recovery, entry); err == nil {
			t.Fatal("a replacement worker acquired an already reserved native wake")
		}
		t.Cleanup(func() {
			if err := os.Remove(marker); err != nil {
				t.Error(err)
			}
		})
	}
	checkStartupChange := func(t *testing.T, expected error, change func() error) {
		t.Helper()
		checkStartup(t, expected, change, false, "")
	}
	t.Run("lost wake reply leaves the attempt uncertain", func(t *testing.T) {
		checkStartup(t, ErrOpenCodeDeliveryUnknown, func() error { return nil }, true, "")
	})
	t.Run("resolved project changes after the native item is staged", func(t *testing.T) {
		checkStartup(t, errOpenCodeRecoveryProjectChanged, func() error { return nil }, false, "replacement-project")
	})
	t.Run("remote inventory changes after the native item is staged", func(t *testing.T) {
		t.Cleanup(func() { execute(`DELETE FROM kv WHERE key = 'wellknown:sources'`) })
		checkStartupChange(t, errOpenCodeAutomaticRemote, func() error {
			_, err := db.Exec(`INSERT INTO kv VALUES ('wellknown:sources', '["https://fixture.invalid"]')`)
			return err
		})
	})
	t.Run("automation input appears after the native item is staged", func(t *testing.T) {
		t.Cleanup(func() { execute(`DELETE FROM automation; DELETE FROM session_inbox`) })
		checkStartupChange(t, errOpenCodeAutomaticPendingAutomation, func() error {
			_, err := db.Exec(`
				INSERT INTO automation (id, last_message_id) VALUES ('new-automation', 'new-automation-input');
				INSERT INTO session_inbox VALUES ('new-automation-input', 'ses_other_fixture');
			`)
			return err
		})
	})
	t.Run("Code Mode automation appears after the native item is staged", func(t *testing.T) {
		t.Cleanup(func() { execute(`DELETE FROM automation`) })
		checkStartupChange(t, errOpenCodeAutomaticActiveAutomation, func() error {
			_, err := db.Exec(`INSERT INTO automation (id, status, action) VALUES ('code', 'active', '{"type":"code"}')`)
			return err
		})
	})
	t.Run("shell automation appears after the native item is staged", func(t *testing.T) {
		t.Cleanup(func() { execute(`DELETE FROM automation`) })
		checkStartupChange(t, errOpenCodeAutomaticActiveAutomation, func() error {
			_, err := db.Exec(`INSERT INTO automation (id, status, action) VALUES ('shell', 'active', '{"type":"shell","command":"true"}')`)
			return err
		})
	})
	for _, change := range []struct {
		name, file, before, after string
	}{
		{
			name: "configuration", file: "config", before: snapshotConfig,
			after: strings.Replace(snapshotConfig, "filemode = true", "filemode = false", 1),
		},
		{
			name: "packed references replaced", file: "packed-refs",
			before: strings.Repeat("a", 40) + " refs/heads/fixture\n",
			after:  strings.Repeat("b", 40) + " refs/heads/fixture\n",
		},
		{
			name: "packed references appeared", file: "packed-refs",
			after: strings.Repeat("a", 40) + " refs/heads/fixture\n",
		},
		{
			name: "loose reference replaced", file: "refs/heads/feature/fixture",
			before: strings.Repeat("a", 40) + "\n", after: strings.Repeat("b", 40) + "\n",
		},
		{
			name: "loose reference appeared", file: "refs/heads/fixture",
			after: strings.Repeat("a", 40) + "\n",
		},
	} {
		t.Run("snapshot "+change.name+" after the native item is staged", func(t *testing.T) {
			snapshotRoot := filepath.Join(filepath.Dir(path), "snapshot")
			dir := filepath.Join(snapshotRoot, "fixture", "worktree")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.RemoveAll(snapshotRoot); err != nil {
					t.Error(err)
				}
			})
			if err := os.WriteFile(filepath.Join(dir, "config"), []byte(snapshotConfig), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "opencode.gitconfig"), []byte(snapshotSettings), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(dir, change.file)
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				t.Fatal(err)
			}
			if change.before != "" {
				if err := os.WriteFile(target, []byte(change.before), 0600); err != nil {
					t.Fatal(err)
				}
			}
			checkStartupChange(t, errOpenCodeSnapshotChanged, func() error {
				replacement := target + ".new"
				if err := os.WriteFile(replacement, []byte(change.after), 0600); err != nil {
					return err
				}
				return os.Rename(replacement, target)
			})
		})
	}
	t.Run("repository-local Git config changes after staging", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
		directory := filepath.Join(cwd, ".git")
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(directory); err != nil {
				t.Error(err)
			}
		})
		if err := os.WriteFile(filepath.Join(directory, "opencode"), []byte("fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
		config := filepath.Join(directory, "config")
		if err := os.WriteFile(config, []byte("[core]\n bare = false\n"), 0600); err != nil {
			t.Fatal(err)
		}
		checkStartupChange(t, errOpenCodeStartupChanged, func() error {
			return os.WriteFile(config, []byte("[core]\n bare = true\n"), 0600)
		})
	})
	t.Run("system Git filter appears after the native item is staged", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_NOSYSTEM", "false")
		system := filepath.Join(t.TempDir(), "gitconfig")
		t.Setenv("GIT_CONFIG_SYSTEM", system)
		if err := os.WriteFile(system, []byte("[user]\n name = Fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
		directory := filepath.Join(cwd, ".git")
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(directory); err != nil {
				t.Error(err)
			}
		})
		if err := os.WriteFile(filepath.Join(directory, "opencode"), []byte("fixture\n"), 0600); err != nil {
			t.Fatal(err)
		}
		checkStartupChange(t, errOpenCodeStartupChanged, func() error {
			return os.WriteFile(system, []byte("[filter \"fixture\"]\n clean = /fixture/unverified\n"), 0600)
		})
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
		write("config", snapshotConfig)
		write("opencode.gitconfig", snapshotSettings)
		headPath := filepath.Join(dir, "HEAD")
		wantHead := "ref: refs/heads/main\n"
		write("HEAD", wantHead)
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); err != nil {
			t.Fatalf("native snapshot: %v", err)
		}
		if err := verifyOpenCodeSnapshotConfig(t.Context(), filepath.Dir(path), true); err != nil {
			t.Fatalf("publish native snapshot config: %v", err)
		}
		write("HEAD", "")
		if err := verifyOpenCodeSnapshotConfig(t.Context(), filepath.Dir(path), true); !errors.Is(err, errOpenCodeSnapshotConfig) {
			t.Fatalf("published a snapshot without a complete Git HEAD: %v", err)
		}
		if err := os.Remove(headPath); err != nil {
			t.Fatal(err)
		}
		if err := verifyOpenCodeSnapshotConfig(t.Context(), filepath.Dir(path), true); !errors.Is(err, errOpenCodeSnapshotConfig) {
			t.Fatalf("published a snapshot without a Git HEAD: %v", err)
		}
		write("HEAD", wantHead)
		alternate := t.TempDir()
		if err := os.WriteFile(filepath.Join(alternate, "config"), []byte("[core]\n\tfsmonitor = /fixture/hook\n"), 0600); err != nil {
			t.Fatal(err)
		}
		assertRefused := func(t *testing.T) {
			t.Helper()
			_, err := prepareNativeResumeContext(t.Context(), NativeResume{
				Activity: activity, Task: inProgress, WaitingBoot: waiting.ExecutionBoot,
			})
			if !errors.Is(err, errOpenCodeSnapshotConfig) {
				t.Fatalf("redirected snapshot configuration reached native probes: %v", err)
			}
			if err := validateOpenCodeV2State(t.Context(), activity); err != nil {
				t.Fatalf("snapshot configuration redirect prevented manual recovery: %v", err)
			}
		}
		t.Run("Git common directory environment", func(t *testing.T) {
			t.Setenv("GIT_COMMON_DIR", alternate)
			assertRefused(t)
		})
		t.Run("native snapshot common directory file", func(t *testing.T) {
			pointer := filepath.Join(dir, "commondir")
			if err := os.WriteFile(pointer, []byte(alternate+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Remove(pointer); err != nil {
					t.Error(err)
				}
			})
			assertRefused(t)
			if err := verifyOpenCodeSnapshotConfig(t.Context(), filepath.Dir(path), true); !errors.Is(err, errOpenCodeSnapshotConfig) {
				t.Fatalf("published redirected snapshot configuration: %v", err)
			}
		})
		write("config", snapshotConfig+"\n[core]\n\tfsmonitor = /fixture/hook\n")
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
		write("config", snapshotConfig)
		write("opencode.gitconfig", snapshotSettings+"\n")
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); !errors.Is(err, errOpenCodeSnapshotConfig) {
			t.Fatalf("changed native settings: %v", err)
		}
		write("opencode.gitconfig", snapshotSettings)
		resolved := inspectOpenCodeTask(t.Context(), onHost, durable, true)
		if resolved.TaskID != durable.TaskID || !resolved.AllowsAutomaticNativeOnHost(&onHost, &waitingOnHost) {
			t.Fatalf("verified snapshot publication could not restore eligibility: %+v", resolved)
		}
	})
	t.Run("retained automation input before preflight", func(t *testing.T) {
		execute(`INSERT INTO automation (id, last_message_id, status) VALUES ('fixture-automation', 'pending-automation-input', 'done')`)
		execute(`INSERT INTO session_inbox VALUES ('ordinary-input', ?)`, id)
		defer execute(`DELETE FROM automation; DELETE FROM session_inbox`)
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); err != nil {
			t.Fatalf("settled automation and unrelated input prevented startup: %v", err)
		}
		execute(`INSERT INTO session_inbox VALUES ('pending-automation-input', 'ses_other_fixture')`)
		_, err := prepareNativeResumeContext(t.Context(), NativeResume{
			Activity: activity, Task: inProgress, WaitingBoot: waiting.ExecutionBoot,
		})
		if !errors.Is(err, errOpenCodeAutomaticPendingAutomation) {
			t.Fatalf("a pending automation for another conversation reached native probes: %v", err)
		}
		var pending int
		if err := db.QueryRow(`SELECT COUNT(*) FROM session_inbox WHERE id = 'pending-automation-input'`).Scan(&pending); err != nil || pending != 1 {
			t.Fatalf("preflight did not preserve the pending automation: count=%d, err=%v", pending, err)
		}
		if err := validateOpenCodeV2State(t.Context(), activity); err != nil {
			t.Fatalf("pending automation prevented manual conversation verification: %v", err)
		}
	})
	t.Run("active automation before preflight", func(t *testing.T) {
		defer execute(`DELETE FROM automation`)
		execute(`INSERT INTO automation (id, status, action) VALUES ('scheduled', 'active', '{"type":"code"}')`)
		_, err := prepareNativeResumeContext(t.Context(), NativeResume{
			Activity: activity, Task: inProgress, WaitingBoot: waiting.ExecutionBoot,
		})
		if !errors.Is(err, errOpenCodeAutomaticActiveAutomation) {
			t.Fatalf("an active Code Mode automation reached native probes: %v", err)
		}
		if err := validateOpenCodeV2State(t.Context(), activity); err != nil {
			t.Fatalf("active automation prevented manual conversation verification: %v", err)
		}
		execute(`UPDATE automation SET action = '{"type":"shell"}' WHERE id = 'scheduled'`)
		// A due shell action runs without any connection, so no startup
		// gate on any platform admits it.
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); !errors.Is(err, errOpenCodeAutomaticActiveAutomation) {
			t.Fatalf("active shell automation reached startup on %s: %v", runtime.GOOS, err)
		}
		execute(`UPDATE automation SET action = 'invalid' WHERE id = 'scheduled'`)
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); !errors.Is(err, errOpenCodeAutomaticActiveAutomation) {
			t.Fatalf("active automation with an unreadable action reached startup: %v", err)
		}
		execute(`UPDATE automation SET status = 'paused' WHERE id = 'scheduled'`)
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); err != nil {
			t.Fatalf("paused automation prevented startup: %v", err)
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
		execute(`INSERT INTO credential VALUES
			('console', 'opencode', '{"type":"key","key":"fixture"}', 0, 2),
			('external', 'opencode', '{"type":"external","methodID":"fixture"}', 1, 1)`)
		if err := verifyOpenCodeAutomaticStartup(t.Context(), activity); err != nil {
			t.Fatalf("selected external connection: %v", err)
		}
		execute(`UPDATE credential SET active = 0 WHERE id = 'external'`)
		for _, value := range []string{`{"type":"key","key":"fixture"}`, `{"type":"oauth"}`, "invalid"} {
			execute(`UPDATE credential SET value = ? WHERE id = 'console'`, value)
			_, err := prepareNativeResumeContext(t.Context(), NativeResume{
				Activity: activity, Task: inProgress, WaitingBoot: waiting.ExecutionBoot,
			})
			if !errors.Is(err, errOpenCodeAutomaticRemote) {
				t.Fatalf("selected Console connection reached native probes: %v", err)
			}
			if err := validateOpenCodeV2State(t.Context(), activity); err != nil {
				t.Fatalf("Console connection prevented exact manual recovery: %v", err)
			}
		}
		execute(`DELETE FROM credential WHERE integration_id = 'opencode'`)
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

func TestLegacyOpenCodeProjectionOmitsStartupProof(t *testing.T) {
	configuration := &NativeConfiguration{
		OpenCodeProfile:       openCodeProfilePrefix + strings.Repeat("b", 64),
		OpenCodePluginProof:   strings.Repeat("c", 64),
		OpenCodePluginRoots:   []string{t.TempDir()},
		OpenCodeSkillRoots:    []string{t.TempDir()},
		OpenCodeGitSystemPath: filepath.Join(t.TempDir(), "gitconfig"),
	}
	event := &Event{Kind: "cli", CLI: "opencode", Configuration: configuration}
	projected := withoutOpenCodeProfile(event)
	if projected.Configuration.OpenCodeProfile != "" || projected.Configuration.OpenCodePluginProof != "" ||
		len(projected.Configuration.OpenCodePluginRoots) != 0 || len(projected.Configuration.OpenCodeSkillRoots) != 0 ||
		projected.Configuration.OpenCodeGitSystemPath != "" {
		t.Fatal("legacy event still includes OpenCode startup proof metadata")
	}
	if event.Configuration.OpenCodeProfile == "" || event.Configuration.OpenCodePluginProof == "" ||
		len(event.Configuration.OpenCodePluginRoots) != 1 || len(event.Configuration.OpenCodeSkillRoots) != 1 ||
		event.Configuration.OpenCodeGitSystemPath == "" {
		t.Fatal("legacy projection changed the original checkpoint")
	}
}

func TestOpenCodeSnapshotLooseReferencesRejectLinks(t *testing.T) {
	for _, directory := range []bool{false, true} {
		name := "leaf"
		if directory {
			name = "directory"
		}
		t.Run(name, func(t *testing.T) {
			store := t.TempDir()
			refs := filepath.Join(store, "refs")
			alternate := filepath.Join(store, "alternate")
			for _, path := range []string{refs, alternate} {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(alternate, "fixture")
			if err := os.WriteFile(file, []byte(strings.Repeat("a", 40)+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			target := file
			if directory {
				target = alternate
			}
			if err := os.Symlink(target, filepath.Join(refs, "redirected")); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(store)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			files := make(map[string][]byte)
			entries, size := 10, 4096
			if err := captureOpenCodeLooseRefs(t.Context(), root, "refs", "", files, &entries, &size, false); !errors.Is(err, errOpenCodeSnapshotConfig) {
				t.Fatalf("redirected reference admitted: %v", err)
			}
		})
	}
}
