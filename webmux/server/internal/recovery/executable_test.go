package recovery

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestNativeExecutableBindingRoundTripAndRefusals(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "codex")
	if err := os.WriteFile(binary, []byte("owned native entrypoint"), 0700); err != nil {
		t.Fatal(err)
	}
	c := captureNativeConfiguration("codex")
	bindNativeExecutable(c, binary)
	if c.Version != 2 || c.Executable == nil || c.ManualReason != "" || c.Validate("codex") != nil {
		t.Fatalf("original executable not captured: %+v", c)
	}
	for _, format := range []string{"json", "yaml"} {
		var data []byte
		var err error
		var roundTrip NativeConfiguration
		if format == "json" {
			data, err = json.Marshal(c)
			if err == nil {
				err = json.Unmarshal(data, &roundTrip)
			}
		} else {
			data, err = yaml.Marshal(c)
			if err == nil {
				err = yaml.Unmarshal(data, &roundTrip)
			}
		}
		if err != nil || !reflect.DeepEqual(c, &roundTrip) || roundTrip.Validate("codex") != nil {
			t.Fatalf("lost executable through %s: %v %+v", format, err, roundTrip)
		}
	}
	clone := c.Clone()
	originalBinding := *c.Executable
	originalInfo, originalErr := os.Stat(binary)
	boundInfo, boundErr := os.Stat(originalBinding.Path)
	if originalErr != nil || boundErr != nil || !os.SameFile(originalInfo, boundInfo) {
		t.Fatal("bound a different original file", originalErr, boundErr)
	}
	clone.Executable.Path = filepath.Join(dir, "other")
	if *c.Executable != originalBinding {
		t.Fatal("shared mutable executable binding")
	}
	for _, mutate := range []func(*NativeConfiguration){
		func(v *NativeConfiguration) { v.Version = 1 },
		func(v *NativeConfiguration) { v.Executable = nil },
		func(v *NativeConfiguration) { v.Executable.Path = "relative" },
		func(v *NativeConfiguration) { v.Executable.Path += "\n" },
		func(v *NativeConfiguration) { v.Executable.SHA256 = strings.Repeat("g", 64) },
		func(v *NativeConfiguration) { v.Executable.SHA256 = strings.Repeat("A", 64) },
	} {
		invalid := c.Clone()
		mutate(invalid)
		if invalid.Validate("codex") == nil {
			t.Fatal("accepted malformed executable identity", invalid)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readNativeExecutable(cancelled, binary); err == nil {
		t.Fatal("ignored cancellation")
	}
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", dir)
	if err := os.WriteFile(binary, []byte("replaced native entrypoint"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := configuredNativeCLI(context.Background(), "codex", c); err == nil {
		t.Fatal("silently accepted a replaced original executable")
	}
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if _, err := configuredNativeCLI(context.Background(), "codex", c); err == nil {
		t.Fatal("silently accepted a missing original executable")
	}
	missing := captureNativeConfiguration("codex")
	bindNativeExecutable(missing, binary)
	if missing.ManualReason == "" {
		t.Fatal("unverifiable launch did not record manual disposition")
	}
}

func TestNativeExecutableSurvivesAliasAndPathDrift(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixture; native Windows execution remains required")
	}
	a, _ := taskJournalFixture(t, taskBoundary("task_started", "owned-task"))
	originalDir, otherDir := t.TempDir(), t.TempDir()
	marker := filepath.Join(t.TempDir(), "execution")
	original := filepath.Join(originalDir, "original-codex")
	other := filepath.Join(otherDir, "codex")
	quoted := "'" + strings.ReplaceAll(marker, "'", "'\"'\"'") + "'"
	for path, value := range map[string]string{original: "original", other: "other"} {
		script := "#!/bin/sh\ncase \"$1\" in --version|resume) printf '%s\\n' 'codex SESSION_ID PROMPT';; *) printf '%s' '" + value + "' > " + quoted + ";; esac\n"
		if err := os.WriteFile(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(originalDir, "codex")
	if err := os.Symlink(original, alias); err != nil {
		t.Fatal(err)
	}
	c := captureNativeConfiguration("codex")
	bindNativeExecutable(c, alias)
	a.Configuration = c
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", otherDir)
	selected, err := configuredNativeCLI(context.Background(), "codex", c)
	expectedOriginal, resolveErr := filepath.EvalSymlinks(original)
	if err != nil || resolveErr != nil || selected != expectedOriginal {
		t.Fatalf("PATH/alias drift changed selected executable: %q %v", selected, err)
	}
	if _, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a}); err != nil {
		t.Fatal("original executable no longer passes native preflight", err)
	}
	t.Setenv("WEBMUX_RECOVERY_INSTANCE", "")
	if err := RunConfiguredCLI([]string{"codex", "owned-canary"}, "codex", c); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "original" {
		t.Fatalf("execution used replacement PATH/alias: %q %v", data, err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original, []byte("#!/bin/sh\nprintf replaced > "+quoted+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a}); err == nil {
		t.Fatal("preflight allowed changed executable")
	}
	if err := RunConfiguredCLI([]string{"codex", "owned-canary"}, "codex", c); err == nil {
		t.Fatal("execution did not recheck executable after preflight")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("replacement executable performed an effect", err)
	}
	legacy := c.Clone()
	legacy.Version, legacy.Executable = 1, nil
	selected, err = configuredNativeCLI(context.Background(), "codex", legacy)
	if err != nil || selected != other {
		t.Fatal("changed legacy PATH semantics", selected, err)
	}
}
