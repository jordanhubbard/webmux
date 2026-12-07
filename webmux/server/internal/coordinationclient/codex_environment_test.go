package coordinationclient

import (
	"reflect"
	"runtime"
	"testing"
)

func TestCodexEnvironmentCannotRetainWindowsAuthorityAliases(t *testing.T) {
	aliases := []string{"webmux_COORDINATION_FILE=fixture", "codex_thread_id=fixture", "codex_session_id=fixture"}
	input := append(append([]string(nil), aliases...), "WEBMUX_FUTURE_AUTHORITY=fixture", "OWNER_SETTING=kept")
	want := []string{"OWNER_SETTING=kept"}
	if runtime.GOOS != "windows" {
		want = append(append([]string(nil), aliases...), want...)
	}
	if got := CodexProcessEnvironment(input); !reflect.DeepEqual(got, want) {
		t.Fatal("platform environment aliases retained authority or changed owner settings")
	}
}
