//go:build linux || darwin

package recovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOfficialOpenCodeStartupProofMatchesPluginDiscovery ties the automatic
// recovery startup proof to the plugins that stock OpenCode actually loads
// (#1233). A project-local plugin that is added, or whose code is replaced at
// its already discovered path, must be refused by the proof before any native
// process starts. The unchanged profile must stay admissible. Each native run
// afterwards confirms that the official runtime would really have executed the
// changed code.
func TestOfficialOpenCodeStartupProofMatchesPluginDiscovery(t *testing.T) {
	owner, _ := officialOpenCodeOwner(t)
	binary := owner.Args[2]
	environment := append(owner.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	for _, entry := range environment {
		key, value, _ := strings.Cut(entry, "=")
		t.Setenv(key, value)
	}
	for _, key := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT", "OPENCODE_DB",
		"OPENCODE_DISABLE_PROJECT_CONFIG", "OPENCODE_CONFIG_PROJECT_DISABLE"} {
		if _, ok := os.LookupEnv(key); ok {
			t.Skipf("the plugin discovery fixture requires an unset %s", key)
		}
	}
	const key = "fixture-recovery-key"
	marker := filepath.Join(t.TempDir(), "plugin-effects")
	plugins := filepath.Join(owner.Dir, ".opencode", "plugins")
	if err := os.MkdirAll(plugins, 0o700); err != nil {
		t.Fatal(err)
	}
	// Equal-length labels let the replacement keep the original size.
	write := func(t *testing.T, name, label string) {
		t.Helper()
		source := "import { appendFileSync } from \"node:fs\";\n" +
			"appendFileSync(" + quoteJS(marker) + ", \"import:" + label + "\\n\");\n" +
			"export default {\n  id: " + quoteJS("webmux-fixture-"+strings.TrimSuffix(name, ".js")) + ",\n" +
			"  setup() {\n    appendFileSync(" + quoteJS(marker) + ", \"setup:" + label + "\\n\");\n  },\n};\n"
		if err := os.WriteFile(filepath.Join(plugins, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	effects := func(t *testing.T) string {
		t.Helper()
		raw, err := os.ReadFile(marker)
		if errors.Is(err, os.ErrNotExist) {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	// Run the official backend until its plugin inventory is loaded and
	// return the effects observed in that run only.
	native := func(t *testing.T) string {
		t.Helper()
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		observer, _, err := newOpenCodeObserver(binary, openCodeV2Version, owner.Dir, nil, environment, false, nil)
		if err != nil || observer == nil {
			t.Fatalf("start official OpenCode: %v", err)
		}
		defer observer.close()
		if _, _, err := observer.readProfileRoute(ctx, "/api/plugin"); err != nil {
			t.Fatalf("read the native plugin inventory: %v", err)
		}
		for !strings.Contains(effects(t), "setup:") {
			select {
			case <-ctx.Done():
				t.Fatalf("plugin setup did not run: %q", effects(t))
			case <-time.After(20 * time.Millisecond):
			}
		}
		observer.close()
		return effects(t)
	}
	configuration := captureNativeInvocationConfiguration("opencode", []string{"opencode"})
	bindNativeExecutable(configuration, binary)
	var recorded *NativeConfiguration
	original := func() *NativeConfiguration {
		t.Helper()
		proof, err := openCodePluginProof(owner.Dir, key, nil, &openCodeGitSystemSelection{observe: true})
		if err != nil {
			t.Fatalf("the original discovered plugin was not attested: %v", err)
		}
		recorded := configuration.Clone()
		store := openCodeV2Store(recorded)
		if store == "" {
			t.Fatal("the fixture did not select the default native store")
		}
		recorded.OpenCodePluginProof = bindOpenCodeStoreProof(key, proof, nil, currentOpenCodeStoreIdentity(store))
		if recorded.OpenCodePluginProof == "" {
			t.Fatal("the startup proof was not bound to the native store")
		}
		return recorded
	}
	write(t, "fixture.js", "original")
	if got := native(t); !strings.Contains(got, "setup:original") {
		t.Fatalf("stock OpenCode did not load the discovered fixture plugin: %q", got)
	}
	recorded = original()
	refused := func(t *testing.T, change string) {
		t.Helper()
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if _, err := verifyOpenCodeStartupProof(owner.Dir, key, recorded, nil, nil); !errors.Is(err, errOpenCodeStartupChanged) {
			t.Fatalf("%s was admitted for automatic recovery: %v", change, err)
		}
		if got := effects(t); got != "" {
			t.Fatalf("%s executed before the refusal: %q", change, got)
		}
	}

	t.Run("unchanged", func(t *testing.T) {
		if _, err := verifyOpenCodeStartupProof(owner.Dir, key, recorded, nil, nil); err != nil {
			t.Fatalf("the unchanged verified profile was refused: %v", err)
		}
	})
	t.Run("same-path replacement", func(t *testing.T) {
		path := filepath.Join(plugins, "fixture.js")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		write(t, "fixture.js", "replaced")
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		if after, err := os.Stat(path); err != nil || after.Size() != info.Size() {
			t.Fatalf("the replacement did not keep the original size: %v", err)
		}
		refused(t, "replaced plugin code at the discovered path")
		if got := native(t); !strings.Contains(got, "setup:replaced") || strings.Contains(got, "original") {
			t.Fatalf("stock OpenCode did not run the replaced plugin code: %q", got)
		}
		write(t, "fixture.js", "original")
		if _, err := verifyOpenCodeStartupProof(owner.Dir, key, recorded, nil, nil); err != nil {
			t.Fatalf("restoring the original plugin bytes did not restore admission: %v", err)
		}
	})
	t.Run("added plugin", func(t *testing.T) {
		write(t, "added.js", "addedpl")
		t.Cleanup(func() { _ = os.Remove(filepath.Join(plugins, "added.js")) })
		refused(t, "an added project plugin")
		if got := native(t); !strings.Contains(got, "setup:addedpl") {
			t.Fatalf("stock OpenCode did not run the added plugin: %q", got)
		}
	})
}

func quoteJS(value string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(value) + "\""
}
