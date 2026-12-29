package recovery

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNativeSelectorsNeverGuessLatestOrReplayBypassFlags(t *testing.T) {
	uuid := "12345678-1234-4123-a123-123456789abc"
	for _, tc := range []struct {
		cli, id string
		args    []string
	}{
		{"codex", uuid, []string{"codex", "resume", uuid}},
		{"claude", uuid, []string{"claude", "--resume", uuid}},
		{"cursor", uuid, []string{"agent", "--resume", uuid}},
		{"opencode", "ses_abcdef123456", []string{"opencode", "--session", "ses_abcdef123456"}},
	} {
		args, err := ResumeArgv(tc.cli, tc.id)
		if err != nil || !reflect.DeepEqual(args, tc.args) {
			t.Fatalf("%s: %v %v", tc.cli, args, err)
		}
		if got := SelectedNativeID(tc.cli, args[1:]); got != tc.id {
			t.Fatalf("selected %s instead of %s", got, tc.id)
		}
	}
	for _, id := range []string{"", "--last", "$(touch sentinel)", "../../other-user", uuid + "\nexit"} {
		if _, err := ResumeArgv("codex", id); err == nil {
			t.Fatalf("accepted unsafe selector %q", id)
		}
	}
	if _, err := ResumeArgv("unqualified-cli", uuid); err == nil {
		t.Fatal("invented a resume command")
	}
	for _, tc := range []struct {
		cli  string
		args []string
	}{
		{"claude", []string{"--resume"}}, {"claude", []string{"-r", "named-conversation"}},
		{"cursor", []string{"--resume"}}, {"opencode", []string{"--session", "invalid"}},
		{"cursor", []string{"ls"}}, {"cursor", []string{"resume"}},
		{"claude", []string{"--from-pr", "318"}}, {"claude", []string{"--teleport"}},
		{"claude", []string{"--cloud=conversation"}}, {"claude", []string{"--fork-session"}},
		{"opencode", []string{"--fork"}},
	} {
		if !hasSessionSelection(tc.cli, tc.args) {
			t.Fatal("would replace the user's native session selector with a fresh session")
		}
	}
}

func TestNativeControlCommandsDoNotAllocateConversations(t *testing.T) {
	for _, tc := range []struct {
		cli  string
		args []string
	}{
		{"cursor", []string{"--list-models"}}, {"opencode", []string{"agent", "list"}},
		{"opencode", []string{"acp"}}, {"claude", []string{"agents", "list"}},
		{"claude", []string{"doctor"}}, {"claude", []string{"setup-token"}},
	} {
		if !commandOnly(tc.cli, tc.args) {
			t.Fatalf("would allocate a conversation for %s %v", tc.cli, tc.args)
		}
	}
	if commandOnly("cursor", []string{"agent", "explain this project"}) {
		t.Fatal("Cursor's interactive agent subcommand was excluded")
	}
}

func TestLocalCodexExecKeepsOtherLaunchScopes(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"exec", "--json", "work here"}, true},
		{[]string{"exec", "--", "resume"}, true},
		{[]string{"--no-alt-screen", "work here"}, false},
		{[]string{"exec", "--json", "resume", "--last"}, false},
		{[]string{"exec", "fork", "--last"}, false},
		{[]string{"exec", "review"}, false},
		{[]string{"exec", "--remote=wss://example.test"}, false},
		{[]string{"exec", "--worktree"}, false},
		{[]string{"exec", "--cd", "/other"}, false},
		{[]string{"exec", "-C/other"}, false},
	} {
		if got := localCodexExec(tc.args); got != tc.want {
			t.Errorf("localCodexExec(%q) = %t, want %t", tc.args, got, tc.want)
		}
	}
}

func TestForkedConversationDoesNotRetainTheSourceNativeIdentity(t *testing.T) {
	id := "12345678-1234-4123-a123-123456789abc"
	for _, tc := range []struct {
		cli  string
		args []string
	}{
		{"claude", []string{"--resume", id, "--fork-session"}},
		{"cursor", []string{"--resume", id, "--worktree"}},
		{"opencode", []string{"--session", "ses_abcdef123456", "--fork"}},
	} {
		if SelectedNativeID(tc.cli, tc.args) != "" || !hasSessionSelection(tc.cli, tc.args) {
			t.Fatalf("would recover or replace source conversation: %s %v", tc.cli, tc.args)
		}
	}
}

func TestCursorResolutionRejectsAnUnrelatedAgentAndUsesVerifiedAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixtures")
	}
	dir := t.TempDir()
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", dir)
	write := func(name, help string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nprintf '%s\\n' '"+help+"'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("agent", "Grok Build TUI --resume --session-id")
	if _, _, err := cursorCLI(); err == nil {
		t.Fatal("unrelated agent accepted as Cursor")
	}
	write("cursor-agent", "Start the Cursor Agent --resume create-chat")
	name, binary, err := cursorCLI()
	if err != nil || name != "cursor-agent" || binary != filepath.Join(dir, name) {
		t.Fatalf("verified alias unavailable: %q %q %v", name, binary, err)
	}
}

func TestRecoveryMetadataDoesNotRetainCredentialArguments(t *testing.T) {
	for _, line := range []string{"agent --api-key private-value", "AUTH_TOKEN=private-value codex", "tool --password=private-value"} {
		command, replayable := SafeCommand(line)
		if replayable || command == line {
			t.Fatalf("retained credential-bearing command: %s", line)
		}
	}
	if command, replayable := SafeCommand("git status --short"); !replayable || command != "git status --short" {
		t.Fatal("ordinary command lost")
	}
	args := safeArgv([]string{"agent", "--api-key", "private-value", "prompt"})
	if len(args) != 2 || args[1] != "[credential arguments omitted]" {
		t.Fatal("retained CLI credential")
	}
}

func TestMetadataSignatureIsBoundToThePersistedTerminal(t *testing.T) {
	packet, err := SignedPacket(Event{Kind: "command", Command: "git status", Instance: "shell"}, "terminal-key")
	if err != nil {
		t.Fatal(err)
	}
	var decoder Decoder
	_, events := decoder.Feed(packet)
	if len(events) != 1 || !Verify(events[0], "terminal-key") || Verify(events[0], "other-terminal") {
		t.Fatal("cross-terminal signature accepted")
	}
	events[0].Command = "different command"
	if Verify(events[0], "terminal-key") {
		t.Fatal("tampered command accepted")
	}
	if Verify(Event{Kind: "cli", CLI: "codex"}, "terminal-key") {
		t.Fatal("unsigned output trusted")
	}
}

func TestOpenFileProbeExcludesExitedInventoryProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tests the Unix lsof observer")
	}
	previous := observeOpenFilesWithLsof
	observeOpenFilesWithLsof = true
	t.Cleanup(func() { observeOpenFilesWithLsof = previous })
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WEBMUX_TEST_OBSERVED_PID", strconv.Itoa(os.Getpid()))
	write := func(command, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, command), []byte("#!/bin/sh\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("ps", `printf '%s %s\n' "$$" "$WEBMUX_TEST_OBSERVED_PID" 900001 "$WEBMUX_TEST_OBSERVED_PID"`)
	write("lsof", `[ "$3" = "$WEBMUX_TEST_OBSERVED_PID,900001" ] || exit 1
printf 'n/owned/rollout.jsonl\n'
`)
	files := processTreeOpenFiles(os.Getpid(), func(string) bool { return true })
	if !reflect.DeepEqual(files, []string{"/owned/rollout.jsonl"}) {
		t.Fatalf("observer failed to list the retained owner and real descendant: %v", files)
	}

	t.Run("process limit", func(t *testing.T) {
		write("ps", `i=900000
while [ "$i" -lt 900031 ]; do
  printf '%s %s\n' "$i" "$WEBMUX_TEST_OBSERVED_PID"
  i=$((i+1))
done
if [ "$WEBMUX_TEST_EXTRA_DESCENDANT" = 1 ]; then
  printf '900031 900030\n'
fi
`)
		write("lsof", `printf 'n/owned/rollout.jsonl\n'`)
		t.Setenv("WEBMUX_TEST_EXTRA_DESCENDANT", "0")
		if files := processTreeOpenFiles(os.Getpid(), func(string) bool { return true }); len(files) != 1 {
			t.Fatalf("observer did not inspect a complete process tree at its limit: %v", files)
		}
		t.Setenv("WEBMUX_TEST_EXTRA_DESCENDANT", "1")
		if files := processTreeOpenFiles(os.Getpid(), func(string) bool { return true }); len(files) != 0 {
			t.Fatalf("observer accepted files from an incomplete process tree: %v", files)
		}
	})
}

func TestCodexIdentityComesFromTheOwningProcessAndMatchingProject(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows Codex ownership is covered by native helper-process tests")
	}
	if runtime.GOOS != "linux" {
		if _, err := exec.LookPath("lsof"); err != nil {
			t.Skip("lsof unavailable")
		}
	}
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions", "test")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	open := func(name, id string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"id": id, "cwd": cwd}})
		if _, err := f.Write(append(data, '\n')); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	uuid := "12345678-1234-4123-a123-123456789abc"
	_ = open("rollout-owned.jsonl", uuid)
	var trace processObservation
	if id, _ := codexSessionForProcessTraced(os.Getpid(), cwd, &trace); id != uuid {
		t.Fatalf("did not identify open native state: %s (%s)", id, trace)
	}
	t.Logf("owned observation: %s", trace)
	_ = open("rollout-ambiguous.jsonl", "12345678-1234-4123-a123-123456789abd")
	trace = processObservation{}
	if id, _ := codexSessionForProcessTraced(os.Getpid(), cwd, &trace); id != "" {
		t.Fatalf("guessed between two native conversations (%s)", trace)
	}
	t.Logf("ambiguous observation: %s", trace)
}

// The macOS observer path runs lsof; qualify it on Linux hosts that have lsof
// and retain its per-phase evidence for the owned and ambiguous observations.
func TestCodexIdentityThroughLsofObserver(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("native platforms already use lsof in TestCodexIdentityComesFromTheOwningProcessAndMatchingProject")
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("lsof unavailable")
	}
	previous := observeOpenFilesWithLsof
	observeOpenFilesWithLsof = true
	t.Cleanup(func() { observeOpenFilesWithLsof = previous })
	TestCodexIdentityComesFromTheOwningProcessAndMatchingProject(t)
}

func TestProcessObservationNamesRefusalPhase(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("tests the Unix observers")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	write := func(command, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, command), []byte("#!/bin/sh\n"+body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	keep := func(string) bool { return true }
	previous := observeOpenFilesWithLsof
	t.Cleanup(func() { observeOpenFilesWithLsof = previous })
	observeOpenFilesWithLsof = true

	write("ps", "exit 3\n")
	var trace processObservation
	if files := processTreeOpenFilesTraced(os.Getpid(), keep, func(int, string) {}, &trace); files != nil || trace.Refusal != "partial-inventory" || trace.InventoryError == "" {
		t.Fatalf("partial inventory not refused with evidence: %v %s", files, trace)
	}

	write("ps", `i=900000
while [ "$i" -lt 900040 ]; do printf '%s %s\n' "$i" "$PPID_OBSERVED"; i=$((i+1)); done
`)
	t.Setenv("PPID_OBSERVED", strconv.Itoa(os.Getpid()))
	trace = processObservation{}
	if files := processTreeOpenFilesTraced(os.Getpid(), keep, nil, &trace); files != nil || trace.Refusal != "process-limit" || trace.Processes != 41 {
		t.Fatalf("process limit not named: %v %s", files, trace)
	}

	write("ps", "printf ''\n")
	write("lsof", "printf 'p1\\nn/a.jsonl\\nn/b.txt\\n'; exit 1\n")
	trace = processObservation{}
	files := processTreeOpenFilesTraced(os.Getpid(), func(f string) bool { return strings.HasSuffix(f, ".jsonl") }, nil, &trace)
	if !reflect.DeepEqual(files, []string{"/a.jsonl"}) || trace.Method != "lsof" || trace.Processes != 1 || trace.Kept != 1 || trace.FilesError == "" || trace.FilesBytes == 0 || trace.Refusal != "" {
		t.Fatalf("lsof phase evidence missing: %v %s", files, trace)
	}
	if text := trace.String(); !strings.Contains(text, "method=lsof") || !strings.Contains(text, "kept=1") {
		t.Fatalf("trace text omits phase evidence: %s", text)
	}

	write("lsof", "exec sleep 5\n")
	trace = processObservation{}
	if files := processTreeOpenFilesTraced(os.Getpid(), keep, nil, &trace); files != nil || trace.Refusal != "deadline" || trace.Files < time.Second {
		t.Fatalf("lsof deadline not attributed: %v %s", files, trace)
	}

	if text := boundedObservationError(errors.New(strings.Repeat("x", 500))); len(text) != 160 {
		t.Fatalf("observation error not bounded: %d", len(text))
	}
}

func TestNativeOpenCodeSessionAllocation(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_NATIVE_CLI") != "1" {
		t.Skip("set WEBMUX_QUALIFY_NATIVE_CLI=1 for the installed OpenCode qualification")
	}
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	version, err := cliOutput(binary, "--version")
	if err != nil {
		t.Fatal(err)
	}
	versionNumber := strings.TrimPrefix(version, "opencode v")
	if strings.HasPrefix(versionNumber, "2.") {
		if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
			t.Skip("OpenCode V2 private session recovery requires Linux or macOS")
		}
		if version != openCodeV2Version {
			t.Fatalf("exact OpenCode V2 recovery qualification requires %s, found %s", openCodeV2Version, version)
		}
	}
	home, cwd := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	environment := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "OPENCODE_DISABLE_MODELS_FETCH=true"}
	for _, variable := range []string{"XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
		value := filepath.Join(home, variable)
		t.Setenv(variable, value)
		environment = append(environment, variable+"="+value)
	}
	for _, variable := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT", "OPENCODE_PERMISSION", "OPENCODE_DB"} {
		t.Setenv(variable, "")
		if err := os.Unsetenv(variable); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("OPENCODE_DISABLE_MODELS_FETCH", "true")
	if version == openCodeV2Version {
		qualifyNativeOpenCodeV2Session(t, binary, version, cwd, environment)
		return
	}

	t.Chdir(cwd)
	id, err := createOpenCodeSession(binary, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateOpenCodeState(binary, id, cwd); err != nil {
		t.Fatal(err)
	}
	output, err := cliOutput(binary, "export", id)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Info struct {
			ID        string `json:"id"`
			Directory string `json:"directory"`
		} `json:"info"`
	}
	if json.Unmarshal([]byte(output), &state) != nil || state.Info.ID != id || !sameDirectory(state.Info.Directory, cwd) {
		t.Fatalf("native session was not persisted under the correct project: %s", id)
	}
	t.Logf("native OpenCode session allocation and export passed: %s", id)
}

func qualifyNativeOpenCodeV2Session(t *testing.T, binary, version, cwd string, environment []string) {
	t.Helper()
	observer, _, err := newOpenCodeObserver(binary, version, cwd, nil, environment, false, nil)
	if err != nil || observer == nil {
		t.Fatalf("allocate native OpenCode V2 session: %v", err)
	}
	id := observer.session
	observer.close()

	configuration := captureNativeConfiguration("opencode")
	bindNativeExecutable(configuration, binary)
	activity := Activity{
		CLIVersion: version, NativeSessionID: id, Cwd: cwd, NativeEvidence: "native-api",
		Configuration: configuration, NativeStateFile: openCodeV2Store(configuration),
	}
	if err := validateOpenCodeV2State(t.Context(), activity); err != nil {
		t.Fatalf("validate original OpenCode V2 session: %v", err)
	}
	reopened, argv, err := newOpenCodeObserver(binary, version, cwd, []string{"--session", id}, environment, false, nil)
	if err != nil || reopened == nil {
		t.Fatalf("reopen native OpenCode V2 session: %v", err)
	}
	defer reopened.close()
	status, err := reopened.read(t.Context())
	if err != nil || status.Session != id || status.Phase != "idle" ||
		!sameDirectory(status.Directory, cwd) || SelectedNativeID("opencode", argv) != id {
		t.Fatalf("reopened OpenCode V2 session did not match the original idle conversation: %+v, %v", status, err)
	}
}
