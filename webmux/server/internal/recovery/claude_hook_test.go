package recovery

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClaudeJournalFindsProjectAfterEarlierWorktreeRecords(t *testing.T) {
	home, original, later := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	const id = "08bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	project := filepath.Join(home, "projects", "original-worktree")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(project, id+".jsonl")
	record := func(cwd string) string {
		data, err := json.Marshal(map[string]string{
			"sessionId": id, "cwd": cwd, "fixture": strings.Repeat("x", 2400),
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(data) + "\n"
	}
	if err := os.WriteFile(file, []byte(strings.Repeat(record(original), 2807)+record(later)), 0600); err != nil {
		t.Fatal(err)
	}
	if got := claudeObservedStateFile(id, later, file); got != file {
		t.Fatalf("later worktree journal = %q, want %q", got, file)
	}
	if got := claudeStateFile(id, t.TempDir()); got != "" {
		t.Fatalf("unrelated worktree inherited conversation: %q", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := claudeStateFileContext(ctx, id, later); got != "" {
		t.Fatalf("cancelled lookup returned journal: %q", got)
	}
}

func TestClaudeTaskHooksRequireQualifiedVersionAndPlatform(t *testing.T) {
	for _, test := range []struct {
		platform, architecture, version string
		supported                       bool
	}{
		{"darwin", "arm64", "2.1.345 (Claude Code)", true},
		{"darwin", "amd64", "2.1.345 (Claude Code)", false},
		{"linux", "arm64", "2.1.345 (Claude Code)", false},
		{"linux", "arm64", "2.1.347 (Claude Code)", true},
		{"linux", "amd64", "2.1.346 (Claude Code)", true},
		{"linux", "arm64", "2.1.346 (Claude Code)", false},
		{"linux", "amd64", "2.1.347 (Claude Code)", true},
		{"darwin", "arm64", "2.1.347 (Claude Code)", false},
		{"windows", "arm64", "2.1.345 (Claude Code)", false},
		{"darwin", "arm64", "2.1.344 (Claude Code)", false},
		{"darwin", "arm64", "2.1.346 (Claude Code)", false},
		{"darwin", "arm64", claudeTaskObservationVersion, true},
		{"linux", "amd64", claudeTaskObservationVersion, true},
		{"windows", "arm64", claudeTaskObservationVersion, true},
	} {
		if got := claudeTaskHooksSupported(test.platform, test.architecture, test.version); got != test.supported {
			t.Errorf("%s/%s %s: task hooks supported = %t, want %t", test.platform, test.architecture, test.version, got, test.supported)
		}
	}
}

func TestClaudeHookEligibilityPreservesSettingsAndNativeOptOuts(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SAFE_MODE", "")
	for _, version := range []string{"2.1.322 (Claude Code)", "2.1.341 (Claude Code)"} {
		t.Run(version, func(t *testing.T) {
			if !claudeHookEligible(version, []string{"--restricted", "--strict-mcp-config", "--tools", ""}) {
				t.Fatal("qualified restricted invocation excluded")
			}
			for _, args := range [][]string{{"--safe-mode"}, {"--bare"}, {"--settings", "custom.json"}, {"--settings={}"}, {"--setting-sources", ""}, {"--print"}, {"-p"}, {"--agent", "custom"}} {
				if claudeHookEligible(version, args) {
					t.Fatal("native opt-out or settings override was replaced", args)
				}
			}
			t.Setenv("CLAUDE_CODE_SAFE_MODE", "1")
			if claudeHookEligible(version, nil) {
				t.Fatal("native safe-mode environment bypassed")
			}
		})
	}
	for _, version := range []string{"2.1.323 (Claude Code)", "2.1.340 (Claude Code)", "2.1.342 (Claude Code)"} {
		if claudeHookEligible(version, nil) {
			t.Fatal("unqualified native version accepted", version)
		}
	}
}

func TestClaudeReviewLaunchDisablesImplicitContinuation(t *testing.T) {
	original := []string{"--resume", "08bbfe0e-d31c-4cb6-9d18-546eea56a08c", "--permission-mode", "plan"}
	observer := &claudeObserver{hooks: map[string]any{"SessionStart": []string{"fixture-hook"}}}
	if got := claudeLaunchArgs(original, nil, false); !slices.Equal(got, original) {
		t.Fatalf("ordinary Claude launch changed: %q", got)
	}
	for _, tc := range []struct {
		name     string
		observer *claudeObserver
	}{
		{name: "with observer", observer: observer},
		{name: "without observer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := claudeLaunchArgs(original, tc.observer, true)
			var settings struct {
				Env   map[string]string
				Hooks map[string]json.RawMessage
			}
			if args[0] != "--settings" || !slices.Equal(args[2:], original) ||
				json.Unmarshal([]byte(args[1]), &settings) != nil || settings.Env["CLAUDE_CODE_RESUME_INTERRUPTED_TURN"] != "0" ||
				(settings.Hooks["SessionStart"] != nil) != (tc.observer != nil) {
				t.Fatalf("unexpected conversation review launch: %q", args)
			}
		})
	}
}

func claudeObservationFixture(t *testing.T) (claudeSessionObservation, string) {
	t.Helper()
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	dir := filepath.Join(root, "projects", "encoded-project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	id := "08bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	file := filepath.Join(dir, id+".jsonl")
	data, _ := json.Marshal(map[string]string{"sessionId": id, "cwd": project})
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return claudeSessionObservation{Event: "SessionStart", SessionID: id, Transcript: file, Cwd: project, Source: "resume"}, project
}

func TestClaudeHookReportsChangedNativeSessionAndRetainsManualConfidence(t *testing.T) {
	observation, project := claudeObservationFixture(t)
	event := Event{Kind: "cli", CLI: "claude", SessionID: "18bbfe0e-d31c-4cb6-9d18-546eea56a08c", NativeEvidence: "launch-selector"}
	observeClaudeSession(&event, observation, project, "")
	if event.SessionID != observation.SessionID || event.StateFile != observation.Transcript || event.NativeEvidence != "native-hook" {
		t.Fatal("native selection did not replace launch selector", event)
	}
	a := &Activity{CLI: event.CLI, NativeSessionID: event.SessionID, NativeEvidence: event.NativeEvidence}
	if !a.NativeRecoverable() || a.CanAutoResumeNative() {
		t.Fatal("hook observation lost native recovery or gained automatic confidence", a)
	}
	packet, err := SignedPacket(event, "terminal-key")
	if err != nil {
		t.Fatal(err)
	}
	var decoder Decoder
	_, events := decoder.Feed(packet)
	if len(events) != 1 || !Verify(events[0], "terminal-key") || Verify(events[0], "other-key") {
		t.Fatal("native hook provenance did not retain terminal authentication")
	}
	foreign := observation
	foreign.Cwd = t.TempDir()
	observeClaudeSession(&event, foreign, project, "")
	if event.SessionID != observation.SessionID || event.NativeEvidence != "unavailable" {
		t.Fatal("cross-project observation kept active confidence or erased last evidence", event)
	}
}

func TestClaudeHookRejectsSubagentsUnknownEventsAndForeignTranscriptPaths(t *testing.T) {
	observation, project := claudeObservationFixture(t)
	original := Event{CLI: "claude", SessionID: "selected", NativeEvidence: "launch-selector"}
	for _, change := range []func(*claudeSessionObservation){
		func(o *claudeSessionObservation) { o.AgentID = "subagent" }, func(o *claudeSessionObservation) { o.Event = "PreToolUse" }, func(o *claudeSessionObservation) { o.Source = "unknown" }, func(o *claudeSessionObservation) { o.SessionID = "not-native" },
	} {
		bad := observation
		change(&bad)
		event := original
		observeClaudeSession(&event, bad, project, "")
		if event.SessionID != original.SessionID || event.NativeEvidence != original.NativeEvidence {
			t.Fatal("untrusted observation changed native state", event)
		}
	}
	if got := claudeObservedStateFile(observation.SessionID, project, filepath.Join(t.TempDir(), "unrelated.jsonl")); got != "" {
		t.Fatal("unverified native path accepted", got)
	}
}

func TestClaudeHookEvidenceHonorsLoggingPause(t *testing.T) {
	hostFixture(t)
	first := Event{Kind: "cli", CLI: "claude", Instance: "native-cli", SessionID: "08bbfe0e-d31c-4cb6-9d18-546eea56a08c", NativeEvidence: "native-hook"}
	if err := RecordHostEvent(first); err != nil {
		t.Fatal(err)
	}
	if got := hostSnapshot(t).CLI; got == nil || got.NativeEvidence != "native-hook" {
		t.Fatal("hook provenance lost in host snapshot", got)
	}
	paused := false
	response := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "policy", Recording: &paused})
	if response.Error != "" {
		t.Fatal(response.Error)
	}
	second := first
	second.SessionID = "18bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	if err := RecordHostEvent(second); err != nil {
		t.Fatal(err)
	}
	if got := hostSnapshot(t).CLI; got == nil || got.SessionID != first.SessionID {
		t.Fatal("paused hook capture replaced retained evidence", got)
	}
	if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
		t.Fatal(err)
	}
	if err := RecordHostEvent(second); err != nil {
		t.Fatal(err)
	}
	if got := hostSnapshot(t).CLI; got == nil || got.SessionID != second.SessionID || got.NativeEvidence != "native-hook" {
		t.Fatal("resumed hook capture lost current evidence", got)
	}
}

func TestClaudeReviewRequiresOriginalResumeReceipt(t *testing.T) {
	observation, project := claudeObservationFixture(t)
	if !observation.confirmsReview(observation.SessionID, project) {
		t.Fatal("matching resume receipt was rejected")
	}
	for _, change := range []struct {
		name string
		edit func(*claudeSessionObservation)
	}{
		{"transient startup", func(o *claudeSessionObservation) { o.Source = "startup" }},
		{"another conversation", func(o *claudeSessionObservation) { o.SessionID = "18bbfe0e-d31c-4cb6-9d18-546eea56a08c" }},
		{"another working directory", func(o *claudeSessionObservation) { o.Cwd = t.TempDir() }},
		{"another journal", func(o *claudeSessionObservation) { o.Transcript = filepath.Join(t.TempDir(), "other.jsonl") }},
	} {
		t.Run(change.name, func(t *testing.T) {
			candidate := observation
			change.edit(&candidate)
			if candidate.confirmsReview(observation.SessionID, project) {
				t.Fatalf("unrelated receipt was accepted: %+v", candidate)
			}
		})
	}
}

func TestClaudeReviewRetainsOriginalAfterDelayedStartup(t *testing.T) {
	resume, project := claudeObservationFixture(t)
	startup := resume
	startup.Source = "startup"
	startup.SessionID = "18bbfe0e-d31c-4cb6-9d18-546eea56a08c"
	startup.Transcript = filepath.Join(filepath.Dir(resume.Transcript), startup.SessionID+".jsonl")
	data, _ := json.Marshal(map[string]string{"sessionId": startup.SessionID, "cwd": project})
	if err := os.WriteFile(startup.Transcript, data, 0600); err != nil {
		t.Fatal(err)
	}
	event := Event{Kind: "cli", CLI: "claude"}
	if !resume.confirmsReview(resume.SessionID, project) {
		t.Fatal("fixture did not verify original conversation")
	}
	if !observeClaudeSession(&event, resume, project, resume.SessionID) {
		t.Fatal("verified resume was ignored")
	}
	if observeClaudeSession(&event, startup, project, resume.SessionID) {
		t.Fatal("delayed startup supplied a new transcript for review")
	}
	if event.SessionID != resume.SessionID || event.StateFile != resume.Transcript {
		t.Fatal("delayed startup replaced the verified conversation", event.SessionID)
	}
	fork := startup
	fork.Source = "fork"
	if !observeClaudeSession(&event, fork, project, resume.SessionID) {
		t.Fatal("explicit conversation change did not supply a new transcript")
	}
	if event.SessionID != fork.SessionID || event.StateFile != fork.Transcript {
		t.Fatal("explicit conversation change was ignored", event.SessionID)
	}
	ordinary := Event{Kind: "cli", CLI: "claude"}
	if !observeClaudeSession(&ordinary, startup, project, "") || ordinary.SessionID != startup.SessionID {
		t.Fatal("ordinary startup lost its first conversation", ordinary.SessionID)
	}
}

func TestClaudeReviewCommandUsesQualifiedNativeBuilds(t *testing.T) {
	for _, test := range []struct {
		platform, architecture, version string
		supported                       bool
	}{
		{"linux", "amd64", "2.1.341 (Claude Code)", true},
		{"linux", "amd64", "2.1.337 (Claude Code)", true},
		{"linux", "arm64", "2.1.337 (Claude Code)", false},
		{"linux", "amd64", "2.1.346 (Claude Code)", true},
		{"linux", "arm64", "2.1.346 (Claude Code)", true},
		{"linux", "arm64", "2.1.347 (Claude Code)", true},
		{"linux", "amd64", "2.1.347 (Claude Code)", true},
		{"linux", "arm64", "2.1.358 (Claude Code)", true},
		{"linux", "amd64", "2.1.358 (Claude Code)", false},
		{"darwin", "arm64", "2.1.358 (Claude Code)", false},
		{"windows", "arm64", "2.1.358 (Claude Code)", false},
		{"linux", "arm64", "2.1.359 (Claude Code)", false},
		{"darwin", "arm64", "2.1.346 (Claude Code)", false},
		{"windows", "amd64", "2.1.346 (Claude Code)", false},
		{"linux", "arm64", "2.1.333 (Claude Code)", true},
		{"linux", "amd64", "2.1.333 (Claude Code)", false},
		{"linux", "arm64", "2.1.345 (Claude Code)", true},
		{"linux", "amd64", "2.1.345 (Claude Code)", false},
		{"darwin", "arm64", "2.1.345 (Claude Code)", true},
		{"darwin", "amd64", "2.1.345 (Claude Code)", false},
		{"darwin", "arm64", "2.1.326 (Claude Code)", true},
		{"darwin", "arm64", "2.1.327 (Claude Code)", true},
		{"darwin", "amd64", "2.1.327 (Claude Code)", false},
		{"linux", "arm64", "2.1.327 (Claude Code)", false},
		{"windows", "amd64", "2.1.341 (Claude Code)", true},
		{"windows", "amd64", "2.1.326 (Claude Code)", false},
		{"windows", "arm64", "2.1.341 (Claude Code)", true},
	} {
		if got := claudeReviewCommandSupported(test.platform, test.architecture, test.version); got != test.supported {
			t.Errorf("%s/%s %s qualified = %v, want %v", test.platform, test.architecture, test.version, got, test.supported)
		}
	}
}
