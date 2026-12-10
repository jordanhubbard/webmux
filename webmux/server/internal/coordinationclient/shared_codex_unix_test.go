//go:build darwin || linux

package coordinationclient

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestColdSharedCodexLaunchPreservesDaemonAndSignInPolicy(t *testing.T) {
	root := t.TempDir()
	cli := filepath.Join(root, "codex")
	script := `#!/bin/sh
case "$1 $2" in
  'features list')
    printf 'daemon_auto_start stable %s\n' "$FIXTURE_AUTO_START"
    printf 'gcp_setup_wizard stable %s\n' "$FIXTURE_WIZARDS"
    printf 'gateway_setup_wizard stable %s\n' "$FIXTURE_WIZARDS"
    ;;
  'login status') exit "$FIXTURE_LOGIN"
    ;;
  *) exit 9
    ;;
esac
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, daemon, wizards, login string
		want                         bool
	}{
		{"explicit opt out", "false", "false", "0", false},
		{"sign in needed", "true", "true", "1", false},
		{"signed in", "true", "true", "0", true},
		{"setup disabled", "true", "false", "1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FIXTURE_AUTO_START", tc.daemon)
			t.Setenv("FIXTURE_WIZARDS", tc.wizards)
			t.Setenv("FIXTURE_LOGIN", tc.login)
			if got := codexAutomaticDaemonEnabled(t.Context(), cli, root); got != tc.want {
				t.Fatalf("automatic daemon startup = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestSharedCodexDaemonDoesNotInheritPaneBootstrap(t *testing.T) {
	t.Setenv("GO_WANT_SHARED_DAEMON_ENV_CHILD", "1")
	t.Setenv("WEBMUX_COORDINATION_FILE", "/private/fixture/access.json")
	t.Setenv("WEBMUX_RECOVERY_KEY", "fixture-recovery-secret")
	t.Setenv("WEBMUX_WORKER_BINDING_FILE", "/private/fixture/signing.json")
	t.Setenv("WEBMUX_FUTURE_SESSION_CONTEXT", "fixture-future-grant")
	t.Setenv("CODEX_THREAD_ID", "fixture-thread")
	t.Setenv("CODEX_SESSION_ID", "fixture-session")
	t.Setenv("OPENAI_API_KEY", "fixture-owner-provider-key")
	t.Setenv("OWNER_SETTING", "owner-selected-value")
	directory := t.TempDir()
	t.Setenv("CODEX_HOME", directory)
	cmd := sharedCodexDaemonCommand(context.Background(), os.Args[0], directory)
	if !reflect.DeepEqual(cmd.Args[1:], []string{"app-server", "daemon", "start"}) {
		t.Fatal("native lifecycle arguments changed")
	}
	// Keep the production command's environment across an actual subprocess
	// boundary, using only the test binary's bounded diagnostic entrypoint.
	cmd.Args = []string{os.Args[0], "-test.run=^TestSharedCodexDaemonEnvironmentChild$"}
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "clean" {
		t.Fatalf("shared daemon inherited pane context: %v %s", err, out)
	}
}

func TestSharedCodexDaemonEnvironmentDoesNotFallBackToInheritance(t *testing.T) {
	input := []string{"WEBMUX_FUTURE_GRANT=value", "CODEX_THREAD_ID=fixture"}
	filtered := CodexProcessEnvironment(input)
	if filtered == nil || len(filtered) != 1 || filtered[0] != "WEBMUX_BROWSER_UNBOUND=1" || len(input) != 2 {
		t.Fatal("sanitized environment retained more than the browser refusal or mutated caller input")
	}
}

func TestSharedCodexDaemonEnvironmentChild(t *testing.T) {
	if os.Getenv("GO_WANT_SHARED_DAEMON_ENV_CHILD") != "1" {
		t.Skip("subprocess diagnostic only")
	}
	if os.Getenv("WEBMUX_BROWSER_UNBOUND") != "1" {
		os.Exit(33)
	}
	for _, entry := range os.Environ() {
		if entry == "WEBMUX_BROWSER_UNBOUND=1" {
			continue
		}
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "WEBMUX_") || name == "CODEX_THREAD_ID" || name == "CODEX_SESSION_ID" || name == "TMUX" || name == "TMUX_PANE" {
			fmt.Print("unexpected pane-context variable name: " + name)
			os.Exit(31)
		}
	}
	if os.Getenv("GO_SHARED_DAEMON_NATIVE_PROBE") != "1" {
		cwd, err := os.Getwd()
		if err != nil || cwd != os.Getenv("CODEX_HOME") || os.Getenv("OPENAI_API_KEY") != "fixture-owner-provider-key" || os.Getenv("OWNER_SETTING") != "owner-selected-value" || os.Getenv("PATH") == "" {
			os.Exit(32)
		}
	}
	fmt.Print("clean")
	os.Exit(0)
}

func TestSharedCodexLaunchOptionsPreserveOriginalNativeIntent(t *testing.T) {
	id := "11111111-1111-4111-8111-111111111111"
	for _, tc := range []struct {
		args    []string
		allowed bool
	}{
		{nil, true}, {[]string{"owner prompt"}, true}, {[]string{"--no-alt-screen", "resume", id, "original prompt"}, true},
		{[]string{"--", "-literal prompt"}, true},
		{[]string{"-m", "gpt-6.1-sol"}, true},
		{[]string{"--model", "gpt-6.1-sol", "owner prompt"}, true},
		{[]string{"--model=gpt-6.1-sol", "resume", id}, true},
		{[]string{"resume", id, "--model", "gpt-6.1-sol"}, true},
		{[]string{"--model"}, false}, {[]string{"-m", ""}, false},
		{[]string{"--model="}, false}, {[]string{"--model", "--sandbox", "read-only"}, false},
		{[]string{"--model", "gpt-6.1-sol", "--profile", "owner"}, false},
		{[]string{"-mgpt-6.1-sol"}, false},
		{[]string{"--sandbox", "read-only", "-a", "never", "owner prompt"}, false},
		{[]string{"--dangerously-bypass-approvals-and-sandbox"}, false},
		{[]string{"resume", "--last"}, false}, {[]string{"resume"}, false},
		{[]string{"--remote=unix://owner"}, false}, {[]string{"--profile", "owner"}, false},
		{[]string{"-c", "mcp_servers.owner.enabled=false"}, false}, {[]string{"--image", "owner.png", "prompt"}, false},
		{[]string{"--cd", "/another"}, false}, {[]string{"--ask-for-approval"}, false}, {[]string{"one", "two"}, false},
	} {
		original := append([]string(nil), tc.args...)
		if ok := sharedCodexSupported(tc.args); ok != tc.allowed {
			t.Fatal("owner launch reinterpreted", tc.args, ok)
		}
		if !reflect.DeepEqual(original, tc.args) {
			t.Fatal("argv mutated")
		}
	}
}
