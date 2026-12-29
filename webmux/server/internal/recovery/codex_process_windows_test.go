//go:build windows

package recovery

import (
	"bufio"
	"context"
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

	"golang.org/x/sys/windows"
)

// Set only by the explicitly tagged disposable native permission fixture.
var codexForeignFixtureHook func() int

func TestWindowsCodexRescansOnlyAClosedMetadataHandle(t *testing.T) {
	closedHandle := codexObservationFailure("duplicate-file-metadata", windows.ERROR_INVALID_HANDLE)
	deniedHandle := codexObservationFailure("duplicate-file-metadata", windows.ERROR_ACCESS_DENIED)
	incompleteScan := codexObservationFailure("descendant-handle-table", windows.ERROR_INVALID_HANDLE)
	root := codexProcessIdentity{PID: 123, Created: 456}
	for _, tc := range []struct {
		name      string
		first     error
		second    error
		wantError error
		wantScans int
	}{
		{"complete replacement snapshot", closedHandle, nil, nil, 2},
		{"second handle race still refuses", closedHandle, closedHandle, closedHandle, 2},
		{"access denied still refuses", deniedHandle, nil, deniedHandle, 1},
		{"unrelated invalid handle still refuses", incompleteScan, nil, incompleteScan, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scans := 0
			files, err := scanCodexFiles(root, func(identity codexProcessIdentity) ([]string, error) {
				if identity != root {
					t.Fatalf("scan changed root process identity: %+v", identity)
				}
				scans++
				if scans == 1 {
					return nil, tc.first
				}
				if tc.second != nil {
					return nil, tc.second
				}
				return []string{"replacement.jsonl"}, nil
			})
			if !errors.Is(err, tc.wantError) || scans != tc.wantScans {
				t.Fatalf("got %d scans with %v, want %d scans with %v", scans, err, tc.wantScans, tc.wantError)
			}
			if tc.wantError == nil && (len(files) != 1 || files[0] != "replacement.jsonl") {
				t.Fatalf("did not return complete replacement snapshot: %v", files)
			}
			if tc.wantError != nil && len(files) != 0 {
				t.Fatalf("refused scan returned paths: %v", files)
			}
		})
	}
}

func TestMain(m *testing.M) {
	if codexForeignFixtureHook != nil {
		if code := codexForeignFixtureHook(); code >= 0 {
			os.Exit(code)
		}
	}
	if len(os.Args) == 2 && os.Args[1] == CodexFilesHelper {
		trace := func(stage string, err error) {
			// Test-only, owned metadata receipt. Never include file paths,
			// contents, arguments, environment or an arbitrary error message.
			if target := os.Getenv("WEBMUX_TEST_CODEX_WORKER_TRACE"); target != "" {
				var win32 syscall.Errno
				var status windows.NTStatus
				errors.As(err, &win32)
				errors.As(err, &status)
				operation := ""
				var failure *codexObservationError
				if errors.As(err, &failure) {
					operation = failure.operation
				}
				data, _ := json.Marshal(codexWorkerPhase{stage, uint64(win32), uint32(status), operation})
				_ = os.WriteFile(target, data, 0600)
			}
			var earlier *codexEarlierBirth
			if errors.As(err, &earlier) {
				recordCodexBirthRefusal(earlier)
			}
		}
		// Retain bounded evidence when a stale Toolhelp parent link is excluded.
		if codexStaleParentExcluded == nil {
			codexStaleParentExcluded = recordCodexBirthRefusal
		}
		trace("started", nil)
		if err := RunCodexFilesHelper(); err != nil {
			trace("refused", err)
			os.Exit(1)
		}
		trace("returned", nil)
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == "--codex-file-worker-fixture" {
		switch os.Args[2] {
		case "timeout":
			time.Sleep(time.Minute)
		case "phase-timeout":
			traceCodexObservation(os.Stderr, codexWorkerHandleTable)
			traceCodexObservation(os.Stderr, codexWorkerFileName)
			fmt.Fprintln(os.Stderr, "untrusted helper stderr")
			time.Sleep(time.Minute)
		case "refusal":
			traceCodexObservation(os.Stderr, codexWorkerProcessIdentity)
			fmt.Fprint(os.Stderr, "\x1funtrusted 00000005 00000000\x1f")
			traceCodexRefusal(os.Stderr, codexObservationFailure("root-query-owner", windows.ERROR_ACCESS_DENIED))
			fmt.Fprintln(os.Stderr, "untrusted helper stderr")
			os.Exit(1)
		case "overflow":
			fmt.Print(strings.Repeat(" ", (64<<10)+1))
			fmt.Print(`{}`)
		case "partial":
			fmt.Print(`{"version":1,`)
		case "mismatch":
			fmt.Print(`{"version":1,"identity":{"pid":1,"created":1},"files":["unexpected.jsonl"]}`)
		}
		os.Exit(0)
	}
	if len(os.Args) >= 2 && os.Args[1] == "--codex-file-tree" {
		child := exec.Command(os.Args[0], append([]string{"--codex-file-holder"}, os.Args[2:]...)...)
		stdin, err := child.StdinPipe()
		if err != nil {
			os.Exit(2)
		}
		stdout, err := child.StdoutPipe()
		if err != nil {
			os.Exit(2)
		}
		if child.Start() != nil {
			os.Exit(2)
		}
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		if strings.TrimSpace(line) != "ready" {
			child.Process.Kill()
			child.Wait()
			os.Exit(2)
		}
		if err := writeCodexFixtureBirth(child.Process.Pid); err != nil {
			child.Process.Kill()
			child.Wait()
			os.Exit(2)
		}
		fmt.Println("ready")
		io.Copy(io.Discard, os.Stdin)
		stdin.Close()
		if child.Wait() != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	if len(os.Args) >= 2 && (os.Args[1] == "--codex-file-holder" || os.Args[1] == "--codex-file-holder-many") {
		var files []*os.File
		paths := os.Args[2:]
		if os.Args[1] == "--codex-file-holder-many" && len(paths) == 1 {
			path := paths[0]
			for len(paths) <= codexHandleLimit {
				paths = append(paths, path)
			}
		}
		for _, path := range paths {
			f, err := os.Open(path)
			if err != nil {
				os.Exit(2)
			}
			files = append(files, f)
		}
		fmt.Println("ready")
		io.Copy(io.Discard, os.Stdin)
		for _, f := range files {
			f.Close()
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

const codexFixtureBirthPath = "WEBMUX_TEST_CODEX_FIXTURE_BIRTH"
const codexBirthRefusalPath = "WEBMUX_TEST_CODEX_BIRTH_REFUSAL"

type codexFixtureBirth struct {
	ChildPID      uint32
	ChildCreated  uint64
	ParentCreated uint64
}

type codexBirthRefusalReceipt struct {
	WorkerChildKnown         bool
	WorkerMatchedFixturePID  bool
	WorkerMatchedChildBirth  bool
	WorkerMatchedParentBirth bool
	FixtureEarlier           bool
	EarlierBy100NS           uint64
}

func writeCodexFixtureBirth(pid int) error {
	target := os.Getenv(codexFixtureBirthPath)
	if target == "" {
		return nil
	}
	child, err := pinCodexProcess(pid)
	if err != nil {
		return err
	}
	defer child.Close()
	parent, err := processCreated(windows.CurrentProcess())
	if err != nil {
		return err
	}
	value := codexFixtureBirth{
		ChildPID: child.identity.PID, ChildCreated: child.identity.Created, ParentCreated: parent,
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(target, data, 0600)
}

func readCodexBirthReceipt(path string, value any) error {
	input, err := os.Open(path)
	if err != nil {
		return err
	}
	defer input.Close()
	decoder := json.NewDecoder(io.LimitReader(input, 1025))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid birth receipt")
	}
	return nil
}

func recordCodexBirthRefusal(earlier *codexEarlierBirth) {
	target := os.Getenv(codexBirthRefusalPath)
	if target == "" {
		return
	}
	var fixture codexFixtureBirth
	if err := readCodexBirthReceipt(os.Getenv(codexFixtureBirthPath), &fixture); err != nil {
		return
	}
	receipt := codexBirthRefusalReceipt{
		WorkerChildKnown:         earlier.pid != 0,
		WorkerMatchedFixturePID:  earlier.pid == fixture.ChildPID,
		WorkerMatchedChildBirth:  earlier.created == fixture.ChildCreated,
		WorkerMatchedParentBirth: earlier.parentCreated == fixture.ParentCreated,
		FixtureEarlier:           fixture.ChildCreated < fixture.ParentCreated,
		EarlierBy100NS:           earlier.parentCreated - earlier.created,
	}
	data, err := json.Marshal(receipt)
	if err == nil {
		_ = os.WriteFile(target, data, 0600)
	}
}

type codexWorkerPhase struct {
	Stage     string `json:"stage"`
	Win32     uint64 `json:"win32"`
	NTStatus  uint32 `json:"ntstatus"`
	Operation string `json:"operation,omitempty"`
}

func codexHolder(t *testing.T, paths ...string) (*exec.Cmd, func()) {
	t.Helper()
	return codexHolderMode(t, "--codex-file-holder", paths...)
}

func codexHolderMode(t *testing.T, mode string, paths ...string) (*exec.Cmd, func()) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, append([]string{mode}, paths...)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(stdout).ReadString('\n'); ready <- line }()
	select {
	case line := <-ready:
		if strings.TrimSpace(line) != "ready" {
			t.Fatal("holder not ready", line)
		}
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		t.Fatal("holder startup timeout")
	}
	return cmd, func() { stdin.Close() }
}

func codexFixture(t *testing.T, root, project, id string) string {
	t.Helper()
	dir := filepath.Join(root, "sessions", "dated")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-"+id+".jsonl")
	data, _ := json.Marshal(map[string]any{"type": "session_meta", "payload": map[string]string{"id": id, "cwd": project}})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWindowsCodexOwnedJournal(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", root)
	t.Setenv(codexObservationDiagnostics, "1")
	id := "01a1c268-92c8-7393-bfc3-e387e33d52b9"
	file := codexFixture(t, root, project, id)
	// A newer, closed journal in the same directory must never be selected.
	codexFixture(t, root, project, "01a1c383-71b0-7631-99d9-e0e5eb52a7a8")
	cmd, _ := codexHolder(t, file)
	observe, closer := newCodexProcessObserver(cmd.Process.Pid)
	if closer == nil {
		t.Fatal("could not pin fixture")
	}
	defer closer.Close()
	pin := closer.(*codexProcessPin)
	files, scanErr := windowsCodexFiles(pin.identity, nil)
	if scanErr != nil {
		t.Fatalf("direct metadata scan: %v", scanErr)
	}
	t.Logf("direct metadata paths: %q; helper paths: %q", files, pin.files())
	got, path := observe(project)
	if got != id || !sameDirectory(filepath.Dir(path), filepath.Dir(file)) {
		t.Fatalf("owned journal = %q %q, want %q", got, path, id)
	}
	if got, _ := observe(t.TempDir()); got != "" {
		t.Fatal("wrong project accepted", got)
	}
}

func TestWindowsCodexRejectsAmbiguousOrForeignProfile(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", root)
	first := codexFixture(t, root, project, "01a1c268-92c8-7393-bfc3-e387e33d52b9")
	second := codexFixture(t, root, project, "01a1c383-71b0-7631-99d9-e0e5eb52a7a8")
	foreign := codexFixture(t, t.TempDir(), project, "01a1c383-71b0-7631-99d9-e0e5eb52a7a8")
	for name, paths := range map[string][]string{"ambiguous": {first, second}, "foreign-profile": {foreign}} {
		t.Run(name, func(t *testing.T) {
			cmd, _ := codexHolder(t, paths...)
			observe, closer := newCodexProcessObserver(cmd.Process.Pid)
			if closer == nil {
				t.Fatal("could not pin fixture")
			}
			defer closer.Close()
			if id, _ := observe(project); id != "" {
				t.Fatal("unowned/ambiguous identity", id)
			}
		})
	}
}

func TestWindowsCodexRejectsStaleCreationAndExitedProcess(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", root)
	file := codexFixture(t, root, project, "01a1c268-92c8-7393-bfc3-e387e33d52b9")
	cmd, stop := codexHolder(t, file)
	pin, err := pinCodexProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	for _, stale := range []struct {
		created uint64
		phase   string
	}{
		{pin.identity.Created + 1, "root-query-earlier-birth"},
		{pin.identity.Created - 1, "root-query-changed-birth"},
	} {
		identity := pin.identity
		identity.Created = stale.created
		files, err := windowsCodexFiles(identity, nil)
		var failure *codexObservationError
		if len(files) != 0 || !errors.As(err, &failure) || failure.operation != stale.phase {
			t.Fatalf("stale lifetime: got %d paths and %v, want %s", len(files), err, stale.phase)
		}
	}
	stop()
	// The test owns this exact process and waits for its signaled handle; no PID
	// lookup or process-name kill is used for cleanup.
	if _, err := windows.WaitForSingleObject(pin.handle, 5000); err != nil {
		t.Fatal(err)
	}
	if files := pin.files(); len(files) != 0 {
		t.Fatal("exited owner accepted", files)
	}

}

func TestWindowsCodexMetadataDuplicateCannotReadOrWriteData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-fixture")
	if err := os.WriteFile(path, []byte("canary"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	rows, err := codexHandles(windows.CurrentProcess())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Value == file.Fd() {
			duplicate, err := duplicateCodexMetadataHandle(windows.CurrentProcess(), row)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(duplicate)
			var n uint32
			if err := windows.ReadFile(duplicate, make([]byte, 1), &n, nil); err != windows.ERROR_ACCESS_DENIED {
				t.Fatalf("metadata duplicate read: %v", err)
			}
			if err := windows.WriteFile(duplicate, []byte("X"), &n, nil); err != windows.ERROR_ACCESS_DENIED {
				t.Fatalf("metadata duplicate write: %v", err)
			}
			if got, err := codexHandlePath(windows.CurrentProcess(), row, nil); err != nil || got == "" {
				t.Fatal("metadata query failed", got, err)
			}
			return
		}
	}
	t.Fatal("fixture handle not found")
}

func TestWindowsCodexWorkerDeadlineAndInvalidResults(t *testing.T) {
	pin, err := pinCodexProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"timeout", "overflow", "partial", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			started := time.Now()
			if files := pin.filesCommand(ctx, executable, "--codex-file-worker-fixture", mode); len(files) != 0 {
				t.Fatal("invalid metadata accepted", files)
			}
			if time.Since(started) > 3*time.Second {
				t.Fatal("worker deadline was not enforced")
			}
			if !processAlive(pin.handle) {
				t.Fatal("worker cleanup killed target")
			}
		})
	}
}

func TestWindowsCodexWorkerDeadlineReportsLastPhase(t *testing.T) {
	t.Setenv(codexObservationDiagnostics, "1")
	pin, err := pinCodexProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.CreateTemp(t.TempDir(), "journal-worker")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	stderr := os.Stderr
	os.Stderr = log
	defer func() { os.Stderr = stderr }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if files := pin.filesCommand(ctx, executable, "--codex-file-worker-fixture", "phase-timeout"); len(files) != 0 {
		t.Fatal("timed-out worker supplied file evidence")
	}
	if !processAlive(pin.handle) {
		t.Fatal("worker cleanup killed target")
	}
	if _, err := log.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "Codex journal observation failed: phase=file-name deadline=true elapsed_ms=") ||
		strings.Contains(string(data), "untrusted helper stderr") {
		t.Fatalf("wrong bounded diagnostic: %q", data)
	}
}

func TestWindowsCodexWorkerRefusalReportsOperation(t *testing.T) {
	t.Setenv(codexObservationDiagnostics, "1")
	pin, err := pinCodexProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.CreateTemp(t.TempDir(), "journal-worker")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	stderr := os.Stderr
	os.Stderr = log
	defer func() { os.Stderr = stderr }()
	if files := pin.filesCommand(t.Context(), executable, "--codex-file-worker-fixture", "refusal"); len(files) != 0 {
		t.Fatal("refused worker supplied file evidence")
	}
	if _, err := log.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "Codex journal observation failed: phase=process-identity refusal=root-query-owner win32=5 ntstatus=0x0 deadline=false elapsed_ms=") ||
		strings.Contains(string(data), "untrusted") {
		t.Fatalf("wrong bounded refusal diagnostic: %q", data)
	}
}

func TestWindowsCodexHelperRequestRefusalIsLabeled(t *testing.T) {
	for _, input := range []string{"", "{}", `{"pid":1,"created":1}{}`, `{"pid":1,"created":1,"extra":1}`} {
		_, err := codexFilesHelperResult(strings.NewReader(input), nil)
		var failure *codexObservationError
		if !errors.As(err, &failure) || failure.operation != "request" || !errors.Is(err, errCodexObservation) {
			t.Fatalf("request %q: %v", input, err)
		}
	}
}

func TestWindowsCodexDescendantAndHandleBound(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", root)
	id := "01a1c268-92c8-7393-bfc3-e387e33d52b9"
	file := codexFixture(t, root, project, id)
	t.Run("descendant", func(t *testing.T) {
		receipts := t.TempDir()
		birthFile := filepath.Join(receipts, "fixture-birth.json")
		refusalFile := filepath.Join(receipts, "birth-refusal.json")
		t.Setenv(codexFixtureBirthPath, birthFile)
		t.Setenv(codexBirthRefusalPath, refusalFile)
		cmd, _ := codexHolderMode(t, "--codex-file-tree", file)
		var fixture codexFixtureBirth
		if err := readCodexBirthReceipt(birthFile, &fixture); err != nil {
			t.Fatal(err)
		}
		t.Logf("fixture child birth precedes root birth: %t", fixture.ChildCreated < fixture.ParentCreated)
		traceFile := filepath.Join(receipts, "worker-phase.json")
		t.Setenv("WEBMUX_TEST_CODEX_WORKER_TRACE", traceFile)
		observe, closer := newCodexProcessObserver(cmd.Process.Pid)
		if closer == nil {
			t.Fatal("could not pin tree")
		}
		defer closer.Close()
		if got, _ := observe(project); got != id {
			phase := codexWorkerPhase{Stage: "no-receipt"}
			if input, err := os.Open(traceFile); err == nil {
				data, readErr := io.ReadAll(io.LimitReader(input, 1025))
				input.Close()
				var candidate codexWorkerPhase
				if readErr == nil && len(data) <= 1024 && json.Unmarshal(data, &candidate) == nil {
					switch candidate.Stage {
					case "started", "refused", "returned":
						switch candidate.Operation {
						case "root-query-parent", "descendant-query-parent", "open-root-query", "open-descendant-query",
							"root-query-identity", "descendant-query-identity",
							"root-query-times", "descendant-query-times", "root-query-wait", "descendant-query-wait",
							"root-query-exited", "descendant-query-exited", "root-query-earlier-birth", "descendant-query-earlier-birth",
							"root-query-changed-birth", "root-query-owner", "descendant-query-owner",
							"", "sessions-root", "file-object-type", "current-process-user", "process-snapshot", "process-enumeration",
							"open-root-process", "open-descendant-process", "root-process-user", "descendant-process-user", "root-handle-table",
							"descendant-handle-table", "duplicate-file-metadata", "file-handle-type", "disk-handle-name":
							phase = candidate
						}
					}
				}
			}
			pinned, ok := closer.(*codexProcessPin)
			alive, sameCreation := false, false
			if ok {
				alive = processAlive(pinned.handle)
				created, err := processCreated(pinned.handle)
				sameCreation = err == nil && created == pinned.identity.Created
			}
			var birthRefusal codexBirthRefusalReceipt
			if err := readCodexBirthReceipt(refusalFile, &birthRefusal); err == nil {
				t.Logf("descendant birth refusal: %+v", birthRefusal)
			}
			t.Fatalf("descendant ownership unavailable: candidatePresent=%t rootAlive=%t rootCreationMatches=%t worker=%s operation=%s win32=%d ntstatus=%#x",
				got != "", alive, sameCreation, phase.Stage, phase.Operation, phase.Win32, phase.NTStatus)
		}
		var excluded codexBirthRefusalReceipt
		if err := readCodexBirthReceipt(refusalFile, &excluded); err == nil {
			// #837 attribution: an earlier-born Toolhelp child of the root was
			// excluded as a stale parent link. It must never be the fixture child.
			t.Logf("stale Toolhelp parent link excluded: %+v", excluded)
			if excluded.WorkerMatchedFixturePID {
				t.Fatal("fixture descendant was excluded as a stale parent link")
			}
		}
	})
	t.Run("handle-bound", func(t *testing.T) {
		cmd, _ := codexHolderMode(t, "--codex-file-holder-many", file)
		pin, err := pinCodexProcess(cmd.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		defer pin.Close()
		if files, err := windowsCodexFiles(pin.identity, nil); err == nil || len(files) > 0 {
			t.Fatal("partial handle scan accepted", files, err)
		}
	})
}

func TestWindowsCodexInvalidFileHandleFailsClosed(t *testing.T) {
	if kind, err := codexFileType(windows.InvalidHandle); err == nil {
		t.Fatal("invalid file handle accepted", kind)
	}
}

func TestCodexObservationErrorPreservesNativeIdentity(t *testing.T) {
	err := codexObservationFailure("open-owned-process", windows.ERROR_ACCESS_DENIED)
	var native syscall.Errno
	var phase *codexObservationError
	if !errors.As(err, &native) || native != windows.ERROR_ACCESS_DENIED || !errors.As(err, &phase) || phase.operation != "open-owned-process" {
		t.Fatal("native phase identity lost")
	}
}

// #837: Toolhelp's parent PID can name a live process that reused an exited
// parent's PID. Such a stale child was born before the pinned parent. The scan
// previously refused at descendant-query-earlier-birth (Win32 0, NTSTATUS 0).
func TestWindowsCodexStaleToolhelpParentDoesNotPoisonOwnedJournal(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", root)
	id := "01a1c268-92c8-7393-bfc3-e387e33d52b9"
	file := codexFixture(t, root, project, id)
	// The earlier-born same-user process holds a different journal that must
	// never be attributed to the pinned tree.
	decoy, err := os.Open(codexFixture(t, root, project, "01a1c268-92c8-7393-bfc3-e387e33d52ba"))
	if err != nil {
		t.Fatal(err)
	}
	defer decoy.Close()
	cmd, _ := codexHolderMode(t, "--codex-file-tree", file)
	pin, err := pinCodexProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Close()
	driver := uint32(os.Getpid())

	// Prove the injected link reproduces the historical guard signature.
	probe, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, driver)
	if err != nil {
		t.Fatal(err)
	}
	_, err = queryCodexProcessBirth(probe, "descendant", pin.identity.Created, false)
	windows.CloseHandle(probe)
	var failure *codexObservationError
	var native syscall.Errno
	var status windows.NTStatus
	if !errors.As(err, &failure) || failure.operation != "descendant-query-earlier-birth" || errors.As(err, &native) || errors.As(err, &status) {
		t.Fatalf("stale link did not reproduce the #837 guard signature: %v", err)
	}

	if created, ok := codexSnapshotBirth(driver); !ok || created == 0 {
		t.Fatal("system snapshot did not report the driver's creation time")
	} else if pinned, err := processCreated(windows.CurrentProcess()); err != nil || created != pinned {
		t.Fatalf("system snapshot birth %d differs from process birth %d (%v)", created, pinned, err)
	}
	if _, ok := codexSnapshotBirth(0xfffffffc); ok {
		t.Fatal("absent PID reported a creation time")
	}

	snapshot := codexProcessChildren
	t.Cleanup(func() { codexProcessChildren, codexStaleParentExcluded = snapshot, nil })
	inject := func(stale uint32) {
		codexProcessChildren = func() (map[uint32][]uint32, error) {
			children, err := snapshot()
			if err == nil {
				children[pin.identity.PID] = append([]uint32{stale}, children[pin.identity.PID]...)
			}
			return children, err
		}
	}
	t.Run("earlier-born-excluded", func(t *testing.T) {
		inject(driver)
		var excluded []uint32
		codexStaleParentExcluded = func(e *codexEarlierBirth) { excluded = append(excluded, e.pid) }
		files, err := windowsCodexFiles(pin.identity, nil)
		if err != nil || len(files) != 1 || !strings.EqualFold(filepath.Base(files[0]), "rollout-"+id+".jsonl") {
			t.Fatalf("stale parent link poisoned owned journal: files=%v err=%v", files, err)
		}
		if len(excluded) != 1 || excluded[0] != driver {
			t.Fatalf("stale link exclusion not observed: %v", excluded)
		}
	})
	t.Run("later-born-unrelated-refused", func(t *testing.T) {
		// A process born after the root but not its child is not provably
		// stale; the existing parent verification must still refuse the scan.
		other, _ := codexHolder(t)
		inject(uint32(other.Process.Pid))
		codexStaleParentExcluded = nil
		files, err := windowsCodexFiles(pin.identity, nil)
		var failure *codexObservationError
		if len(files) != 0 || !errors.As(err, &failure) || failure.operation != "descendant-query-parent" {
			t.Fatalf("unrelated later process accepted: files=%v err=%v", files, err)
		}
	})
}
