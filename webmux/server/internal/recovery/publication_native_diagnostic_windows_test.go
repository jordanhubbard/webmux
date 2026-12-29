package recovery

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Run prepare and verify as separate invocations on an operator-owned NTFS
// fixture. The caller records the boot identity and preserves the first digest
// off the test volume between invocations. No phase reboots the host.
func TestWindowsPublicationRestart(t *testing.T) {
	mode := os.Getenv("WEBMUX_TEST_PUBLICATION_RESTART_MODE")
	if mode == "" {
		t.Skip("requires a disposable Windows restart fixture")
	}
	cache := os.Getenv("WEBMUX_TEST_PUBLICATION_RESTART_CACHE")
	if !filepath.IsAbs(cache) || filepath.Dir(cache) == cache {
		t.Fatal("supply an absolute cache path within the disposable fixture")
	}
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", cache)
	t.Setenv("WEBMUX_RECOVERY_SESSION", testHostSession)
	t.Setenv("WEBMUX_RECOVERY_KEY", testHostKey)
	const instance, taskID = "restart-worker", "restart-task"
	t.Setenv("WEBMUX_RECOVERY_INSTANCE", instance)
	request := RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "action",
		Action: &RecoveryAction{ID: testActionID, Instance: instance, Kind: "shell"}}

	switch mode {
	case "prepare":
		if _, err := os.Lstat(cache); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cache must be absent when preparing the fixture: %v", err)
		}
		if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
			t.Fatal(err)
		}
		activity, _ := taskJournalFixture(t, taskBoundary("task_started", taskID), taskBoundary("task_complete", taskID))
		installTaskActivity(t, activity)
		snapshot := RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "snapshot"}
		if got := taskFromRPC(t, snapshot); got.Status != "complete" || got.TaskID != taskID {
			t.Fatal("the journal did not publish the expected signed completion")
		}
		state, err := updateHostState(testHostSession, testHostKey, false, func(state *HostState) error {
			state.Control = &Event{Kind: "control", Mode: "waiting", Instance: instance}
			state.Command = &Event{Kind: "command", Instance: "old-worker", Cwd: activity.Cwd, Command: "echo owned publication fixture"}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		request.Action.Revision = state.Revision
		prepared, err := acceptWaitingAction(request, testHostSession, testHostKey, instance, preflightAction)
		if err != nil || prepared.Kind != "shell" {
			t.Fatalf("no committed consumption acknowledgement: %v", err)
		}
	case "verify":
	default:
		t.Fatalf("unknown restart phase %q", mode)
	}

	// Read the original bytes before calling a helper that could create the
	// missing cache hierarchy or perform another publication barrier.
	root, err := os.OpenRoot(filepath.Join(cache, "webmux", "recovery", testHostSession))
	if err != nil {
		t.Fatal(err)
	}
	data, err := root.ReadFile("state.json")
	if err := errors.Join(err, root.Close()); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	if mode == "prepare" {
		t.Logf("restart fixture revision=%d sha256=%x", request.Action.Revision+1, digest)
		return
	}
	state, err := updateHostStateWithDurability(testHostSession, testHostKey, false, true, nil)
	if err != nil || state.Revision == 0 || len(state.Consumed) != 1 || state.Consumed[0] != testActionID ||
		state.Control == nil || state.Control.Mode != "consumed" || state.Control.Instance != instance {
		t.Fatalf("missing authenticated consumed intent: %v", err)
	}
	if history := state.TaskHistory; !authenticTaskCheckpoint(history, testHostKey) || history.Status != "complete" || history.TaskID != taskID {
		t.Fatal("missing authenticated task history")
	}
	request.Action.Revision = state.Revision - 1
	called := false
	_, err = acceptWaitingAction(request, testHostSession, testHostKey, instance, func(HostState, RecoveryAction) (preparedAction, error) {
		called = true
		return preparedAction{Kind: "shell"}, nil
	})
	if err == nil || called {
		t.Fatal("duplicate intent reached execution preparation")
	}
	t.Logf("restart fixture revision=%d sha256=%x", state.Revision, digest)
}

func TestWindowsPublicationDirectoryDiagnostic(t *testing.T) {
	if os.Getenv("WEBMUX_TEST_WIN_PUBLICATION") != "1" {
		t.Skip("requires the native Windows publication qualification")
	}
	t.Run("restricted-token", func(t *testing.T) {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		token := restrictedPublicationToken(t)
		defer token.Close()
		if err := windows.SetThreadToken(nil, token); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := windows.RevertToSelf(); err != nil {
				t.Fatalf("revert fixture thread token: %v", err)
			}
		}()
		effective := windows.GetCurrentThreadToken()
		if effective.IsElevated() {
			t.Fatal("the effective fixture token remains elevated")
		}
		groups, err := effective.GetTokenGroups()
		if err != nil {
			t.Fatal(err)
		}
		for _, group := range groups.AllGroups() {
			if group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) && group.Attributes&windows.SE_GROUP_ENABLED != 0 {
				t.Fatal("administrators group remains enabled on the effective token")
			}
		}
		runWindowsPublicationDiagnostic(t)
		if os.Getenv("WEBMUX_TEST_WIN_PUBLICATION_FS") == "" {
			runWindowsPublicationFailureControl(t)
			runWindowsFreshCacheAnchorControl(t)
		} else {
			runWindowsNonNTFSActionControl(t)
		}
	})
}

func runWindowsNonNTFSActionControl(t *testing.T) {
	t.Helper()
	request := waitingFixture(t)
	request.Action.Kind = NativeTaskAction
	request.Action.Task = &TaskCheckpoint{}
	called := false
	_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker",
		func(HostState, RecoveryAction) (preparedAction, error) {
			called = true
			return preparedAction{}, nil
		})
	if called || err == nil || !strings.Contains(err.Error(), "requires an NTFS recovery cache") {
		t.Fatalf("automatic action was not refused before preparation: called=%v err=%v", called, err)
	}
	state := hostSnapshot(t)
	if state.Revision != request.Action.Revision || len(state.Consumed) != 0 || state.Control.Mode != "waiting" {
		t.Fatal("unsupported automatic publication changed the checkpoint or action authority")
	}
	request.Action.Kind, request.Action.Task = "shell", nil
	prepared, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", prepareWaitingAction)
	if err != nil || prepared.Kind != "shell" {
		t.Fatalf("manual shell recovery became unavailable: prepared=%v err=%v", prepared.Kind, err)
	}
	t.Log("exFAT refused the automatic action without changing its checkpoint; the manual shell action remained available")
}

func runWindowsPublicationFailureControl(t *testing.T) {
	t.Helper()
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", t.TempDir())
	if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
		t.Fatalf("publish the initial authenticated checkpoint: %v", err)
	}
	path, cache, err := hostStateDirectory(testHostSession)
	if err != nil {
		t.Fatal(err)
	}
	for _, control := range []struct {
		path       string
		right      windows.ACCESS_MASK
		errorPhase string
	}{
		{path, windows.FILE_WRITE_DATA, "reopen recovery publication directory"},
		{cache, windows.FILE_APPEND_DATA, "persist recovery publication ancestry"},
	} {
		restore := denyWindowsDirectoryRight(t, control.path, control.right)
		state, err := updateHostState(testHostSession, testHostKey, false, nil)
		restore()
		if !errors.Is(err, windows.STATUS_ACCESS_DENIED) ||
			!strings.Contains(err.Error(), control.errorPhase) || state.Revision != 0 {
			t.Fatalf("the production reader acknowledged or missed the %q barrier: revision=%d err=%v",
				control.errorPhase, state.Revision, err)
		}
		t.Logf("existing checkpoint withheld at %q", control.errorPhase)
		state, err = updateHostState(testHostSession, testHostKey, false, nil)
		if err != nil || state.Revision != 1 || !state.Recording {
			t.Fatalf("rechecking the unchanged checkpoint did not repair the barrier: revision=%d err=%v", state.Revision, err)
		}
		t.Logf("unchanged checkpoint acknowledged after %q succeeded", control.errorPhase)
	}
}

func runWindowsFreshCacheAnchorControl(t *testing.T) {
	parent := t.TempDir()
	cache := filepath.Join(parent, "new-cache")
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", cache)
	if _, err := os.Stat(cache); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cache anchor was not absent before initialization: %v", err)
	}
	if err := InitializeHostState(testHostSession, testHostKey, true); err != nil {
		t.Fatalf("initialize under a newly created cache anchor: %v", err)
	}

	directory, err := os.Open(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	// Deny only the right needed to flush this parent, leaving the cache and
	// the published state accessible. Verify the denial on the pinned handle.
	func() {
		restore := denyWindowsDirectoryRight(t, parent, windows.FILE_APPEND_DATA)
		defer restore()
		if err := syncWindowsPublicationDirectory(windows.Handle(directory.Fd()), windows.FILE_APPEND_DATA); !errors.Is(err, windows.STATUS_ACCESS_DENIED) {
			t.Fatalf("the native parent flush was not denied: %v", err)
		}
		state, err := updateHostStateWithDurability(testHostSession, testHostKey, false, true, nil)
		if err != nil || state.Revision != 1 || !state.Recording {
			t.Fatalf("candidate no longer acknowledges the revision with the anchor parent flush denied: revision=%d err=%v", state.Revision, err)
		}
	}()
	if err := syncWindowsPublicationDirectory(windows.Handle(directory.Fd()), windows.FILE_APPEND_DATA); err != nil {
		t.Fatalf("flush the parent after restoring its access: %v", err)
	}
	t.Log("the application created the cache anchor and acknowledged the unchanged revision while a direct flush of its parent was denied")
}

func denyWindowsDirectoryRight(t *testing.T, path string, right windows.ACCESS_MASK) func() {
	t.Helper()
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	original, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentThreadToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	denied, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: right,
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
	return func() {
		t.Helper()
		if err := setACL(original); err != nil {
			t.Fatalf("restore fixture ACL: %v", err)
		}
	}
}

func restrictedPublicationToken(t *testing.T) windows.Token {
	t.Helper()
	var process windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &process); err != nil {
		t.Fatal(err)
	}
	defer process.Close()
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	denyOnly := windows.SIDAndAttributes{Sid: admin}
	restrict := windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")
	if err := restrict.Find(); err != nil {
		t.Fatal(err)
	}
	const disableMaxPrivilege = 1
	const limitedUserAccount = 4
	var primary windows.Token
	success, _, status := restrict.Call(uintptr(process), disableMaxPrivilege|limitedUserAccount,
		1, uintptr(unsafe.Pointer(&denyOnly)), 0, 0, 0, 0, uintptr(unsafe.Pointer(&primary)))
	runtime.KeepAlive(admin)
	if success == 0 {
		t.Fatalf("create restricted fixture token: %v", status)
	}
	defer primary.Close()
	var impersonation windows.Token
	if err := windows.DuplicateTokenEx(primary, windows.TOKEN_IMPERSONATE|windows.TOKEN_QUERY, nil, windows.SecurityImpersonation, windows.TokenImpersonation, &impersonation); err != nil {
		t.Fatal(err)
	}
	return impersonation
}

func runWindowsPublicationDiagnostic(t *testing.T) {
	cache := t.TempDir()
	parent := filepath.Join(cache, "webmux", "recovery")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("nested", 0700); err != nil {
		t.Fatal(err)
	}
	nested, err := root.OpenRoot("nested")
	if err != nil {
		t.Fatal(err)
	}
	defer nested.Close()
	if err := nested.WriteFile("state.json", []byte("prior"), 0600); err != nil {
		t.Fatal(err)
	}
	temporary, err := nested.OpenFile("next", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = temporary.WriteString("replacement")
	if err = errors.Join(err, temporary.Sync(), temporary.Close()); err != nil {
		t.Fatal(err)
	}
	if err := nested.Rename("next", "state.json"); err != nil {
		t.Fatal(err)
	}
	if err := diagnosticSyncHostPublication(nested, cache, "nested"); err != nil {
		t.Fatalf("production recovery publication: %v", err)
	}
	state, err := nested.ReadFile("state.json")
	if err != nil || string(state) != "replacement" {
		t.Fatalf("rooted replacement readback failed: %v", err)
	}
	t.Logf("existing rooted rename and file flush passed; effectiveTokenElevated=%t", windows.GetCurrentThreadToken().IsElevated())
	expectedFilesystem := os.Getenv("WEBMUX_TEST_WIN_PUBLICATION_FS")
	if expectedFilesystem == "" {
		expectedFilesystem = "NTFS"
		otherCache := t.TempDir()
		if err := os.MkdirAll(filepath.Join(otherCache, "webmux", "recovery", "nested"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := diagnosticSyncHostPublication(nested, otherCache, "nested"); err == nil || err.Error() != "recovery publication directory changed" {
			t.Fatalf("unrelated ancestor chain was admitted: %v", err)
		}
		t.Log("rejected a second cache hierarchy with the same leaf name")
	}
	for _, directory := range []struct {
		name string
		root *os.Root
	}{
		{"rooted-destination", nested},
		{"rooted-parent", root},
	} {
		for _, path := range []string{".", "./"} {
			file, err := directory.root.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Logf("%s/%q os.Root.OpenFile(O_RDWR)=%v", directory.name, path, err)
				continue
			}
			info, statErr := file.Stat()
			syncErr := file.Sync()
			closeErr := file.Close()
			t.Logf("%s/%q os.Root.OpenFile(O_RDWR)=ok isDir=%t stat=%v sync=%v close=%v",
				directory.name, path, info != nil && info.IsDir(), statErr, syncErr, closeErr)
		}
	}
	flush := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtFlushBuffersFileEx")
	if err := flush.Find(); err != nil {
		t.Fatalf("resolve NtFlushBuffersFileEx: %v", err)
	}
	inspect := func(label string, handle windows.Handle, err error) bool {
		t.Helper()
		if err != nil {
			t.Logf("%s: open=%v", label, err)
			return false
		}
		defer windows.CloseHandle(handle)
		var filesystem [32]uint16
		filesystemErr := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, nil, &filesystem[0], uint32(len(filesystem)))
		filesystemName := windows.UTF16ToString(filesystem[:])
		if filesystemErr != nil || !strings.EqualFold(filesystemName, expectedFilesystem) {
			t.Fatalf("%s used filesystem %q, want %q: %v", label, filesystemName, expectedFilesystem, filesystemErr)
		}
		win32Err := windows.FlushFileBuffers(handle)
		var status windows.IO_STATUS_BLOCK
		nt, _, _ := flush.Call(uintptr(handle), 0, 0, 0, uintptr(unsafe.Pointer(&status)))
		t.Logf("%s: fs=%q FlushFileBuffers=%v NtFlushBuffersFileEx(0)=0x%08x", label, filesystemName, win32Err, uint32(nt))
		return win32Err == nil && uint32(nt) == 0
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	pinned, err := nested.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer pinned.Close()
	reopen := windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")
	if err := reopen.Find(); err != nil {
		t.Fatal(err)
	}
	var pinnedInfo windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(pinned.Fd()), &pinnedInfo); err != nil {
		t.Fatal(err)
	}
	inspectPinned := func(label string, handle windows.Handle) bool {
		t.Helper()
		var info windows.ByHandleFileInformation
		if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
			windows.CloseHandle(handle)
			t.Fatalf("%s could not verify the directory identity: %v", label, err)
		}
		sameDirectory := info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 &&
			info.VolumeSerialNumber == pinnedInfo.VolumeSerialNumber &&
			info.FileIndexHigh == pinnedInfo.FileIndexHigh &&
			info.FileIndexLow == pinnedInfo.FileIndexLow
		if !sameDirectory {
			windows.CloseHandle(handle)
			t.Fatalf("%s returned a different directory", label)
		}
		return inspect(label+"/same-identity", handle, nil)
	}
	reopened, _, reopenErr := reopen.Call(pinned.Fd(), windows.GENERIC_WRITE, share,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if windows.Handle(reopened) == windows.InvalidHandle {
		t.Logf("ReOpenFile-rooted-directory: open=%v", reopenErr)
	} else {
		inspectPinned("ReOpenFile-rooted-directory", windows.Handle(reopened))
	}
	open := func(path string, access uint32) (windows.Handle, error) {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return 0, err
		}
		return windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	}
	handle, err := open(filepath.Join(parent, "nested", "state.json"), windows.GENERIC_WRITE)
	inspect("regular-file-positive-control", handle, err)
	parentHandle, err := open(parent, windows.GENERIC_READ)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(parentHandle)
	childName, err := windows.NewNTUnicodeString("nested")
	if err != nil {
		t.Fatal(err)
	}
	// On directories, FILE_WRITE_DATA and FILE_APPEND_DATA carry the
	// FILE_ADD_FILE and FILE_ADD_SUBDIRECTORY access bits.
	for _, mode := range []struct {
		name   string
		access uint32
	}{
		{"read-attributes", windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE},
		{"write-attributes-only", windows.FILE_READ_ATTRIBUTES | windows.FILE_WRITE_ATTRIBUTES | windows.SYNCHRONIZE},
		{"add-file-only", windows.FILE_READ_ATTRIBUTES | windows.FILE_WRITE_DATA | windows.SYNCHRONIZE},
		{"add-subdirectory-only", windows.FILE_READ_ATTRIBUTES | windows.FILE_APPEND_DATA | windows.SYNCHRONIZE},
		{"directory-write-names", windows.FILE_READ_ATTRIBUTES | windows.FILE_WRITE_ATTRIBUTES | windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.SYNCHRONIZE},
		{"generic-write", windows.GENERIC_WRITE | windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE},
	} {
		empty := windows.NTUnicodeString{}
		rootedSelf := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(pinned.Fd()), ObjectName: &empty}
		rootedSelf.Length = uint32(unsafe.Sizeof(rootedSelf))
		var self windows.Handle
		var selfIO windows.IO_STATUS_BLOCK
		selfErr := windows.NtCreateFile(&self, mode.access, &rootedSelf, &selfIO, nil, 0, share, windows.FILE_OPEN,
			windows.FILE_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
		label := "NtCreateFile-pinned-directory/" + mode.name
		if selfErr != nil {
			t.Logf("%s: open=%v", label, selfErr)
			if expectedFilesystem == "NTFS" && mode.name == "directory-write-names" {
				t.Errorf("open pinned directory with explicit write access: %v", selfErr)
			}
		} else {
			flushed := inspectPinned(label, self)
			if expectedFilesystem == "NTFS" && mode.name == "directory-write-names" && !flushed {
				t.Error("flush pinned directory with explicit write access failed")
			}
			if expectedFilesystem == "NTFS" && mode.name == "read-attributes" && flushed {
				t.Error("attribute-only negative control unexpectedly flushed")
			}
		}
		handle, err := open(filepath.Join(parent, "nested"), mode.access)
		inspect("CreateFile-directory/"+mode.name, handle, err)
		oa := windows.OBJECT_ATTRIBUTES{RootDirectory: parentHandle, ObjectName: childName, Attributes: windows.OBJ_CASE_INSENSITIVE}
		oa.Length = uint32(unsafe.Sizeof(oa))
		var io windows.IO_STATUS_BLOCK
		handle = 0
		err = windows.NtCreateFile(&handle, mode.access, &oa, &io, nil, 0, share, windows.FILE_OPEN,
			windows.FILE_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
		inspect("NtCreateFile-rooted-directory/"+mode.name, handle, err)
	}
}

// Match the current publication API, including its deferred parent barrier.
func diagnosticSyncHostPublication(root *os.Root, cache, id string) error {
	finish, err := syncHostPublication(root, cache, id, true)
	if err != nil {
		return err
	}
	if finish != nil {
		return finish()
	}
	return nil
}
