package storage

import (
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"unsafe"
)

func TestStartupAppliesProtectedServiceAccountACL(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "config"), 0700)
	name := filepath.Join(home, "config", "auth.yaml")
	os.WriteFile(name, []byte("private"), 0600)
	if _, err := OpenFS(home, fstest.MapFS{}); err != nil {
		t.Fatal(err)
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{home, filepath.Join(home, "config"), name} {
		sd, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		control, _, err := sd.Control()
		if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
			t.Fatal("unprotected state")
		}
		acl, _, err := sd.DACL()
		if err != nil || acl == nil || acl.AceCount != 1 {
			t.Fatal("unexpected ACL")
		}
		var ace *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(acl, 0, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !windows.EqualSid((*windows.SID)(unsafe.Pointer(&ace.SidStart)), current.User.Sid) {
			t.Fatal("foreign access granted")
		}
	}
}

func TestWindowsStateOwnerUsesExactCreatingTokenDefault(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := windowsStateOwner(owner, user.User.Sid)
	if err != nil || !allowed {
		t.Fatalf("new directory's creating token owner refused: %v", err)
	}
	world, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	allowed, err = windowsStateOwner(world, user.User.Sid)
	if err != nil || allowed {
		t.Fatalf("foreign owner admitted: %v", err)
	}
	if err = PrivatePath(path, 0700); err != nil {
		t.Fatal(err)
	}
}
