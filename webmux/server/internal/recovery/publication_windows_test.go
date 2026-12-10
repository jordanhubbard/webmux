//go:build windows

package recovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsRecoveryPublishesAncestorsAfterStateLock(t *testing.T) {
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	if err := InitializeHostState(testHostSession, testHostKey, false); err != nil {
		t.Fatal(err)
	}

	withheld := errors.New("test publication acknowledgement withheld")
	var second HostState
	first, err := withAuthenticatedHostState(testHostSession, testHostKey, false, func(root *os.Root, cache string, state *HostState, missing bool) (func() error, error) {
		complete, err := publishHostState(root, cache, testHostSession, state, missing, true, func(state *HostState) error {
			state.BrowserControl = true
			state.TaskBarrier = true
			return nil
		}, false)
		if err != nil {
			return nil, err
		}
		if complete == nil {
			return nil, errors.New("expected the NTFS parent namespace barrier")
		}
		revision := state.Revision
		return func() error {
			// This second durable transaction must be able to take the same lock
			// before the first transaction acknowledges its ancestor flush.
			second, err = updateHostStateWithDurability(testHostSession, testHostKey, false, true, func(current *HostState) error {
				if current.Revision != revision || !current.BrowserControl {
					return errors.New("first transaction did not publish its authenticated state")
				}
				current.Recording = true
				return nil
			})
			if err != nil {
				return err
			}
			if err := complete(); err != nil {
				return err
			}
			return withheld
		}, nil
	})
	if !errors.Is(err, withheld) || first.Revision != 0 {
		t.Fatalf("returned a revision before successful completion: revision=%d err=%v", first.Revision, err)
	}
	if second.Revision != 3 || !second.BrowserControl || !second.Recording {
		t.Fatalf("concurrent publication lost state: revision=%d browser=%v recording=%v", second.Revision, second.BrowserControl, second.Recording)
	}
	got, err := updateHostState(testHostSession, testHostKey, false, nil)
	if err != nil || got.Revision != second.Revision || !got.BrowserControl || !got.Recording {
		t.Fatalf("could not acknowledge the retained successor: revision=%d err=%v", got.Revision, err)
	}
}

func TestWindowsRecoveryPublicationRequiresFreshCacheAncestors(t *testing.T) {
	grandparent := t.TempDir()
	fixture, err := os.Open(grandparent)
	if err != nil {
		t.Fatal(err)
	}
	ntfs, identifyErr := recoveryDirectoryIsNTFS(fixture)
	if err := errors.Join(identifyErr, fixture.Close()); err != nil {
		t.Fatal(err)
	}
	if !ntfs {
		t.Skip("requires an NTFS test directory")
	}
	parent := filepath.Join(grandparent, "new-parent")
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", filepath.Join(parent, "new-cache"))
	if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
		t.Fatal(err)
	}

	for _, ancestor := range []struct{ name, path string }{
		{"parent", parent},
		{"grandparent", grandparent},
	} {
		t.Run(ancestor.name, func(t *testing.T) {
			denyTestDirectoryAppend(t, ancestor.path)
			ordinary, err := updateHostState(testHostSession, testHostKey, false, nil)
			if err != nil || ordinary.Revision != 1 {
				t.Fatalf("ordinary state publication: revision=%d err=%v", ordinary.Revision, err)
			}
			state, err := updateHostStateWithDurability(testHostSession, testHostKey, false, true, nil)
			if !errors.Is(err, windows.STATUS_ACCESS_DENIED) || state.Revision != 0 {
				t.Fatalf("publication with a denied ancestor: revision=%d err=%v", state.Revision, err)
			}
		})
		state, err := updateHostStateWithDurability(testHostSession, testHostKey, false, true, nil)
		if err != nil || state.Revision != 1 || !state.Recording {
			t.Fatalf("original checkpoint after restoring access: revision=%d err=%v", state.Revision, err)
		}
	}
	t.Run("new-task-checkpoint", func(t *testing.T) {
		denyTestDirectoryAppend(t, parent)
		state, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error {
			state.TaskHistory = &TaskCheckpoint{Status: "in-progress"}
			return nil
		})
		if !errors.Is(err, windows.STATUS_ACCESS_DENIED) || state.Revision != 0 {
			t.Fatalf("new checkpoint was acknowledged without its ancestor barrier: revision=%d err=%v", state.Revision, err)
		}
	})
	state, err := updateHostState(testHostSession, testHostKey, false, nil)
	if err != nil || state.Revision != 2 || !state.TaskBarrier || state.TaskHistory == nil {
		t.Fatalf("original checkpoint after retry: revision=%d err=%v", state.Revision, err)
	}
	t.Run("cleared-checkpoint", func(t *testing.T) {
		denyTestDirectoryAppend(t, parent)
		state, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error {
			state.TaskHistory = nil
			return nil
		})
		if !errors.Is(err, windows.STATUS_ACCESS_DENIED) || state.Revision != 0 {
			t.Fatalf("cleared checkpoint was acknowledged without its ancestor barrier: revision=%d err=%v", state.Revision, err)
		}
		state, err = updateHostState(testHostSession, testHostKey, false, nil)
		if !errors.Is(err, windows.STATUS_ACCESS_DENIED) || state.Revision != 0 {
			t.Fatalf("unchanged read ignored the failed clearing barrier: revision=%d err=%v", state.Revision, err)
		}
		request := RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey,
			Operation: "coordination-project", CoordinationDirectory: coordinationTestRepository(t)}
		response := HostRPC(context.Background(), request)
		if response.Error != "" || response.CoordinationProject == nil || len(response.Events) != 0 {
			t.Fatalf("Git observation depended on recovery publication: %+v", response)
		}
		request.Key = strings.Repeat("a", 32)
		response = HostRPC(context.Background(), request)
		if response.Error == "" || response.CoordinationProject != nil {
			t.Fatalf("foreign key observed the project: %+v", response)
		}
	})
	state, err = updateHostState(testHostSession, testHostKey, false, nil)
	if err != nil || state.Revision != 3 || !state.TaskBarrier || state.TaskHistory != nil {
		t.Fatalf("cleared checkpoint after retry: revision=%d err=%v", state.Revision, err)
	}
}

func TestWindowsRecoveryTaskRPCRequiresFinalPublication(t *testing.T) {
	hostFixture(t)
	cache, err := HostCacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	directory, err := os.Open(cache)
	if err != nil {
		t.Fatal(err)
	}
	ntfs, identifyErr := recoveryDirectoryIsNTFS(directory)
	if err := errors.Join(identifyErr, directory.Close()); err != nil {
		t.Fatal(err)
	}
	if !ntfs {
		t.Skip("requires an NTFS test directory")
	}
	activity, _ := taskJournalFixture(t, taskBoundary("task_started", "publication"))
	installTaskActivity(t, activity)
	recording := true
	request := RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey,
		Operation: "policy", Recording: &recording, TaskEvidence: true}
	if task := taskFromRPC(t, request); task.Status != "in-progress" {
		t.Fatal(task)
	}

	t.Run("denied final barrier", func(t *testing.T) {
		denyTestDirectoryAppend(t, cache)
		for _, operation := range []string{"snapshot", "policy"} {
			request.Operation = operation
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := hostRPC(ctx, request)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("%s performed a redundant barrier before canceled task reconciliation: %v", operation, err)
			}
			reply := HostRPC(context.Background(), request)
			if reply.Error == "" || reply.Revision != 0 || len(reply.Events) != 0 {
				t.Fatalf("%s returned recovery evidence without completing publication: %+v", operation, reply)
			}
		}
		legacy := request
		legacy.Operation, legacy.TaskEvidence = "snapshot", false
		if _, err := hostRPC(context.Background(), legacy); !errors.Is(err, windows.STATUS_ACCESS_DENIED) {
			t.Fatalf("snapshot without task reconciliation deferred its publication: %v", err)
		}
		paused := false
		request.Operation, request.Recording = "policy", &paused
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := hostRPC(ctx, request); !errors.Is(err, windows.STATUS_ACCESS_DENIED) {
			t.Fatalf("changed recording policy deferred its publication: %v", err)
		}
	})
	request.Operation = "snapshot"
	if task := taskFromRPC(t, request); task.Reason != "recording-paused" {
		t.Fatalf("restored publication did not retain the recording policy: %+v", task)
	}
}

func denyTestDirectoryAppend(t *testing.T, path string) {
	t.Helper()
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	original, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	denied, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_APPEND_DATA,
		AccessMode:        windows.DENY_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid),
		},
	}}, original)
	if err != nil {
		t.Fatal(err)
	}
	setACL := func(acl *windows.ACL) error {
		return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	}
	if err := setACL(denied); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := setACL(original); err != nil {
			t.Errorf("restore test directory ACL: %v", err)
		}
	})
}
