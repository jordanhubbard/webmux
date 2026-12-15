//go:build unix

package recovery

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func nativePickerFixture(t *testing.T) Activity {
	t.Helper()
	dir := t.TempDir()
	binary := filepath.Join(dir, "codex")
	script := "#!/bin/sh\ncase \"$*\" in\n --version) printf 'codex-cli 0.174.0\\n';;\n 'resume --help') printf 'Usage: codex resume [OPTIONS] [SESSION_ID] [PROMPT] --ask-for-approval\\n';;\n *) exit 42;;\nesac\n"
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", dir)
	return Activity{CLI: "codex", Cwd: t.TempDir(), Argv: []string{"codex", "--sandbox", "danger-full-access", "--ask-for-approval", "never"}}
}

func TestNativePickerOpensProviderSelectionWithoutGuessingConversation(t *testing.T) {
	a := nativePickerFixture(t)
	args, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a, Picker: true})
	if err != nil || !reflect.DeepEqual(args, []string{"codex", "resume", "--ask-for-approval", "never"}) {
		t.Fatal(args, err)
	}
	state := HostState{CLI: &Event{Kind: "cli", CLI: a.CLI, Cwd: a.Cwd, Argv: a.Argv}}
	prepared, err := preflightAction(state, RecoveryAction{Kind: NativePickerAction, Confirm: true})
	if err != nil || prepared.Kind != "native" || !reflect.DeepEqual(prepared.Argv, args) {
		t.Fatal(prepared, err)
	}
	// Merely opening the selector must not need a guessed rollout file or create
	// a provider process/model turn: the fixture accepts metadata calls only.
	for _, bad := range []NativeResume{{Activity: a, Picker: true, Context: "previous output"}, {Activity: a, Picker: true, Task: &TaskCheckpoint{}}, {Activity: Activity{CLI: "claude", Cwd: a.Cwd}, Picker: true}} {
		if _, err := prepareNativeResumeContext(context.Background(), bad); err == nil {
			t.Fatal("unsupported picker authority", bad)
		}
	}
	for _, bad := range []RecoveryAction{{Kind: NativePickerAction}, {Kind: NativePickerAction, Confirm: true, Context: "unapproved output"}, {Kind: NativePickerAction, Confirm: true, NativeSessionID: "12345678-1234-4234-a234-123456789abc"}} {
		if _, err := preflightAction(state, bad); err == nil {
			t.Fatal("picker accepted invalid authority", bad)
		}
	}
}

func TestExplicitNativeSelectionCannotBeIgnoredOrCrossProjects(t *testing.T) {
	a := nativePickerFixture(t)
	const id = "12345678-1234-4234-a234-123456789abc"
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	dir := filepath.Join(home, "sessions", "fixture")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-"+id+".jsonl")
	data := []byte(`{"type":"session_meta","payload":{"id":"` + id + `","cwd":"` + filepath.ToSlash(a.Cwd) + `"}}` + "\n")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	state := HostState{CLI: &Event{Kind: "cli", CLI: a.CLI, Cwd: a.Cwd, Argv: a.Argv}}
	action := RecoveryAction{Kind: NativeSelectAction, Confirm: true, NativeSessionID: id}
	prepared, err := preflightAction(state, action)
	if err != nil || !reflect.DeepEqual(prepared.Argv, []string{"codex", "resume", id, "--ask-for-approval", "never"}) {
		t.Fatal(prepared, err)
	}
	action.Kind = "native"
	if _, err := preflightAction(state, action); err == nil {
		t.Fatal("unversioned worker could ignore explicit conversation")
	}
	action.Kind = NativeSelectAction
	action.Confirm = false
	if _, err := preflightAction(state, action); err == nil {
		t.Fatal("selection without owner confirmation")
	}
	action.Confirm = true
	state.CLI.Cwd = t.TempDir()
	if _, err := preflightAction(state, action); err == nil {
		t.Fatal("selected a different project's conversation")
	}
	a.Platform, a.NativeSessionID, a.NativeStateFile = runtime.GOOS, id, path
	state.CLI = nil
	action = RecoveryAction{Kind: NativeCheckpointAction, Confirm: true, Checkpoint: &a}
	prepared, err = preflightAction(state, action)
	if err != nil || prepared.Cwd != a.Cwd ||
		!reflect.DeepEqual(prepared.Argv, []string{"codex", "resume", id, "--ask-for-approval", "never"}) {
		t.Fatal("named checkpoint did not prepare the original idle conversation", prepared, err)
	}
	for _, bad := range []RecoveryAction{
		{Kind: "native", Confirm: true, Checkpoint: &a},
		{Kind: NativeCheckpointAction, Confirm: true},
		{Kind: NativeCheckpointAction, Checkpoint: &a},
		{Kind: NativeCheckpointAction, Confirm: true, Checkpoint: &a, Context: "unexpected input"},
		{Kind: NativeCheckpointAction, Confirm: true, Checkpoint: &a, NativeSessionID: id},
	} {
		if _, err := preflightAction(state, bad); err == nil {
			t.Fatal("invalid named checkpoint authority was accepted", bad.Kind)
		}
	}
	a.Cwd = t.TempDir()
	if _, err := preflightAction(state, action); err == nil {
		t.Fatal("named checkpoint crossed the verified project boundary")
	}
}
