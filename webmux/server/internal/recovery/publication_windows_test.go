//go:build windows

package recovery

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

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
