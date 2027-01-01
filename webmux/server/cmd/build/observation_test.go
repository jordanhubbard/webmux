package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A copy of this test executable serves as Git on every supported platform.
// The timeout fixture has no descendants, so CommandContext can reap it directly.
func TestMain(m *testing.M) {
	if directory := os.Getenv("WEBMUX_BUILD_GIT_FIXTURE"); directory != "" {
		os.Exit(runGitObservationFixture(directory))
	}
	os.Exit(m.Run())
}

func runGitObservationFixture(directory string) int {
	if len(os.Args) < 7 {
		return 2
	}
	operation := os.Args[6]
	counter := filepath.Join(directory, operation)
	data, _ := os.ReadFile(counter)
	count, _ := strconv.Atoi(string(data))
	count++
	if err := os.WriteFile(counter, []byte(strconv.Itoa(count)), 0600); err != nil {
		return 2
	}
	mode := os.Getenv("WEBMUX_BUILD_GIT_MODE")
	switch operation {
	case "ls-files":
		if mode == "tracking-timeout" {
			time.Sleep(time.Minute)
		}
		if mode == "archive" {
			return 128
		}
		if mode == "untracked" {
			return 1
		}
		fmt.Println("go.mod")
	case "rev-parse":
		if mode == "head-error" {
			return 2
		}
		revision := "a"
		if mode == "head-change" && count > 1 {
			revision = "b"
		}
		fmt.Println(strings.Repeat(revision, 40))
	case "status":
		if mode == "timeout" || mode == "timeout-once" && count == 1 {
			time.Sleep(time.Minute)
		}
		if mode == "status-error" {
			return 2
		}
		if mode == "dirty-change" && count > 1 {
			fmt.Println(" M go.mod")
		}
		if mode == "version-change" && count == 1 {
			if err := os.WriteFile(filepath.Join(os.Args[5], "..", "package.json"), []byte(`{"version":"1.4.3"}`), 0600); err != nil {
				return 2
			}
		}
	default:
		return 2
	}
	return 0
}

func installGitObservationFixture(t *testing.T, mode string) string {
	t.Helper()
	directory := t.TempDir()
	binary := "git"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, binary), data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("WEBMUX_BUILD_GIT_FIXTURE", directory)
	t.Setenv("WEBMUX_BUILD_GIT_MODE", mode)
	// Successful race-instrumented fixture processes need no exit grace period.
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
	return directory
}

func sourceObservationFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	module := filepath.Join(root, "server")
	for _, directory := range []string{module, filepath.Join(module, "cmd"), filepath.Join(module, "internal"), filepath.Join(root, "web", "wasm"), filepath.Join(root, "defaults")} {
		if err := os.MkdirAll(directory, 0755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"package.json":             `{"version":"1.4.2"}`,
		"server/go.mod":            "module fixture\n",
		"server/go.sum":            "",
		"web/index.html":           "<html>fixture</html>",
		"web/wasm/ghostty-vt.wasm": "fixture",
	}
	for _, name := range []string{"app", "auth", "hosts", "clients", "keys", "layout"} {
		files["defaults/"+name+".yaml"] = "fixture\n"
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return module
}

func TestObserveSourceRetriesTimedOutGitStatus(t *testing.T) {
	directory := installGitObservationFixture(t, "timeout-once")
	observed, err := observeSource(sourceObservationFixture(t))
	if err != nil || observed.version != "1.4.2" || observed.revision != strings.Repeat("a", 40) || observed.modified != "false" {
		t.Fatalf("transient deadline lost source identity: %+v, %v", observed, err)
	}
	attempts, err := os.ReadFile(filepath.Join(directory, "status"))
	if err != nil || string(attempts) != "2" {
		t.Fatalf("status attempts=%q, err=%v", attempts, err)
	}
}

func TestObserveSourceRefusesExhaustedGitDeadline(t *testing.T) {
	for _, fixture := range []struct{ mode, operation string }{{"timeout", "status"}, {"tracking-timeout", "ls-files"}} {
		t.Run(fixture.operation, func(t *testing.T) {
			directory := installGitObservationFixture(t, fixture.mode)
			_, err := observeSource(sourceObservationFixture(t))
			if err == nil || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), fixture.operation) {
				t.Fatalf("exhausted source observation must identify deadline and operation: %v", err)
			}
			attempts, readErr := os.ReadFile(filepath.Join(directory, fixture.operation))
			if readErr != nil || string(attempts) != "2" {
				t.Fatalf("%s attempts=%q, err=%v", fixture.operation, attempts, readErr)
			}
		})
	}
}

func TestObserveSourceRefusesKnownTrackedGitFailure(t *testing.T) {
	for _, mode := range []string{"head-error", "status-error"} {
		t.Run(mode, func(t *testing.T) {
			directory := installGitObservationFixture(t, mode)
			if _, err := observeSource(sourceObservationFixture(t)); err == nil {
				t.Fatal("known tracked source silently lost Git metadata")
			}
			operation := "status"
			if mode == "head-error" {
				operation = "rev-parse"
			}
			attempts, err := os.ReadFile(filepath.Join(directory, operation))
			if err != nil || string(attempts) != "1" {
				t.Fatalf("non-timeout error was retried: attempts=%q, err=%v", attempts, err)
			}
		})
	}
}

func TestObserveSourcePreservesUntrackedAndUnavailableGitUnknowns(t *testing.T) {
	for _, mode := range []string{"archive", "untracked", "missing"} {
		t.Run(mode, func(t *testing.T) {
			installGitObservationFixture(t, mode)
			if mode == "missing" {
				t.Setenv("PATH", t.TempDir())
			}
			observed, err := observeSource(sourceObservationFixture(t))
			if err != nil || observed != (sourceObservation{version: "1.4.2"}) {
				t.Fatalf("unknown Git metadata changed: %+v, %v", observed, err)
			}
		})
	}
}

func TestBuildRefusesActualSourceMetadataChanges(t *testing.T) {
	for _, mode := range []string{"head-change", "dirty-change", "version-change"} {
		t.Run(mode, func(t *testing.T) {
			installGitObservationFixture(t, mode)
			module := sourceObservationFixture(t)
			t.Chdir(module)
			output := filepath.Join(t.TempDir(), "webmux")
			err := build(output, "../web", "../defaults", runtime.GOOS, runtime.GOARCH)
			if err == nil || err.Error() != "build metadata changed while staging source" {
				t.Fatalf("source mutation was not refused by the staging guard: %v", err)
			}
			if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("source mutation produced an executable: %v", err)
			}
		})
	}
}
