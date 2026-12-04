package recovery

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostPublicationBarrierFailuresNeverAuthorizeExecution(t *testing.T) {
	strace, err := exec.LookPath("strace")
	if err != nil {
		t.Skip("Linux syscall-fault qualification requires strace")
	}
	for _, tc := range []struct {
		name, syscall string
		when          int
		consumed      int
	}{
		{"temporary-file-write", "write", 1, 0},
		{"unchanged-read-directory-sync", "fsync", 1, 0},
		{"temporary-file-sync", "fsync", -1, 0},
		{"rooted-rename", "renameat", 1, 0},
		{"directory-publication-sync", "fsync", -2, 1},
		{"ancestor-publication-sync", "fsync", -3, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := waitingFixture(t)
			child := publicationChild(t, request, "fault")
			when := tc.when
			if when < 0 {
				cache, err := HostCacheRoot()
				if err != nil {
					t.Fatal(err)
				}
				barriers := 1
				for directory := filepath.Join(cache, "webmux", "recovery"); ; directory = filepath.Dir(directory) {
					barriers++
					if filepath.Dir(directory) == directory {
						break
					}
				}
				when = 2*barriers - tc.when
			}
			directory := t.TempDir()
			result := filepath.Join(directory, "outcome.json")
			trace := filepath.Join(directory, "syscalls.txt")
			child.Env = append(child.Env, "WEBMUX_TEST_PUBLICATION_OUTCOME="+result)
			command := exec.Command(strace, "-f", "-yy", "-e", "trace=fsync,renameat,write", "-e", "raw=write", "-e", fmt.Sprintf("inject=%s:error=EIO:when=%d", tc.syscall, when), "-o", trace, child.Path)
			command.Args = append(command.Args, child.Args[1:]...)
			command.Env = child.Env
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("owned syscall fault child: %s %v", output, err)
			}
			data, err := os.ReadFile(result)
			if err != nil {
				t.Fatal(err)
			}
			var outcome publicationOutcome
			if err := json.Unmarshal(data, &outcome); err != nil {
				t.Fatal(err)
			}
			if outcome.Prepared || outcome.Error == "" || outcome.Retry != "" {
				t.Fatalf("durability failure authorized execution or refresh: %+v", outcome)
			}
			data, err = os.ReadFile(trace)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), "EIO (Input/output error) (INJECTED)") {
				t.Fatal("expected causal syscall injection was not reached")
			}
			state := hostSnapshot(t) // A successful fresh read repairs any visible failed barrier.
			if len(state.Consumed) != tc.consumed {
				t.Fatalf("consumed=%d, want%d", len(state.Consumed), tc.consumed)
			}
			if tc.consumed != 0 {
				called := false
				request.Action.Revision = state.Revision
				_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
					called = true
					return preparedAction{Kind: "shell"}, nil
				})
				if err == nil || called {
					t.Fatal("failed publication was replayable after a successful repair")
				}
			}
		})
	}
}
