package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const testHostSession = "6b06908a-83c3-4050-9e98-a83bbd412681"
const testHostKey = "cb14a8b8274769763bb4e2e942ed624c"

func hostFixture(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("LocalAppData", filepath.Join(home, "cache"))
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", "")
	t.Setenv("WEBMUX_RECOVERY_SESSION", testHostSession)
	t.Setenv("WEBMUX_RECOVERY_KEY", testHostKey)
	if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
		t.Fatal(err)
	}
}

func hostSnapshot(t *testing.T) HostState {
	t.Helper()
	state, err := updateHostState(testHostSession, testHostKey, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestWaitingWorkerRetainsOwnershipAfterLateOriginalShellEvents(t *testing.T) {
	hostFixture(t)
	original := Event{Kind: "command", Instance: "original-shell", Cwd: "/project", Command: "claude"}
	if err := RecordHostEvent(original); err != nil {
		t.Fatal(err)
	}
	waiting := Event{Kind: "control", Mode: "waiting", Instance: "replacement-worker", Endpoint: "/private/waiting-socket"}
	if err := RecordHostEvent(waiting); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(hostSnapshot(t))
	for _, instance := range []string{"original-shell", ""} {
		if err := RecordHostEvent(Event{Kind: "shell", Instance: instance, Cwd: "/old-shell"}); err != nil {
			t.Fatal(err)
		}
		after, _ := json.Marshal(hostSnapshot(t))
		if !bytes.Equal(before, after) {
			t.Fatalf("late shell from %q replaced the waiting worker or its retained activity", instance)
		}
	}
	// Once that exact worker consumes the explicit shell action, its prompt
	// is authoritative again. Refusing stale output must not strand the shell.
	waiting.Mode = "consumed"
	if err := RecordHostEvent(waiting); err != nil {
		t.Fatal(err)
	}
	if err := RecordHostEvent(Event{Kind: "shell", Instance: waiting.Instance, Cwd: "/project"}); err != nil {
		t.Fatal(err)
	}
	state := hostSnapshot(t)
	if state.Control.Mode != "active" || !state.Control.Ready || state.Control.Instance != waiting.Instance {
		t.Fatal("the consumed worker could not return to its shell", state.Control)
	}
}

func TestHostCapturePauseRetainsEvidenceAndSuppressesNewActivity(t *testing.T) {
	hostFixture(t)
	command := Event{Kind: "command", Instance: "old", Cwd: "/project", Command: "git status"}
	if err := RecordHostEvent(command); err != nil {
		t.Fatal(err)
	}
	saved := hostSnapshot(t)
	paused := false
	response := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "policy", Recording: &paused})
	if response.Error != "" || response.Recording {
		t.Fatal(response)
	}
	for _, event := range []Event{
		{Kind: "command", Command: "private activity", Cwd: "/private"},
		{Kind: "cli", CLI: "codex", SessionID: testHostSession},
		{Kind: "complete"}, {Kind: "shell", Cwd: "/private"},
	} {
		if err := RecordHostEvent(event); err != nil {
			t.Fatal(err)
		}
	}
	state := hostSnapshot(t)
	want, _ := json.Marshal(saved.Command)
	got, _ := json.Marshal(state.Command)
	if !bytes.Equal(want, got) || state.CLI != nil || state.Complete != nil || state.Shell != nil || state.Revision != response.Revision {
		t.Fatalf("paused capture changed evidence: %+v", state)
	}
	if err := RecordHostEvent(Event{Kind: "control", Instance: "new", Mode: "waiting"}); err != nil {
		t.Fatal(err)
	}
	if hostSnapshot(t).Control == nil {
		t.Fatal("pause disabled recovery control")
	}
	if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
		t.Fatal(err)
	}
	if err := RecordHostEvent(Event{Kind: "command", Instance: "new", Command: "pwd"}); err != nil {
		t.Fatal(err)
	}
	if hostSnapshot(t).Command.Command != "pwd" {
		t.Fatal("resume did not append new activity to this session")
	}
}

func TestHostSnapshotAuthenticatesAndPreservesRedaction(t *testing.T) {
	hostFixture(t)
	synthetic := strings.Repeat("s", 24)
	if err := RecordHostEvent(Event{Kind: "command", Command: "curl --token " + synthetic}); err != nil {
		t.Fatal(err)
	}
	request := RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "snapshot"}
	response := HostRPC(context.Background(), request)
	if response.Error != "" || len(response.Events) != 1 || !Verify(response.Events[0], testHostKey) || !response.Events[0].Redacted {
		t.Fatal(response)
	}
	data, _ := json.Marshal(response)
	if strings.Contains(string(data), synthetic) || strings.Contains(string(data), "key_digest") || strings.Contains(string(data), testHostKey) {
		t.Fatal("snapshot exposed private data")
	}
	if cachedActivity(hostSnapshot(t)).Replayable {
		t.Fatal("redacted cached command became replayable")
	}
	request.Key = "00000000000000000000000000000000"
	response = HostRPC(context.Background(), request)
	if response.Error == "" || len(response.Events) != 0 || response.Revision != 0 {
		t.Fatal("foreign key read host evidence")
	}
}

func TestHostStateConcurrentWritersDoNotLoseCommittedIntents(t *testing.T) {
	hostFixture(t)
	var group sync.WaitGroup
	for i := 0; i < 24; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error {
				state.Consumed = append(state.Consumed, "owned-intent")
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	state := hostSnapshot(t)
	if len(state.Consumed) != 24 || state.Revision != 25 {
		t.Fatalf("lost durable updates: %+v", state)
	}
}

func TestEmptyHostCacheCanBeSeededWithoutOverwritingNewerEvidenceOrCapturePolicy(t *testing.T) {
	hostFixture(t)
	seed := &Activity{Command: "old command", Cwd: "/project", Running: true, Replayable: true, ShellInstance: "old"}
	if err := InitializeHostEvidence(testHostSession, testHostKey, false, seed); err != nil {
		t.Fatal(err)
	}
	state := hostSnapshot(t)
	if !state.Recording || state.Command == nil || state.Command.Command != seed.Command {
		t.Fatal("bootstrap changed an existing recording policy or lost saved evidence")
	}
	if err := RecordHostEvent(Event{Kind: "command", Command: "newer command", Instance: "current"}); err != nil {
		t.Fatal(err)
	}
	if err := InitializeHostEvidence(testHostSession, testHostKey, false, seed); err != nil {
		t.Fatal(err)
	}
	if hostSnapshot(t).Command.Command != "newer command" {
		t.Fatal("controller seed replaced newer host evidence")
	}
}

func TestCLIHomeOverridesKeepTheOriginalHostEvidenceCache(t *testing.T) {
	hostFixture(t)
	cacheRoot, err := HostCacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", cacheRoot)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	configuration := captureNativeConfiguration("opencode")
	event := Event{Kind: "cli", Instance: "owning-shell", CLI: "opencode", Configuration: configuration, SessionID: "ses_abcdef123456"}
	if err := RecordHostEvent(event); err != nil {
		t.Fatal(err)
	}
	state := hostSnapshot(t)
	if state.CLI == nil || state.CLI.Configuration.Roots["HOME"] != os.Getenv("HOME") {
		t.Fatal("CLI root overrides redirected activity away from the provider cache")
	}
	activity := cachedActivity(state)
	activity.Configuration.Roots["HOME"] = "/mutated-copy"
	if state.CLI.Configuration.Roots["HOME"] == "/mutated-copy" {
		t.Fatal("cached activity aliases host configuration")
	}
}

func TestPausedCaptureCanObservePromptReadinessWithoutSavingItsDirectory(t *testing.T) {
	hostFixture(t)
	if err := RecordHostEvent(Event{Kind: "command", Instance: "shell", Cwd: "/recorded-project", Command: "previous activity"}); err != nil {
		t.Fatal(err)
	}
	if err := InitializeHostState(testHostSession, testHostKey, false); err != nil {
		t.Fatal(err)
	}
	if err := RecordHostEvent(Event{Kind: "shell", Instance: "shell", Cwd: "/private-directory-after-pause", Platform: "linux"}); err != nil {
		t.Fatal(err)
	}
	state := hostSnapshot(t)
	data, _ := json.Marshal(state)
	if state.Control == nil || !state.Control.Ready || state.Shell != nil || state.Complete == nil || strings.Contains(string(data), "/private-directory-after-pause") {
		t.Fatal("pause lost readiness or retained private directory data")
	}
	if state.Command.Command != "previous activity" {
		t.Fatal("pause replaced the recorded command")
	}
}

func TestHostStateRejectsTraversalLinksAndOversizedRPC(t *testing.T) {
	hostFixture(t)
	if _, _, err := hostStateDirectory("../other"); err == nil {
		t.Fatal("accepted directory traversal")
	}
	dir, _, _ := hostStateDirectory(testHostSession)
	if err := os.Rename(filepath.Join(dir, "state.json"), filepath.Join(dir, "other.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.json", filepath.Join(dir, "state.json")); err == nil {
		if _, err := updateHostState(testHostSession, testHostKey, false, nil); err == nil {
			t.Fatal("accepted substituted state symlink")
		}
	}
	var response bytes.Buffer
	if err := ServeRPC(context.Background(), strings.NewReader(strings.Repeat(" ", maxRPCBytes+1)), &response); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(response.String(), "exceeds its limit") {
		t.Fatal("unbounded RPC input")
	}
	response.Reset()
	_ = ServeRPC(context.Background(), strings.NewReader(`{} {}`), &response)
	if !strings.Contains(response.String(), "invalid recovery control message") {
		t.Fatal("accepted multiple control requests")
	}
}

func TestNativeEvidenceSurvivesHostSeedAndAuthenticatedSnapshot(t *testing.T) {
	hostFixture(t)
	seed := &Activity{CLI: "codex", NativeSessionID: testHostSession, NativeEvidence: "launch-selector", Cwd: "/project", Running: true}
	if err := InitializeHostEvidence(testHostSession, testHostKey, true, seed); err != nil {
		t.Fatal(err)
	}
	response := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "snapshot"})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	found := false
	for _, event := range response.Events {
		if event.Kind == "cli" {
			found = Verify(event, testHostKey) && event.NativeEvidence == "launch-selector"
		}
	}
	activity := cachedActivity(hostSnapshot(t))
	if !found || activity.NativeEvidence != "launch-selector" || activity.CanAutoResumeNative() {
		t.Fatal("host seed promoted an initial selector to current native state", activity)
	}
}

func TestNativeRecoveryExitKeepsConsumedActionAndCurrentControl(t *testing.T) {
	request := waitingFixture(t)
	instance := request.Action.Instance
	prepared, err := acceptWaitingAction(request, testHostSession, testHostKey, instance, preflightAction)
	if err != nil {
		t.Fatal(err)
	}
	if err := recordNativeRecoveryFailure(testHostSession, testHostKey, "replaced-worker", prepared.ID); err != nil {
		t.Fatal(err)
	}
	if hostSnapshot(t).NativeRecoveryFailure != "" {
		t.Fatal("a replaced worker reported failure for the current action")
	}
	if err := recordNativeRecoveryFailure(testHostSession, testHostKey, instance, prepared.ID); err != nil {
		t.Fatal(err)
	}
	if err := RecordHostEvent(Event{Kind: "shell", Instance: instance}); err != nil {
		t.Fatal(err)
	}
	state := hostSnapshot(t)
	events, err := SignedHostEvents(state, testHostKey)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Consumed) != 1 || state.Consumed[0] != prepared.ID {
		t.Fatalf("failure changed consumption: %v", state.Consumed)
	}
	failure, control := events[len(events)-2], events[len(events)-1]
	if failure.Mode != NativeRecoveryFailedControl || failure.Instance != prepared.ID || !Verify(failure, testHostKey) ||
		control.Mode != "active" || !control.Ready {
		t.Fatalf("wrong failure or current control: %+v, %+v", failure, control)
	}
}
