//go:build darwin || linux

package recovery

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestModernCodexWithoutBindingDoesNotForceEmbeddedMode(t *testing.T) {
	hostFixture(t)
	root := t.TempDir()
	binary := filepath.Join(root, "codex")
	output := filepath.Join(root, "args.txt")
	t.Setenv("WEBMUX_COORDINATION_FILE", filepath.Join(root, "missing.json"))
	t.Setenv("WEBMUX_RECOVERY_NATIVE_PARENT", "")
	t.Setenv("GO_SHARED_CODEX_ARGS", output)
	t.Setenv("CODEX_HOME", root)
	script := `#!/bin/sh
case "$1" in
 --version) echo 'codex-cli 0.174.0'; exit 0 ;;
 --help) echo 'plain fixture help'; exit 0 ;;
esac
printf '%s\n' "$@" > "$GO_SHARED_CODEX_ARGS"
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	original := []string{"--sandbox", "read-only", "-a", "never", "owner prompt"}
	if err := runCLI("codex", original, binary); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(output)
	if err != nil || !reflect.DeepEqual(strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n"), original) {
		t.Fatal("wrapper injected embedded flags", string(raw), err)
	}
}

func TestWorkerBindingPreparationDoesNotAdvertiseAvailability(t *testing.T) {
	hostFixture(t)
	event := sourceEvent(t)
	event.Version = "codex-cli 0.174.0"
	source, err := prepareCLIWorkSource(event)
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	if source.availableForBinding() != nil {
		t.Fatal("preparation unavailable")
	}
	if _, err = readCLIWorkSource(t.Context(), testHostSession, testHostKey, &source.info); err == nil {
		t.Fatal("prepared transport advertised a running worker")
	}
	source.activate()
	if source.availableForBinding() != nil {
		t.Fatal("activation lost binding")
	}
	source.close()
	if source.availableForBinding() == nil {
		t.Fatal("closed wrapper retained binding")
	}
}
