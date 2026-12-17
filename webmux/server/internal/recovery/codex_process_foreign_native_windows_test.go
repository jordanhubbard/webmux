//go:build windows && webmux_native_foreign_process

package recovery

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var nativeIsInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

var nativeLogonUser = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")
var nativeCreateWithToken = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateProcessWithTokenW")

type foreignFixtureCredential struct {
	User          string `json:"user"`
	Password      string `json:"password"`
	ReadableOwner bool   `json:"readable_owner"`
	LimitedQuery  bool   `json:"limited_query"`
}

func fixtureAccess(sid *windows.SID, access windows.ACCESS_MASK) windows.EXPLICIT_ACCESS {
	return windows.EXPLICIT_ACCESS{AccessPermissions: access, AccessMode: windows.SET_ACCESS, Inheritance: windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_USER, TrusteeValue: windows.TrusteeValueFromSID(sid)}}
}

// This fixture authenticates only a short-lived local test account created on a
// disposable hosted runner. It never enables debug privilege or runs cmd.exe:
// the foreign process remains suspended until exact-handle termination.
func suspendedForeignProcess(credential foreignFixtureCredential, job windows.Handle) (windows.Handle, error) {
	user, err := windows.UTF16PtrFromString(credential.User)
	if err != nil {
		return 0, err
	}
	password, err := windows.UTF16PtrFromString(credential.Password)
	if err != nil {
		return 0, err
	}
	domain, _ := windows.UTF16PtrFromString(".")
	var token windows.Token
	ok, _, failure := nativeLogonUser.Call(uintptr(unsafe.Pointer(user)), uintptr(unsafe.Pointer(domain)), uintptr(unsafe.Pointer(password)), 2, 0, uintptr(unsafe.Pointer(&token)))
	if ok == 0 {
		return 0, fmt.Errorf("fixture logon: %w", failure)
	}
	defer token.Close()
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return 0, err
	}
	foreign, err := token.GetTokenUser()
	if err != nil {
		return 0, err
	}
	if current.User.Sid.Equals(foreign.User.Sid) {
		return 0, errors.New("fixture did not change account")
	}
	// Permit only owner metadata to the observer; the authenticated test account's
	// original token ACL is otherwise retained. No observer impersonation occurs.
	descriptor, err := windows.GetSecurityInfo(windows.Handle(token), windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return 0, err
	}
	oldACL, _, err := descriptor.DACL()
	if err != nil {
		return 0, err
	}
	tokenACL, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{fixtureAccess(current.User.Sid, windows.TOKEN_QUERY)}, oldACL)
	if err != nil {
		return 0, err
	}
	if err = windows.SetSecurityInfo(windows.Handle(token), windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, tokenACL, nil); err != nil {
		return 0, err
	}
	directory := filepath.Join(os.Getenv("SystemRoot"), "System32")
	executable, err := windows.UTF16PtrFromString(filepath.Join(directory, "cmd.exe"))
	if err != nil {
		return 0, err
	}
	cwd, _ := windows.UTF16PtrFromString(directory)
	startup := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{}))}
	var process windows.ProcessInformation
	ok, _, failure = nativeCreateWithToken.Call(uintptr(token), 0, uintptr(unsafe.Pointer(executable)), 0, windows.CREATE_SUSPENDED|windows.CREATE_NO_WINDOW, 0, uintptr(unsafe.Pointer(cwd)), uintptr(unsafe.Pointer(&startup)), uintptr(unsafe.Pointer(&process)))
	if ok == 0 {
		return 0, fmt.Errorf("fixture suspended process: %w", failure)
	}
	windows.CloseHandle(process.Thread)
	keep := false
	defer func() {
		if !keep {
			windows.TerminateProcess(process.Process, 0)
			windows.WaitForSingleObject(process.Process, 5000)
			windows.CloseHandle(process.Process)
		}
	}()
	var member uint32
	if ok, _, _ := nativeIsInJob.Call(uintptr(process.Process), uintptr(job), uintptr(unsafe.Pointer(&member))); ok == 0 || member == 0 {
		return 0, errors.New("foreign process did not inherit fixture custody")
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return 0, err
	}
	queryAccess := windows.ACCESS_MASK(windows.PROCESS_QUERY_INFORMATION | windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE)
	if credential.LimitedQuery {
		queryAccess = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE
	}
	rootAccess := windows.ACCESS_MASK(0)
	if credential.ReadableOwner {
		rootAccess = queryAccess
	}
	processACL, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{
		fixtureAccess(current.User.Sid, rootAccess),
		fixtureAccess(foreign.User.Sid, windows.PROCESS_ALL_ACCESS), fixtureAccess(system, windows.PROCESS_ALL_ACCESS),
	}, nil)
	if err != nil {
		return 0, err
	}
	if err = windows.SetSecurityInfo(process.Process, windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, processACL, nil); err != nil {
		return 0, err
	}
	// Prove the real kernel boundary before any candidate observation.
	denied, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_DUP_HANDLE|windows.SYNCHRONIZE, false, process.ProcessId)
	if err == nil {
		windows.CloseHandle(denied)
		return 0, errors.New("fixture did not deny duplicate rights")
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return 0, errors.New("unexpected fixture refusal")
	}
	if credential.LimitedQuery {
		full, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.SYNCHRONIZE, false, process.ProcessId)
		if err == nil {
			windows.CloseHandle(full)
			return 0, errors.New("fixture did not deny full process query rights")
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return 0, errors.New("unexpected full process query refusal")
		}
	}
	probe, err := windows.OpenProcess(uint32(queryAccess), false, process.ProcessId)
	if credential.ReadableOwner {
		if err != nil {
			return 0, err
		}
		defer windows.CloseHandle(probe)
		owner, err := windowsProcessUser(probe)
		if err != nil || owner == current.User.Sid.String() {
			return 0, errors.New("fixture foreign owner is not readable")
		}
	} else {
		if err == nil {
			windows.CloseHandle(probe)
			return 0, errors.New("fixture did not deny owner query")
		}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return 0, errors.New("unexpected owner-query refusal")
		}
	}
	var basic windows.PROCESS_BASIC_INFORMATION
	var size uint32
	if err = windows.NtQueryInformationProcess(process.Process, windows.ProcessBasicInformation, unsafe.Pointer(&basic), uint32(unsafe.Sizeof(basic)), &size); err != nil {
		return 0, err
	}
	if size != uint32(unsafe.Sizeof(basic)) || basic.InheritedFromUniqueProcessId != uintptr(os.Getpid()) || !processAlive(process.Process) {
		return 0, errors.New("fixture parent/lifetime mismatch")
	}
	keep = true
	return process.Process, nil
}

func foreignFixtureRoot() (code int) {
	var credential foreignFixtureCredential
	if json.NewDecoder(io.LimitReader(os.Stdin, 4096)).Decode(&credential) != nil {
		return 2
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 2
	}
	defer func() {
		if code == 0 {
			var accounting struct {
				Times                             [4]int64
				Faults, Total, Active, Terminated uint32
			}
			if windows.QueryInformationJobObject(job, 1, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil) != nil || accounting.Active != 1 {
				code = 2
			}
			if code == 0 {
				limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
				if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
					code = 2
				}
			}
		}
		windows.CloseHandle(job)
	}()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return 2
	}
	if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		return 2
	}
	child := exec.Command(os.Args[0], "--codex-file-holder", os.Args[2])
	stdin, err := child.StdinPipe()
	if err != nil {
		return 2
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		return 2
	}
	if child.Start() != nil {
		return 2
	}
	normalStop := false
	defer func() {
		stdin.Close()
		if !normalStop {
			child.Process.Kill()
		}
		if err := child.Wait(); err != nil && normalStop {
			code = 2
		}
	}()
	childHandle, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION, false, uint32(child.Process.Pid))
	if err != nil {
		return 2
	}
	var childMember uint32
	ok, _, _ := nativeIsInJob.Call(uintptr(childHandle), uintptr(job), uintptr(unsafe.Pointer(&childMember)))
	windows.CloseHandle(childHandle)
	if ok == 0 || childMember == 0 {
		return 2
	}
	line, _ := bufio.NewReader(stdout).ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		return 2
	}
	foreign, err := suspendedForeignProcess(credential, job)
	if err != nil {
		fmt.Fprintf(os.Stderr, "foreign fixture initialization: %v\n", err)
		return 2
	}
	defer windows.CloseHandle(foreign)
	fmt.Println("ready")
	io.Copy(io.Discard, os.Stdin)
	if windows.TerminateProcess(foreign, 0) != nil {
		return 2
	}
	waited, err := windows.WaitForSingleObject(foreign, 5000)
	if err != nil || waited != uint32(windows.WAIT_OBJECT_0) {
		return 2
	}
	normalStop = true
	return 0
}

func init() {
	codexForeignFixtureHook = func() int {

		// Reduce only explicitly selected disposable fixture/observer children.
		// The driver and all original ownership fixtures retain their original
		// token; merely configuring the test account must not mutate them.
		foreignRoot := len(os.Args) == 3 && os.Args[1] == "--codex-file-tree-foreign"
		selectedWorker := len(os.Args) == 2 && os.Args[1] == CodexFilesHelper && os.Getenv("WEBMUX_TEST_FOREIGN_QUERY_ONLY") == "1"
		if foreignRoot || selectedWorker {
			if os.Getenv("WEBMUX_TEST_FOREIGN_QUERY_ONLY") != "1" {
				return 2
			}
			if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
				return 2
			}
			if err := removeFixtureDebugPrivilege(); err != nil {
				fmt.Fprintln(os.Stderr, "fixture debug boundary:", err)
				return 2
			}
		}
		if foreignRoot {
			return foreignFixtureRoot()
		}
		if selectedWorker {
			injectStaleToolhelpLink()
		}
		return -1
	}
}

func TestWindowsCodexVerifiedForeignDescendantDoesNotPoisonOwnedJournal(t *testing.T) {
	assertFixtureDriverPrivilege(t)
	t.Run("readable-owner", func(t *testing.T) { runForeignPermissionControl(t, true, false) })
	assertFixtureDriverPrivilege(t)
	t.Run("limited-query-owner", func(t *testing.T) { runForeignPermissionControl(t, true, true) })
	assertFixtureDriverPrivilege(t)
	t.Run("unreadable-owner", func(t *testing.T) { runForeignPermissionControl(t, false, false) })
	assertFixtureDriverPrivilege(t)
}

func runForeignPermissionControl(t *testing.T, readable, limitedQuery bool) {
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Fatal("permission fixture requires a disposable hosted runner")
	}
	credential := foreignFixtureCredential{
		User:          os.Getenv("WEBMUX_TEST_FOREIGN_USERNAME"),
		Password:      os.Getenv("WEBMUX_TEST_FOREIGN_PASSWORD"),
		ReadableOwner: readable,
		LimitedQuery:  limitedQuery,
	}
	if len(credential.User) != 15 || !strings.HasPrefix(credential.User, "wmq") || credential.Password == "" {
		t.Fatal("missing ephemeral fixture account")
	}
	t.Setenv("WEBMUX_TEST_FOREIGN_QUERY_ONLY", "1")
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", root)
	id := "01a1c268-92c8-7393-bfc3-e387e33d52b9"
	file := codexFixture(t, root, project, id)
	command := startForeignFixture(t, credential, file)
	trace := filepath.Join(t.TempDir(), "phase.json")
	t.Setenv("WEBMUX_TEST_CODEX_WORKER_TRACE", trace)
	observe, closer := newCodexProcessObserver(command.Process.Pid)
	if closer == nil {
		t.Fatal("fixture root could not be pinned")
	}
	defer closer.Close()
	got, _ := observe(project)
	if !readable {
		if got != "" {
			t.Fatal("unverifiable descendant produced an owned identity")
		}
		phase := codexWorkerPhase{}
		data := readForeignPhase(t, trace)
		_ = json.Unmarshal(data, &phase)
		if phase.Stage != "refused" || phase.Win32 != uint64(windows.ERROR_ACCESS_DENIED) || !processAlive(closer.(*codexProcessPin).handle) {
			t.Fatal("unverifiable owner was not refused while root stayed alive")
		}
		return
	}
	if got != id {
		phase := codexWorkerPhase{}
		data := readForeignPhase(t, trace)
		_ = json.Unmarshal(data, &phase)
		if len(data) > 1024 {
			t.Fatal("invalid worker phase")
		}
		pin := closer.(*codexProcessPin)
		created, creationErr := processCreated(pin.handle)
		t.Fatalf("verified foreign descendant poisoned owned journal: candidatePresent=%t rootAlive=%t rootCreationMatches=%t worker=%s operation=%s win32=%d ntstatus=%#x", got != "", processAlive(pin.handle), creationErr == nil && created == pin.identity.Created, phase.Stage, phase.Operation, phase.Win32, phase.NTStatus)
	}
}

// startForeignFixture starts a fixture tree whose owned holder keeps file open
// and whose suspended foreign-account child has the requested process DACL.
func startForeignFixture(t *testing.T, credential foreignFixtureCredential, file string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "--codex-file-tree-foreign", file)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		input.Close()
		if err := command.Wait(); err != nil {
			t.Error("fixture cleanup failed", err)
		}
	})
	if err = json.NewEncoder(input).Encode(credential); err != nil {
		t.Fatal("fixture credential pipe failed")
	}
	ready := make(chan string, 1)
	go func() { s, _ := bufio.NewReader(output).ReadString('\n'); ready <- s }()
	select {
	case s := <-ready:
		if strings.TrimSpace(s) != "ready" {
			t.Fatal("native permission fixture was not ready")
		}
	case <-time.After(5 * time.Second):
		command.Process.Kill()
		t.Fatal("native permission fixture readiness deadline")
	}
	return command
}

func readForeignPhase(t *testing.T, path string) []byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal("missing worker phase")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1025))
	if err != nil || len(data) > 1024 {
		t.Fatal("invalid worker phase")
	}
	return data
}

// This changes only an explicitly selected tagged child token. It never enables a privilege
// or modifies the runner service, account policy, or production observer.
func removeFixtureDebugPrivilege() error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	name, _ := windows.UTF16PtrFromString("SeDebugPrivilege")
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, name, &luid); err != nil {
		return err
	}
	privileges := windows.Tokenprivileges{PrivilegeCount: 1, Privileges: [1]windows.LUIDAndAttributes{{Luid: luid, Attributes: windows.SE_PRIVILEGE_REMOVED}}}
	if err := windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil && !errors.Is(err, windows.ERROR_NOT_ALL_ASSIGNED) {
		return err
	}
	data := make([]byte, 4096)
	var size uint32
	if err := windows.GetTokenInformation(token, windows.TokenPrivileges, &data[0], uint32(len(data)), &size); err != nil {
		return err
	}
	offset := uint32(unsafe.Offsetof(windows.Tokenprivileges{}.Privileges))
	if size < offset || size > uint32(len(data)) {
		return errors.New("invalid fixture privilege inventory")
	}
	actual := (*windows.Tokenprivileges)(unsafe.Pointer(&data[0]))
	if actual.PrivilegeCount > (size-offset)/uint32(unsafe.Sizeof(windows.LUIDAndAttributes{})) {
		return errors.New("invalid fixture privilege count")
	}
	for _, value := range actual.AllPrivileges() {
		if value.Luid == luid {
			return errors.New("fixture retained debug privilege")
		}
	}
	return nil
}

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
