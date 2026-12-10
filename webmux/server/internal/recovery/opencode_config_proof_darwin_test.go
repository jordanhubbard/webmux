package recovery

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestOpenCodeManagedPreferencesBindStartupPolicy(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	dir := t.TempDir()
	path := filepath.Join(dir, "ai.opencode.managed.plist")
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proof := func() string {
		t.Helper()
		digest := sha256.New()
		inputs := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest)}
		if err := inputs.addManagedPreferences(path); err != nil {
			t.Fatal(err)
		}
		return string(digest.Sum(nil))
	}
	t.Setenv("WEBMUX_FIXTURE_MANAGED_POLICY", "{file:policy-target}")
	absent := proof()
	write("policy-target", "fixture.original")
	write(filepath.Base(path), `<?xml version="1.0"?>
<plist version="1.0"><dict>
  <key>PayloadDisplayName</key><string>{file:metadata-only}</string>
  <key>policies</key><array><dict>
    <key>action</key><string>plugin.use</string>
    <key>effect</key><string>deny</string>
    <key>resource</key><string>{env:WEBMUX_FIXTURE_MANAGED_POLICY}</string>
  </dict></array>
</dict></plist>`)
	if output, err := exec.Command("/usr/bin/plutil", "-convert", "binary1", path).CombinedOutput(); err != nil {
		t.Fatalf("create binary managed preferences fixture: %v: %s", err, output)
	}
	original := proof()
	if original == absent {
		t.Fatal("adding managed preferences did not change startup proof")
	}
	write("metadata-only", "MDM display metadata is stripped by OpenCode")
	if proof() != original {
		t.Fatal("an unused display metadata reference changed startup proof")
	}
	write("policy-target", "fixture.replaced")
	if proof() == original {
		t.Fatal("a change to the file selected by managed policy retained startup proof")
	}
	write("plutil", "#!/bin/sh\nexit 99\n")
	if err := os.Chmod(filepath.Join(dir, "plutil"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	for _, contents := range []string{"", "profile present"} {
		write(filepath.Base(path), contents)
		digest := sha256.New()
		inputs := &openCodeInputProof{digest: digest, encoder: json.NewEncoder(digest)}
		if err := inputs.addManagedPreferences(path); !errors.Is(err, ErrOpenCodeNotDispatched) {
			t.Fatalf("shadowed plutil for profile %q: %v", contents, err)
		}
	}
}
