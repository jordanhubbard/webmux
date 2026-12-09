package coordinationclient

import (
	"reflect"
	"runtime"
	"testing"
)

func TestCodexEnvironmentCannotRetainWindowsAuthorityAliases(t *testing.T) {
	aliases := []string{"webmux_COORDINATION_FILE=fixture", "codex_thread_id=fixture", "codex_session_id=fixture", "tmux=fixture", "tmux_pane=fixture"}
	input := append(append([]string(nil), aliases...), "WEBMUX_FUTURE_AUTHORITY=fixture", "OWNER_SETTING=kept", "TMUX=source", "TMUX_PANE=source", "WEBMUX_BROWSER_CONTROL=1")
	want := []string{"OWNER_SETTING=kept"}
	if runtime.GOOS != "windows" {
		want = append(append([]string(nil), aliases...), want...)
	}
	want = append(want, "WEBMUX_BROWSER_UNBOUND=1")
	if got := CodexProcessEnvironment(input); !reflect.DeepEqual(got, want) {
		t.Fatal("platform environment aliases retained authority or changed owner settings")
	}
}
