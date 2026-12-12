//go:build darwin || linux

package recovery

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudeReviewDoesNotFallBackToUnverifiedStartup(t *testing.T) {
	observation, project := claudeObservationFixture(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	versionProbe := `#!/bin/sh
case "$1" in
	--version) echo '2.1.340 (Claude Code)' ;;
	--help) echo '--resume --settings' ;;
	*) exit 99 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(versionProbe), 0700); err != nil {
		t.Fatal(err)
	}
	args, err := prepareNativeResumeCurrent(NativeResume{Activity: Activity{
		CLI: "claude", NativeSessionID: observation.SessionID, Cwd: project, Argv: []string{"claude"},
	}})
	if len(args) != 0 || err == nil || !strings.Contains(err.Error(), "cannot verify idle recovery") {
		t.Fatalf("unverified Claude review returned %v, %v", args, err)
	}
}

func TestClaudeHookPrivateChannelBindsTokenProcessAndLifetime(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SAFE_MODE", "")
	observation, _ := claudeObservationFixture(t)
	o := newClaudeObserver("2.1.322 (Claude Code)", nil)
	if o == nil {
		t.Fatal("private observer unavailable")
	}
	defer o.close()
	o.start(os.Getpid())
	for _, file := range []string{o.endpoint, filepath.Dir(o.endpoint)} {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("observer endpoint is not private", file, err)
		}
	}
	// The additional settings must contain only the session hook, never a hook
	// enable override, permission rule or user configuration replacement.
	var settings map[string]json.RawMessage
	args := claudeLaunchArgs(nil, o, false)
	if json.Unmarshal([]byte(args[1]), &settings) != nil || len(settings) != 1 || settings["hooks"] == nil {
		t.Fatal("observer changed non-hook native settings", args[1])
	}
	data, _ := json.Marshal(observation)
	if err := ClaudeSessionHook([]string{o.endpoint, strings.Repeat("0", 32)}, strings.NewReader(string(data))); err != nil {
		t.Fatal(err)
	}
	select {
	case <-o.observations:
		t.Fatal("foreign token published")
	default:
	}
	if err := ClaudeSessionHook([]string{o.endpoint, o.token}, strings.NewReader(string(data))); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-o.observations:
		if got != observation {
			t.Fatal(got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("valid native observation was not delivered")
	}
	// Even a correct token cannot authorize a different process tree.
	child := exec.Command("sleep", "10")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	other := newClaudeObserver("2.1.322 (Claude Code)", nil)
	if other == nil {
		t.Fatal("second observer unavailable")
	}
	defer other.close()
	other.start(child.Process.Pid)
	_ = ClaudeSessionHook([]string{other.endpoint, other.token}, strings.NewReader(string(data)))
	select {
	case <-other.observations:
		t.Fatal("unrelated process tree published native identity")
	default:
	}
	o.close()
	if _, err := os.Stat(filepath.Dir(o.endpoint)); !os.IsNotExist(err) {
		t.Fatal("observer endpoint survived native process lifetime", err)
	}
	// A stopped observer is a harmless, silent no-op to the native hook.
	if err := ClaudeSessionHook([]string{o.endpoint, o.token}, strings.NewReader(string(data))); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeHookCleanupBeforeNativeProcessStarts(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SAFE_MODE", "")
	o := newClaudeObserver("2.1.322 (Claude Code)", nil)
	if o == nil {
		t.Fatal("observer unavailable")
	}
	o.close()
	if _, err := os.Stat(filepath.Dir(o.endpoint)); !os.IsNotExist(err) {
		t.Fatal("failed native startup leaked observer endpoint", err)
	}
}

func TestNestedCodingCLILeavesForegroundRecoveryIdentityUntouched(t *testing.T) {
	hostFixture(t)
	t.Setenv("WEBMUX_RECOVERY_INSTANCE", "foreground-instance")
	t.Setenv("WEBMUX_RECOVERY_NATIVE_PARENT", "foreground-instance")
	directory := t.TempDir()
	binary := filepath.Join(directory, "claude")
	argsFile := filepath.Join(directory, "args")
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", directory)
	t.Setenv("WEBMUX_NESTED_TEST_ARGS", argsFile)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$WEBMUX_NESTED_TEST_ARGS\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	foreground := Event{Kind: "cli", CLI: "claude", Instance: "foreground-instance", SessionID: "08bbfe0e-d31c-4cb6-9d18-546eea56a08c", NativeEvidence: "native-hook"}
	if err := RecordHostEvent(foreground); err != nil {
		t.Fatal(err)
	}
	if err := RunCLI("claude", []string{"--print", "nested synthetic task"}); err != nil {
		t.Fatal(err)
	}
	state := hostSnapshot(t)
	if state.CLI == nil || state.CLI.SessionID != foreground.SessionID || state.Complete != nil {
		t.Fatal("nested CLI replaced or completed the foreground conversation", state)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil || string(args) != "--print\nnested synthetic task\n" {
		t.Fatal("nested CLI launch was modified", string(args), err)
	}
}

func TestClaudeStopHookRequiresExplicitEmptyBackgroundRegistries(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SAFE_MODE", "")
	session, _ := claudeObservationFixture(t)
	observer := newClaudeObserver("2.1.341 (Claude Code)", nil)
	if observer == nil {
		t.Fatal("private observer unavailable")
	}
	defer observer.close()
	stops := make(chan claudeSessionObservation, 1)
	observer.recordTurn = func(stop claudeSessionObservation) bool {
		stops <- stop
		return true
	}
	observer.start(os.Getpid())
	send := func(fields map[string]any) {
		t.Helper()
		fields["session_id"] = session.SessionID
		fields["transcript_path"] = session.Transcript
		fields["cwd"] = session.Cwd
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := ClaudeSessionHook([]string{observer.endpoint, observer.token}, strings.NewReader(string(data))); err != nil {
			t.Fatal(err)
		}
	}
	send(map[string]any{"hook_event_name": "SessionStart", "source": "startup"})
	for _, tc := range []struct {
		name, tasks, crons string
		quiescent          bool
	}{
		{name: "explicit empty registries", tasks: "[]", crons: "[]", quiescent: true},
		{name: "missing registry", tasks: "[]"},
		{name: "null registry", tasks: "[]", crons: "null"},
		{name: "active background task", tasks: `[{"id":"private test task"}]`, crons: "[]"},
		{name: "scheduled cron", tasks: "[]", crons: `[{"id":"private test cron"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := map[string]any{"hook_event_name": "Stop", "prompt_id": "fixture-prompt", "quiescent": true}
			if tc.tasks != "" {
				fields["background_tasks"] = json.RawMessage(tc.tasks)
			}
			if tc.crons != "" {
				fields["session_crons"] = json.RawMessage(tc.crons)
			}
			send(fields)
			select {
			case got := <-stops:
				if got.Quiescent != tc.quiescent {
					t.Fatalf("Stop quiescence = %t, want %t", got.Quiescent, tc.quiescent)
				}
			case <-time.After(time.Second):
				t.Fatal("Stop observation missing")
			}
		})
	}
}
