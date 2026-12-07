//go:build darwin || linux

package recovery

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCodexCLIFallbackDoesNotPassPaneAuthorityAcrossExec(t *testing.T) {
	for _, tracked := range []bool{false, true} {
		t.Run(fmt.Sprint("tracked-", tracked), func(t *testing.T) {
			hostFixture(t)
			if !tracked {
				t.Setenv("WEBMUX_RECOVERY_INSTANCE", "")
			}
			root := t.TempDir()
			binary, output := filepath.Join(root, "codex"), filepath.Join(root, "args.txt")
			t.Setenv("WEBMUX_COORDINATION_FILE", filepath.Join(root, "missing.json"))
			t.Setenv("WEBMUX_RECOVERY_NATIVE_PARENT", "")
			t.Setenv("WEBMUX_FUTURE_SESSION_CONTEXT", "fixture-bootstrap")
			t.Setenv("CODEX_THREAD_ID", "fixture-thread")
			t.Setenv("CODEX_SESSION_ID", "fixture-session")
			t.Setenv("TMUX", "source-pane-context")
			t.Setenv("TMUX_PANE", "%123")
			t.Setenv("CODEX_HOME", root)
			t.Setenv("GO_SHARED_CODEX_ARGS", output)
			t.Setenv("OWNER_SETTING", "fixture-owner-setting")
			t.Setenv("OPENAI_API_KEY", "fixture-owner-provider")
			// Test the real exec boundary, including the untracked fast path.
			script := `#!/bin/sh
case "$1" in
 --version) echo 'codex-cli 0.174.0'; exit 0 ;;
 --help) echo 'fixture help'; exit 0 ;;
esac
[ "$WEBMUX_BROWSER_CONTROL" = 0 ] || exit 35
unset WEBMUX_BROWSER_CONTROL
if /usr/bin/env | /usr/bin/grep -E -q '^(WEBMUX_|CODEX_THREAD_ID=|CODEX_SESSION_ID=|TMUX=|TMUX_PANE=)'; then exit 31; fi
[ "$OWNER_SETTING" = fixture-owner-setting ] || exit 32
[ "$OPENAI_API_KEY" = fixture-owner-provider ] || exit 33
[ -n "$CODEX_HOME" ] && [ -n "$PATH" ] || exit 34
printf '%s\n' "$@" > "$GO_SHARED_CODEX_ARGS"
`
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			args := []string{"--model", "fixture-model", "--sandbox", "read-only", "--ask-for-approval", "never", "fixture prompt"}
			if err := runCLI("codex", args, binary); err != nil {
				t.Fatal("Codex exec retained pane authority or lost owner configuration", err)
			}
			raw, err := os.ReadFile(output)
			if err != nil || !reflect.DeepEqual(strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"), args) {
				t.Fatal("owner CLI arguments changed", err)
			}
		})
	}
}
