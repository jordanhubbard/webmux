package recovery

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func legacyTaskConfiguration(version int) *NativeConfiguration {
	if version < 0 {
		return nil
	}
	c := captureNativeConfiguration("codex")
	c.Version, c.Executable = version, nil
	if version == 0 {
		delete(c.Roots, "USERPROFILE")
	}
	return c
}

func TestAutomaticTaskRequiresOriginalExecutableBinding(t *testing.T) {
	a, _ := taskJournalFixture(t, taskBoundary("task_started", "owned-unfinished"))
	proof := observeNativeTask(context.Background(), a, nil)
	if !proof.AllowsAutomaticNative(&a) {
		t.Fatal("bound unfinished task is not eligible")
	}
	for _, version := range []int{-1, 0, 1, 2} {
		t.Run(map[int]string{-1: "missing", 0: "v0", 1: "v1", 2: "v2-missing-identity"}[version], func(t *testing.T) {
			copy := a
			copy.Configuration = legacyTaskConfiguration(version)
			if proof.AllowsAutomaticNative(&copy) {
				t.Fatal("automatic task accepts activity without original executable identity")
			}
		})
	}
}

func TestAutomaticLegacyTaskRefusesBeforePreflightOrConsumption(t *testing.T) {
	for _, version := range []int{-1, 0, 1} {
		t.Run(map[int]string{-1: "missing", 0: "v0", 1: "v1"}[version], func(t *testing.T) {
			request, a, _ := unfinishedTaskAction(t)
			a.Configuration = legacyTaskConfiguration(version)
			installTaskActivity(t, a)
			proof := taskFromRPC(t, RPCRequest{Protocol: 1, Operation: "snapshot", SessionID: testHostSession, Key: testHostKey})
			if proof.Status != "in-progress" {
				t.Fatal("legacy metadata erased the authoritative task boundary")
			}
			request.Action.Task, request.Action.Revision = proof, hostSnapshot(t).Revision
			calls := 0
			_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
				calls++
				return preparedAction{Kind: "native"}, nil
			})
			state := hostSnapshot(t)
			if err == nil || calls != 0 || len(state.Consumed) != 0 || state.Control.Mode != "waiting" {
				t.Fatal("legacy automatic action reached preflight or consumption")
			}
		})
	}
}

func TestAutomaticLegacyPreflightDoesNotProbeReplacement(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX controlled replacement CLI fixture; eligibility and RPC controls run on Windows")
	}
	a, _ := taskJournalFixture(t, taskBoundary("task_started", "owned-unfinished"))
	a.Configuration = legacyTaskConfiguration(1)
	dir := t.TempDir()
	marker, cli := filepath.Join(dir, "replacement-probed"), filepath.Join(dir, "codex")
	// Controlled transport/version output only; never a qualified native model.
	quotedMarker := "'" + strings.ReplaceAll(marker, "'", "'\"'\"'") + "'"
	script := "#!/bin/sh\nprintf probed > " + quotedMarker + "\ncase \"$1\" in --version) printf 'codex-cli 0.172.0\\n';; resume) printf 'SESSION_ID PROMPT\\n';; esac\n"
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_BROWSER_ORIGINAL_PATH", dir)
	proof := observeNativeTask(context.Background(), a, nil)
	_, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a, Task: proof})
	_, probeErr := os.Stat(marker)
	if err == nil || !os.IsNotExist(probeErr) {
		t.Fatal("automatic legacy preflight reached the replacement executable")
	}
	// An explicit manual choice retains the old PATH behavior. No automatic
	// action can use this compatibility path or claim original runtime parity.
	manual, err := prepareNativeResumeContext(context.Background(), NativeResume{Activity: a})
	if err != nil || len(manual) != 3 || manual[2] != a.NativeSessionID {
		t.Fatal("explicit manual legacy recovery changed", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("manual compatibility control did not reach its selected tool")
	}
}
