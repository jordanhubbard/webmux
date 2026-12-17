//go:build windows && webmux_native_foreign_process

package recovery

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func init() { codexStaleLinkHook = injectStaleToolhelpLink }

const (
	staleLinkEnv    = "WEBMUX_TEST_CODEX_STALE_LINK"
	staleReceiptEnv = "WEBMUX_TEST_CODEX_STALE_RECEIPT"
	staleLegacyEnv  = "WEBMUX_TEST_CODEX_STALE_LEGACY"
)

// injectStaleToolhelpLink runs only in a selected reduced-privilege worker. It
// adds one "parent:stale" Toolhelp entry, reproducing PID-reuse parent links.
func injectStaleToolhelpLink() {
	var parent, stale uint32
	if _, err := fmt.Sscanf(os.Getenv(staleLinkEnv), "%d:%d", &parent, &stale); err != nil {
		return
	}
	snapshot := codexProcessChildren
	codexProcessChildren = func() (map[uint32][]uint32, error) {
		children, err := snapshot()
		if err == nil {
			children[parent] = append([]uint32{stale}, children[parent]...)
		}
		return children, err
	}
	if os.Getenv(staleLegacyEnv) == "1" {
		// Counterexample: the scanner before #837 had no handle-free birth.
		codexSnapshotBirth = func(uint32) (uint64, bool) { return 0, false }
	}
	codexStaleParentExcluded = func(e *codexEarlierBirth) {
		if target := os.Getenv(staleReceiptEnv); target != "" {
			_ = os.WriteFile(target, []byte(fmt.Sprintf("%d", e.pid)), 0600)
		}
	}
}

// #837: Toolhelp can name the pinned root as the parent of an earlier-born
// process that denies even query rights (the native readable-owner recurrence
// refused at open-descendant-query with Win32 5). Only handle-free snapshot
// birth evidence may exclude it; without that evidence the scan still refuses.
func TestWindowsCodexUnreadableStaleToolhelpParentDoesNotPoisonOwnedJournal(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Fatal("permission fixture requires a disposable hosted runner")
	}
	credential := foreignFixtureCredential{
		User:     os.Getenv("WEBMUX_TEST_FOREIGN_USERNAME"),
		Password: os.Getenv("WEBMUX_TEST_FOREIGN_PASSWORD"),
	}
	if len(credential.User) != 15 || !strings.HasPrefix(credential.User, "wmq") || credential.Password == "" {
		t.Fatal("missing ephemeral fixture account")
	}
	assertFixtureDriverPrivilege(t)
	t.Setenv("WEBMUX_TEST_FOREIGN_QUERY_ONLY", "1")
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", root)
	id := "01a1c268-92c8-7393-bfc3-e387e33d52b9"
	file := codexFixture(t, root, project, id)
	decoy := codexFixture(t, root, project, "01a1c268-92c8-7393-bfc3-e387e33d52ba")
	// The unreadable foreign process is born before the owned tree below.
	fixture := startForeignFixture(t, credential, decoy)
	children, err := codexProcessChildren()
	if err != nil {
		t.Fatal(err)
	}
	user, err := windowsProcessUser(windows.CurrentProcess())
	if err != nil {
		t.Fatal(err)
	}
	var foreign []uint32
	for _, pid := range children[uint32(fixture.Process.Pid)] {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			foreign = append(foreign, pid)
			continue
		}
		owner, err := windowsProcessUser(h)
		windows.CloseHandle(h)
		if err != nil || owner != user {
			foreign = append(foreign, pid)
		}
	}
	if len(foreign) != 1 {
		t.Fatalf("expected one foreign fixture process, found %d", len(foreign))
	}
	owned, _ := codexHolderMode(t, "--codex-file-tree", file)
	pin, err := pinCodexProcess(owned.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	foreignBirth, ok := codexSnapshotBirth(foreign[0])
	pin.Close()
	if !ok || foreignBirth >= pin.identity.Created {
		t.Fatalf("foreign fixture is not earlier-born: snapshot=%t", ok)
	}
	t.Setenv(staleLinkEnv, fmt.Sprintf("%d:%d", owned.Process.Pid, foreign[0]))
	for _, legacy := range []bool{true, false} {
		t.Run(map[bool]string{true: "without-snapshot-birth-refuses", false: "snapshot-birth-excludes"}[legacy], func(t *testing.T) {
			legacyValue := ""
			if legacy {
				legacyValue = "1"
			}
			t.Setenv(staleLegacyEnv, legacyValue)
			receipts := t.TempDir()
			trace, receipt := filepath.Join(receipts, "phase.json"), filepath.Join(receipts, "stale.txt")
			t.Setenv("WEBMUX_TEST_CODEX_WORKER_TRACE", trace)
			t.Setenv(staleReceiptEnv, receipt)
			observe, closer := newCodexProcessObserver(owned.Process.Pid)
			if closer == nil {
				t.Fatal("owned root could not be pinned")
			}
			defer closer.Close()
			got, _ := observe(project)
			phase := codexWorkerPhase{}
			_ = json.Unmarshal(readForeignPhase(t, trace), &phase)
			excluded, _ := os.ReadFile(receipt)
			if legacy {
				if got != "" || phase.Stage != "refused" || phase.Operation != "open-descendant-query" || phase.Win32 != uint64(windows.ERROR_ACCESS_DENIED) || len(excluded) != 0 {
					t.Fatalf("counterexample did not reproduce the native refusal: got=%q worker=%s operation=%s win32=%d", got, phase.Stage, phase.Operation, phase.Win32)
				}
				return
			}
			if got != id || phase.Stage != "returned" || string(excluded) != fmt.Sprint(foreign[0]) {
				t.Fatalf("unreadable stale parent link poisoned owned journal: got=%q worker=%s operation=%s win32=%d excluded=%t", got, phase.Stage, phase.Operation, phase.Win32, len(excluded) != 0)
			}
		})
	}
	assertFixtureDriverPrivilege(t)
}
