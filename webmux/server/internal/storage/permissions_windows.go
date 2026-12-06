package storage

import (
	"errors"
	"golang.org/x/sys/windows"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"
)

func privatePath(name string, mode fs.FileMode) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if mode != 0600 {
			return errors.New("directory links require operator reconciliation")
		}
		target, err := filepath.EvalSymlinks(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		actual, err := os.Stat(target)
		if err != nil || !actual.Mode().IsRegular() {
			return errors.New("invalid config link target")
		}
		user, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			return err
		}
		descriptor, err := windows.GetNamedSecurityInfo(target, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			return err
		}
		owner, _, err := descriptor.Owner()
		if err != nil {
			return err
		}
		owned, err := windowsStateOwner(owner, user.User.Sid)
		if err != nil {
			return err
		}
		if !owned {
			return errors.New("config target belongs to another account")
		}
		control, _, err := descriptor.Control()
		if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
			return errors.New("config target ACL requires operator reconciliation")
		}
		acl, _, err := descriptor.DACL()
		if err != nil || acl == nil || acl.AceCount != 1 {
			return errors.New("config target has unexpected access grants")
		}
		var ace *windows.ACCESS_ALLOWED_ACE
		if err = windows.GetAce(acl, 0, &ace); err != nil {
			return err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !windows.EqualSid((*windows.SID)(unsafe.Pointer(&ace.SidStart)), user.User.Sid) {
			return errors.New("config target grants another account access")
		}
		return nil
	}
	if (mode == 0700 && !info.IsDir()) || (mode == 0600 && !info.Mode().IsRegular()) {
		return errors.New("unexpected private state type")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid
	before, err := windows.GetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := before.Owner()
	if err != nil {
		return err
	}
	owned, err := windowsStateOwner(owner, sid)
	if err != nil {
		return err
	}
	if !owned {
		return errors.New("state belongs to another account")
	}
	flags := ""
	if info.IsDir() {
		flags = "OICI"
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;" + flags + ";FA;;;" + sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// Windows may assign a new object's owner from TokenOwner rather than TokenUser
// (notably elevated accounts). Only this token's exact default is admissible;
// membership in some other group never authorizes another account's state.
func windowsStateOwner(owner, user *windows.SID) (bool, error) {
	if windows.EqualSid(owner, user) {
		return true, nil
	}
	var needed uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenOwner, nil, 0, &needed)
	if err != windows.ERROR_INSUFFICIENT_BUFFER || needed < uint32(unsafe.Sizeof(uintptr(0))) || needed > 65536 {
		return false, errors.New("cannot inspect default state owner")
	}
	buffer := make([]byte, needed)
	if err = windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenOwner, &buffer[0], needed, &needed); err != nil {
		return false, err
	}
	defaultOwner := *(**windows.SID)(unsafe.Pointer(&buffer[0]))
	if defaultOwner == nil {
		return false, errors.New("missing default state owner")
	}
	allowed := windows.EqualSid(owner, defaultOwner)
	runtime.KeepAlive(buffer)
	return allowed, nil
}
