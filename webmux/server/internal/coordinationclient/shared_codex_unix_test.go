//go:build darwin || linux

package coordinationclient

import (
	"reflect"
	"testing"
)

func TestSharedCodexLaunchOptionsPreserveOriginalNativeIntent(t *testing.T) {
	id := "11111111-1111-4111-8111-111111111111"
	for _, tc := range []struct {
		args    []string
		allowed bool
	}{
		{nil, true}, {[]string{"owner prompt"}, true}, {[]string{"--no-alt-screen", "resume", id, "original prompt"}, true},
		{[]string{"--", "-literal prompt"}, true},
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
