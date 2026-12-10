package nativeprovider_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/jordanhubbard/webmux/server/internal/nativeprovider"
	"github.com/jordanhubbard/webmux/server/internal/screenstate"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
	"golang.org/x/sys/windows"
	"tuios.dev/vt"
)

func fixtureFrame(value any) []byte {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	out := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	copy(out[4:], data)
	return out
}
func readFixtureFrame(r io.Reader, value any) error {
	var h [4]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n > 256<<10 {
		return fmt.Errorf("oversized fixture frame")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, value)
}

type controllerReply struct {
	Identity nativeprovider.Identity
	Error    string
}

func TestNativeProviderHelper(t *testing.T) {
	if os.Getenv("WEBMUX_TEST_NATIVE_PROVIDER_HELPER") != "1" {
		return
	}
	mode := os.Args[len(os.Args)-1]
	if mode == "--native-provider-bootstrap" || mode == "--native-provider-owner" {
		if mode == "--native-provider-bootstrap" {
			switch os.Getenv("WEBMUX_TEST_PROVIDER_BOOTSTRAP_JOB") {
			case "permitted":
				enterFixtureJob(true)
			case "restrictive":
				enterFixtureJob(false)
			}
		}
		if mode == "--native-provider-bootstrap" && os.Getenv("WEBMUX_TEST_SECURITY_REPLY") != "" {
			if os.Getenv("WEBMUX_TEST_SECURITY_REPLY_WITH_OWNER") == "1" {
				if err := terminal.RunNativeProviderHelper(context.Background(), mode, os.Stdin, io.Discard); err != nil {
					os.Exit(2)
				}
			}
			code := int(windows.ERROR_VIRUS_INFECTED)
			if os.Getenv("WEBMUX_TEST_SECURITY_REPLY") == "unrecognized" {
				code = int(windows.ERROR_ACCESS_DENIED)
			}
			_, _ = os.Stdout.Write(fixtureFrame(map[string]any{"kind": "ready", "code": code, "error": "secret launch credentials"}))
			os.Exit(0)
		}
		var output io.Writer = os.Stdout
		if mode == "--native-provider-bootstrap" && os.Getenv("WEBMUX_TEST_DROP_PROVIDER_REPLY") == "1" {
			output = io.Discard
		}
		if err := terminal.RunNativeProviderHelper(context.Background(), mode, os.Stdin, output); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	if mode != "--fixture-controller" && mode != "--fixture-restrictive-controller" {
		return
	}
	var cfg nativeprovider.Config
	if err := readFixtureFrame(os.Stdin, &cfg); err != nil {
		os.Exit(3)
	}
	enterFixtureJob(mode == "--fixture-controller")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	i, _, err := nativeprovider.Ensure(ctx, cfg)
	reply := controllerReply{Identity: i}
	if err != nil {
		reply.Error = err.Error()
	}
	_, _ = os.Stdout.Write(fixtureFrame(reply))
	if mode == "--fixture-restrictive-controller" {
		os.Exit(0)
	}
	for {
		time.Sleep(time.Second)
	}
}

func enterFixtureJob(breakaway bool) {
	// Only this disposable subprocess joins the test job. Its handle is left
	// open until process exit, which must kill members that did not break away.
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		os.Exit(4)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if breakaway {
		limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		os.Exit(5)
	}
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		os.Exit(6)
	}
}

func permitBreakaway(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "cmd.exe", "/d", "/c", "exit", "0")
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB}
	if err := c.Run(); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Skip("outer runner job forbids independent provider processes; restrictive-job refusal is tested separately")
		}
		t.Fatal(err)
	}
}

func randomHex() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func config(t *testing.T) (nativeprovider.Config, string) {
	t.Helper()
	t.Setenv("WEBMUX_TEST_NATIVE_PROVIDER_HELPER", "1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("Node is required for real ConPTY provider qualification")
	}
	base := t.TempDir()
	counter := filepath.Join(base, "starts.log")
	script := filepath.Join(base, "job.cjs")
	if err := os.WriteFile(script, []byte(`const fs=require('fs');
fs.appendFileSync(process.argv[2],process.pid+'\n');
process.stdin.setRawMode(true);process.stdin.resume();
process.stdin.on('data',d=>process.stdout.write('INPUT:'+d.toString('hex')+';'));
let pending='';process.stdin.on('data',d=>{pending=(pending+d.toString()).slice(-256);if(pending.includes('SIZE?')){pending='';process.stdout.write('SIZE:'+process.stdout.getWindowSize().join('x')+';');}});
process.stdout.write('JOB_READY:'+process.pid+';');
`), 0600); err != nil {
		t.Fatal(err)
	}
	x := randomHex()
	session := x[:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:]
	c := nativeprovider.Config{Root: filepath.Join(base, "native-providers", session), Session: session, Key: randomHex(), Executable: self, DriverArgs: []string{"-test.run=^TestNativeProviderHelper$", "--"}, Launch: nativeprovider.Launch{Program: node, Args: []string{script, counter}, Directory: base, Environment: os.Environ(), Cols: 100, Rows: 30}}
	t.Logf("provider_fixture_root=%s", c.Root)
	// Cover a lost readiness response before the normal owner cleanup can be
	// registered. This reads only the test's fresh private identity directory.
	t.Cleanup(func() {
		data, err := os.ReadFile(filepath.Join(c.Root, "identity.json"))
		if err != nil {
			return
		}
		var saved struct{ Identity nativeprovider.Identity }
		if json.Unmarshal(data, &saved) != nil || saved.Identity.Session != c.Session {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := nativeprovider.Probe(ctx, saved.Identity, c.Key); err == nil {
			_ = nativeprovider.Stop(ctx, saved.Identity, c.Key)
		}
		h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(saved.Identity.OwnerPID))
		if err == nil {
			defer windows.CloseHandle(h)
			if status, _ := windows.WaitForSingleObject(h, 10000); status != windows.WAIT_OBJECT_0 {
				t.Error("partially started fixture owner did not exit")
			}
		}
	})
	return c, counter
}

func ensure(t *testing.T, c nativeprovider.Config) nativeprovider.Identity {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	i, _, err := nativeprovider.Ensure(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func processHandle(t *testing.T, pid int) windows.Handle {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(h) })
	return h
}
func awaitExit(t *testing.T, h windows.Handle) {
	t.Helper()
	status, err := windows.WaitForSingleObject(h, 10000)
	if err != nil || status != windows.WAIT_OBJECT_0 {
		t.Fatalf("owned fixture did not exit: %d, %v", status, err)
	}
}

func cleanupOwner(t *testing.T, c nativeprovider.Config, i nativeprovider.Identity) {
	t.Helper()
	h := processHandle(t, i.OwnerPID)
	t.Cleanup(func() {
		status, _ := windows.WaitForSingleObject(h, 0)
		if status == windows.WAIT_OBJECT_0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = nativeprovider.Stop(ctx, i, c.Key)
		cancel()
		if status, _ := windows.WaitForSingleObject(h, 10000); status != windows.WAIT_OBJECT_0 {
			_ = windows.TerminateProcess(h, 1)
			_, _ = windows.WaitForSingleObject(h, 10000)
			t.Error("owned provider required forced fixture cleanup")
		}
	})
}

type capture struct {
	sync.Mutex
	data strings.Builder
}

func (c *capture) Write(b []byte) (int, error) { c.Lock(); defer c.Unlock(); return c.data.Write(b) }
func (c *capture) text() string                { c.Lock(); defer c.Unlock(); return c.data.String() }
func attach(t *testing.T, c nativeprovider.Config, i nativeprovider.Identity) (*nativeprovider.Client, *capture) {
	return attachProfile(t, c, i, screenstate.XtermUnderlineRendererProfile)
}
func attachProfile(t *testing.T, c nativeprovider.Config, i nativeprovider.Identity, renderer string) (*nativeprovider.Client, *capture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := nativeprovider.AttachWithProfile(ctx, i, c.Key, 100, 30, renderer)
	if err != nil {
		t.Fatal(err)
	}
	out := &capture{}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(out, p); close(done) }()
	t.Cleanup(func() {
		_ = p.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("viewer drain did not stop")
		}
	})
	return p, out
}
func expect(t *testing.T, out *capture, text string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for !strings.Contains(out.text(), text) {
		if time.Now().After(deadline) {
			t.Fatalf("missing %q in provider output: %q", text, out.text())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func starts(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Fields(string(b)))
}

func expectInput(t *testing.T, out *capture, want string) {
	t.Helper()
	expected := hex.EncodeToString([]byte(want))
	deadline := time.Now().Add(8 * time.Second)
	for {
		var joined strings.Builder
		for _, m := range regexp.MustCompile(`INPUT:([0-9a-f]+);`).FindAllStringSubmatch(out.text(), -1) {
			joined.WriteString(m[1])
		}
		if strings.Contains(joined.String(), expected) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("native input %q did not arrive: %q", want, out.text())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The controller's working directory stands in for a WinSW installation.
// A detached owner and its console must leave that directory removable while
// the original terminal remains live in its separate project directory.
func TestDetachedProviderDoesNotHoldControllerDirectory(t *testing.T) {
	permitBreakaway(t)
	c, counter := config(t)
	install := t.TempDir()
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(install)
	identity := ensure(t, c)
	cleanupOwner(t, c, identity)
	if err := os.Chdir(originalDir); err != nil {
		t.Fatal(err)
	}

	viewer, output := attach(t, c, identity)
	expect(t, output, "JOB_READY:")
	if err := os.Remove(install); err != nil {
		t.Fatalf("detached provider holds the controller directory: %v", err)
	}
	const input = "directory-removed"
	if _, err := viewer.Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	expectInput(t, output, input)
	if got := starts(t, counter); got != 1 {
		t.Fatalf("terminal started %d times, want 1", got)
	}
}

func TestStopAcknowledgementDoesNotConfirmOwnerExit(t *testing.T) {
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	i := nativeprovider.Identity{Session: randomHex(), Instance: randomHex(), Endpoint: listener.Addr().String(), OwnerPID: os.Getpid()}
	key := randomHex()
	handshake := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			handshake <- err
			return
		}
		defer connection.Close()
		var request struct{ Kind, Key, Instance string }
		if err := readFixtureFrame(connection, &request); err != nil {
			handshake <- err
			return
		}
		if request.Kind != "stop" || request.Key != key || request.Instance != i.Instance {
			handshake <- errors.New("wrong stop request")
			return
		}
		if _, err := connection.Write(fixtureFrame(map[string]any{"kind": "stopping", "identity": i})); err != nil {
			handshake <- err
			return
		}
		// Client closure proves it received the acknowledgement. This fixture
		// deliberately leaves its owner (the test process) alive afterward.
		_, err = io.Copy(io.Discard, connection)
		handshake <- err
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- nativeprovider.Stop(ctx, i, key) }()
	select {
	case err := <-handshake:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stop acknowledgement handshake did not finish")
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("live owner was reported stopped: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("unconfirmed stop ignored cancellation")
	}
}

func TestNativeStopConfirmsOwnerAndJobExit(t *testing.T) {
	permitBreakaway(t)
	c, counter := config(t)
	script := c.Launch.Args[0]
	source, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	// The actual ConPTY job contains both the root and a child, so merely
	// closing a viewer or terminating the root cannot satisfy this check.
	source = append(source, []byte("\nconst child=require('child_process').spawn(process.execPath,['-e','setInterval(()=>{},1000)'],{stdio:'ignore'});fs.appendFileSync(process.argv[2],child.pid+'\\n');\n")...)
	if err := os.WriteFile(script, source, 0600); err != nil {
		t.Fatal(err)
	}
	i := ensure(t, c)
	cleanupOwner(t, c, i)
	deadline := time.Now().Add(5 * time.Second)
	var pids []string
	for {
		data, _ := os.ReadFile(counter)
		pids = strings.Fields(string(data))
		if len(pids) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("root and child did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	owner := processHandle(t, i.OwnerPID)
	var childPID int
	if _, err := fmt.Sscan(pids[1], &childPID); err != nil {
		t.Fatal(err)
	}
	root, child := processHandle(t, i.RootPID), processHandle(t, childPID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := nativeprovider.Stop(ctx, i, c.Key); err != nil {
		t.Fatal(err)
	}
	for _, h := range []windows.Handle{owner, root, child} {
		if status, err := windows.WaitForSingleObject(h, 0); err != nil || status != windows.WAIT_OBJECT_0 {
			t.Fatalf("stop returned before owned process exited: %d %v", status, err)
		}
	}
}

func TestNativeProviderConcurrentCreationLostReplyAndUncertainState(t *testing.T) {
	permitBreakaway(t)
	c, counter := config(t)
	t.Setenv("WEBMUX_TEST_DROP_PROVIDER_REPLY", "1")
	var group sync.WaitGroup
	results := make(chan nativeprovider.Identity, 5)
	failures := make(chan error, 5)
	for n := 0; n < 5; n++ {
		group.Add(1)
		go func() {
			defer group.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			i, _, err := nativeprovider.Ensure(ctx, c)
			if err != nil {
				failures <- err
			} else {
				results <- i
			}
		}()
	}
	group.Wait()
	close(results)
	close(failures)
	var original nativeprovider.Identity
	for i := range results {
		if original.Instance == "" {
			original = i
			cleanupOwner(t, c, i)
		} else if i.Instance != original.Instance || i.RootPID != original.RootPID {
			t.Fatal("concurrent creation duplicated the ConPTY job")
		}
	}
	for err := range failures {
		t.Error(err)
	}
	if original.Instance == "" {
		t.Fatal("no owner was created")
	}
	p, out := attach(t, c, original)
	expect(t, out, fmt.Sprintf("JOB_READY:%d;", original.RootPID))
	t.Logf("provider_lifecycle=created owner=%d root=%d instance=%s", original.OwnerPID, original.RootPID, original.Instance)
	if err := p.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	resizeDeadline := time.Now().Add(8 * time.Second)
	for !strings.Contains(out.text(), "SIZE:120x40;") {
		if _, err := p.Write([]byte("SIZE?")); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(resizeDeadline) {
			t.Fatalf("resize did not reach the real child console: %s", out.text())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if starts(t, counter) != 1 {
		t.Fatal("lost startup reply started more than one job")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := nativeprovider.Probe(ctx, original, randomHex()); err == nil {
		t.Fatal("provider accepted another key")
	}
	if _, err := p.Write([]byte("before-detach")); err != nil {
		t.Fatal(err)
	}
	expectInput(t, out, "before-detach")
	_ = p.Close()
	i := ensure(t, c)
	if i.Instance != original.Instance || i.RootPID != original.RootPID {
		t.Fatal("viewer detach replaced the job")
	}
	_, out2 := attach(t, c, i)
	expect(t, out2, fmt.Sprintf("JOB_READY:%d;", i.RootPID))
	path := filepath.Join(c.Root, "identity.json")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(saved, []byte(c.Key)) || bytes.Contains(saved, []byte("Environment")) {
		t.Fatal("credentials/launch environment were persisted")
	}
	// The lifetime mutex, not a timeout or cache file, authorizes creation.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	short, cancelShort := context.WithTimeout(context.Background(), time.Second)
	_, _, err = nativeprovider.Ensure(short, c)
	cancelShort()
	if err == nil {
		t.Fatal("missing identity record authorized a second owner")
	}
	if _, err := nativeprovider.Probe(ctx, original, c.Key); err != nil {
		t.Fatal("missing record killed the surviving job", err)
	}
	if err := os.WriteFile(path, saved, 0600); err != nil {
		t.Fatal(err)
	}
	var altered map[string]any
	if err := json.Unmarshal(saved, &altered); err != nil {
		t.Fatal(err)
	}
	altered["identity"].(map[string]any)["endpoint"] = filepath.Join(c.Root, "absent.sock")
	data, _ := json.Marshal(altered)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	short, cancelShort = context.WithTimeout(context.Background(), time.Second)
	_, _, err = nativeprovider.Ensure(short, c)
	cancelShort()
	if err == nil {
		t.Fatal("unreachable identity endpoint authorized a second job")
	}
	if starts(t, counter) != 1 {
		t.Fatal("uncertain state duplicated the job")
	}
	t.Logf("provider_lifecycle=uncertain-cache-refused owner=%d root=%d starts=1", original.OwnerPID, original.RootPID)
	if err := os.WriteFile(path, saved, 0600); err != nil {
		t.Fatal(err)
	}
}

func controller(t *testing.T, c nativeprovider.Config, mode string) (*exec.Cmd, controllerReply) {
	t.Helper()
	command := exec.Command(c.Executable, "-test.run=^TestNativeProviderHelper$", "--", mode)
	command.Stdin = bytes.NewReader(fixtureFrame(c))
	pipe, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait(); _ = pipe.Close() })
	reply := make(chan controllerReply, 1)
	go func() {
		var result controllerReply
		if err := readFixtureFrame(pipe, &result); err != nil {
			result.Error = err.Error()
		}
		reply <- result
	}()
	select {
	case result := <-reply:
		return command, result
	case <-time.After(20 * time.Second):
		t.Fatal("controller fixture did not report readiness")
		return nil, controllerReply{}
	}
}

func TestNativeProviderSurvivesControllerJobLossAndOwnerCrashIsExplicit(t *testing.T) {
	permitBreakaway(t)
	c, counter := config(t)
	// The controller image is separate from the test runner. It must become
	// replaceable while the provider still runs its immutable cached image.
	source, err := os.ReadFile(c.Executable)
	if err != nil {
		t.Fatal(err)
	}
	c.Executable = filepath.Join(filepath.Dir(counter), "controller.exe")
	if err := os.WriteFile(c.Executable, source, 0700); err != nil {
		t.Fatal(err)
	}
	parent, reply := controller(t, c, "--fixture-controller")
	if reply.Error != "" {
		t.Fatal(reply.Error)
	}
	i := reply.Identity
	cleanupOwner(t, c, i)
	ownerHandle := processHandle(t, i.OwnerPID)
	jobHandle := processHandle(t, i.RootPID)
	_, out := attach(t, c, i)
	expect(t, out, fmt.Sprintf("JOB_READY:%d;", i.RootPID))
	if err := parent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = parent.Wait()
	if err := os.Rename(c.Executable, c.Executable+".old"); err != nil {
		t.Fatal("provider kept the controller image mapped", err)
	}
	if err := os.WriteFile(c.Executable, source, 0700); err != nil {
		t.Fatal(err)
	}
	again := ensure(t, c)
	if again.Instance != i.Instance || again.RootPID != i.RootPID {
		t.Fatal("controller/job loss replaced surviving provider")
	}
	p, out2 := attach(t, c, again)
	if _, err := p.Write([]byte("after-controller-loss")); err != nil {
		t.Fatal(err)
	}
	expectInput(t, out2, "after-controller-loss")
	if starts(t, counter) != 1 {
		t.Fatal("controller loss duplicated the job")
	}
	t.Logf("provider_lifecycle=controller-job-loss controller=%d owner=%d root=%d starts=1 image-replaceable=true", parent.Process.Pid, i.OwnerPID, i.RootPID)
	// Abrupt owner death must reap its own ConPTY job. Only a subsequent
	// explicit Ensure may create one replacement provider.
	if err := windows.TerminateProcess(ownerHandle, 1); err != nil {
		t.Fatal(err)
	}
	awaitExit(t, ownerHandle)
	awaitExit(t, jobHandle)
	replacement := ensure(t, c)
	cleanupOwner(t, c, replacement)
	if replacement.Instance == i.Instance || replacement.RootPID == i.RootPID {
		t.Fatal("dead owner identity was reused")
	}
	_, out3 := attach(t, c, replacement)
	expect(t, out3, fmt.Sprintf("JOB_READY:%d;", replacement.RootPID))
	if starts(t, counter) != 2 {
		t.Fatal("explicit replacement did not start exactly one job")
	}
	t.Logf("provider_lifecycle=explicit-replacement old-owner=%d old-root=%d owner=%d root=%d starts=2", i.OwnerPID, i.RootPID, replacement.OwnerPID, replacement.RootPID)
}

func TestNativeProviderRefusesRestrictiveControllerJob(t *testing.T) {
	c, counter := config(t)
	_, reply := controller(t, c, "--fixture-restrictive-controller")
	if !strings.Contains(reply.Error, "does not permit") {
		t.Fatalf("restrictive job was not refused: %s", reply.Error)
	}
	if _, err := os.Stat(counter); !os.IsNotExist(err) {
		t.Fatal("restrictive job started a child terminal")
	}
}

func TestNativeProviderBootstrapJobControlsOwnerCreation(t *testing.T) {
	permitBreakaway(t)
	t.Run("permitted", func(t *testing.T) {
		t.Setenv("WEBMUX_TEST_PROVIDER_BOOTSTRAP_JOB", "permitted")
		c, counter := config(t)
		identity := ensure(t, c)
		cleanupOwner(t, c, identity)
		_, output := attach(t, c, identity)
		expect(t, output, fmt.Sprintf("JOB_READY:%d;", identity.RootPID))
		if starts(t, counter) != 1 {
			t.Fatal("permitted bootstrap did not start exactly one terminal")
		}
	})
	t.Run("restrictive", func(t *testing.T) {
		t.Setenv("WEBMUX_TEST_PROVIDER_BOOTSTRAP_JOB", "restrictive")
		c, counter := config(t)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _, err := nativeprovider.Ensure(ctx, c)
		if err == nil ||
			!strings.Contains(err.Error(), "phase=bootstrap-owner-start-immediate-job-no-breakaway os=access_denied") ||
			!strings.Contains(err.Error(), "phase=record-lookup os=file_not_found") ||
			!strings.Contains(err.Error(), "no replacement job was authorized") {
			t.Fatalf("missing second-hop refusal evidence: %v", err)
		}
		if ctx.Err() != context.DeadlineExceeded {
			t.Fatal("owner refusal bypassed the concurrent-owner observation budget")
		}
		if _, err := os.Stat(counter); !os.IsNotExist(err) {
			t.Fatal("restrictive bootstrap started a child terminal")
		}
		t.Log(err)
	})
}

func TestNativeProviderScreenReattachmentAndContinuedInput(t *testing.T) {
	permitBreakaway(t)
	c, counter := config(t)
	if err := os.WriteFile(c.Launch.Args[0], []byte(`const fs=require('fs');
fs.appendFileSync(process.argv[2],process.pid+'\n');
process.stdin.setRawMode(true);process.stdin.resume();
process.stdin.on('data',data=>{
 const text=data.toString();
 if(text.includes('PAINT')) process.stdout.write('\x1b[?1049h\x1b[2J\x1b[H\x1b[31mHEADER_DRAWN_ONCE\x1b[0m\x1b[5;4H\x1b[32m日本語 α\x1b[18;1HBODY_READY\x1b[12;20H\x1b[36m\x1b[?25l\x1b[?2004h\x1b]52;c;c3ludGhldGlj\x07\x1b]777;webmux-browser;private-browser\x07\x1b]777;SCREEN_LIVE_BARRIER\x07');
 if(text.includes('NEXT')) process.stdout.write('AFTER_SCREEN_REATTACH');
});
process.stdout.write('PAINTER_READY:'+process.pid+';');
`), 0600); err != nil {
		t.Fatal(err)
	}
	i := ensure(t, c)
	cleanupOwner(t, c, i)
	first, original := attach(t, c, i)
	expect(t, original, "PAINTER_READY:")
	if _, err := first.Write([]byte("PAINT")); err != nil {
		t.Fatal(err)
	}
	expect(t, original, "SCREEN_LIVE_BARRIER\a")
	expect(t, original, "BODY_READY")
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, restored := attach(t, c, i)
	expect(t, restored, "BODY_READY")
	view := restored.text()
	if !strings.Contains(view, "HEADER_DRAWN_ONCE") || !strings.Contains(view, "日本語") {
		t.Fatalf("reattachment lost native cells: %q", view)
	}
	if strings.Contains(view, "private-browser") || strings.Contains(view, "\x1b]52;") || strings.Contains(view, "SCREEN_LIVE_BARRIER") {
		t.Fatal("reattachment replayed a private request", view)
	}
	beforeInput := len(view)
	if _, err := second.Write([]byte("NEXT")); err != nil {
		t.Fatal(err)
	}
	expect(t, restored, "AFTER_SCREEN_REATTACH")
	if starts(t, counter) != 1 {
		t.Fatal("screen reattachment created another job")
	}
	if target := os.Getenv("WEBMUX_NATIVE_SCREEN_CAPTURE"); target != "" {
		data, err := json.Marshal(map[string]any{"cols": 100, "rows": 30, "original": original.text(), "snapshot": view, "future": restored.text()[beforeInput:], "owner_pid": i.OwnerPID, "root_pid": i.RootPID, "starts": 1})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("native_screen_replay owner=%d root=%d same_job=true snapshot_bytes=%d", i.OwnerPID, i.RootPID, len(view))
}

// A continuously attached viewer and a fresh snapshot viewer must interpret
// the same later ConPTY output identically, including state hidden by the grid.
func TestNativeProviderContinuationState(t *testing.T) {
	permitBreakaway(t)
	var records []map[string]any
	for _, tc := range []struct{ name, before, after string }{
		{"saved-cursor", "\x1b[4;8H\x1b[31m\x1b7\x1b[10;20H\x1b[32m", "\x1b8X"},
		{"saved-main-pen", "\x1b[31mSHELL\x1b[?1049h\x1b[32mAPP", "\x1b[?1049lX"},
		{"left-right-margins", "\x1b[?69h\x1b[5;15s\x1b[1;14H", "ABCDE"},
		{"protected-cells", "\x1b[1\"qKEEP\x1b[0\"q\x1b[H", "\x1b[?2K"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, counter := config(t)
			before, _ := json.Marshal(tc.before)
			after, _ := json.Marshal(tc.after)
			script := `const fs=require('fs');fs.appendFileSync(process.argv[2],process.pid+'\n');process.stdin.setRawMode(true);process.stdin.resume();process.stdout.write('STATE_READY;');process.stdin.on('data',d=>{if(d.toString().includes('BEFORE'))process.stdout.write(` + string(before) + `+'\x1b]777;BEFORE_STATE_MARK\x07');if(d.toString().includes('AFTER'))process.stdout.write(` + string(after) + `+'\x1b]777;AFTER_STATE_MARK\x07');});`
			if err := os.WriteFile(c.Launch.Args[0], []byte(script), 0600); err != nil {
				t.Fatal(err)
			}
			identity := ensure(t, c)
			cleanupOwner(t, c, identity)
			first, reference := attach(t, c, identity)
			expect(t, reference, "STATE_READY;")
			if _, err := first.Write([]byte("BEFORE")); err != nil {
				t.Fatal(err)
			}
			expect(t, reference, "BEFORE_STATE_MARK\a")
			second, restored := attach(t, c, identity)
			if _, err := second.Write([]byte("AFTER")); err != nil {
				t.Fatal(err)
			}
			expect(t, reference, "AFTER_STATE_MARK\a")
			expect(t, restored, "AFTER_STATE_MARK\a")
			a, b := vt.NewEmulator(100, 30), vt.NewEmulator(100, 30)
			defer a.Close()
			defer b.Close()
			referenceOutput := reference.text()
			if tc.name == "left-right-margins" {
				// The frontend xterm ignores mode 69; its CSI s saves the cursor.
				referenceOutput = strings.ReplaceAll(referenceOutput, "\x1b[?69h", "")
			}
			a.WriteString(referenceOutput)
			b.WriteString(restored.text())
			if a.String() != b.String() || a.CursorPosition() != b.CursorPosition() {
				t.Fatalf("native continuation diverged: reference=%q restored=%q", a.String(), b.String())
			}
			if starts(t, counter) != 1 {
				t.Fatal("continuation created another job")
			}
			records = append(records, map[string]any{"name": tc.name, "cols": 100, "rows": 30, "original": reference.text(), "snapshot": restored.text(), "owner_pid": identity.OwnerPID, "root_pid": identity.RootPID, "starts": 1})
		})
	}
	if target := os.Getenv("WEBMUX_NATIVE_STATE_CAPTURES"); target != "" {
		data, err := json.Marshal(records)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// Retain three actual ConPTY streams for independent xterm qualification:
// continuously attached, attached before more output, and attached after it.
// A live private marker orders each capture after all preceding snapshot bytes.
func TestNativeProviderSavedCursorCaptures(t *testing.T) {
	permitBreakaway(t)
	var records []map[string]any
	for _, tc := range []struct{ name, before, after string }{
		{"hyperlink-named", "\x1b]8;id=one;https://example.test/a\aA", "B\x1b]8;;\aC"},
		{"hyperlink-anonymous", "\x1b]8;;https://example.test/a\aA\x1b]8;;https://example.test/a\aB", "C\x1b]8;;\aD"},
		{"hyperlink-unicode", "\x1b]8;id=术;https://example.test/术?q=😀\aA", "B"},
		{"hyperlink-reuse", "\x1b]8;id=same;https://example.test/a\aA\x1b]8;;\aB", "\x1b]8;id=same;https://example.test/a\aC"},

		{"palette-live-change", "\x1b]4;1;#123456\a\x1b[31mA", "\x1b]4;1;#abcdef\aB"},
		{"dynamic-colors", "\x1b]10;#123456;#345678;#abcdef\aA", "B"},
		{"underline-restore", "\x1b[4:3;58;2;30;210;60mA\x1b7\x1b[4:5;58;5;9mB", "\x1b8X"},
		{"underline-1049", "\x1b[4:3;58;5;2mA\x1b[?1049h\x1b[4:5;58;5;9mB", "\x1b[?1049lX"},
		{"origin-restore", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b7\x1b[?6l\x1b[10;20H", "\x1b8X"},
		{"origin-clamp", "\x1b[H\x1b7\x1b[3;20r\x1b[?6h", "\x1b8X"},
		{"origin-mode-batch", "\x1b[3;20r\x1b[?6h\x1b[4;8H\x1b[?1048h", "\x1b[?6;1048lX"},
		{"pending-wrap", "\x1b[4;100HX\x1b7\x1b[10;20H", "\x1b8Y"},
		{"pending-wrap-alt", "\x1b[4;100HX\x1b[?1049hAPP", "\x1b[?1049lY"},
		{"nowrap-address", "\x1b[?7l\x1b[4;100H", "Y\x1b[?7hZ"},
		{"nowrap-advanced", "\x1b[?7l\x1b[4;100HX", "Y\x1b[?7hZ"},
		{"nowrap-overwrite", "\x1b[?7l\x1b[4;100HXY", "Z\x1b[?7hQ"},
		{"nowrap-toggle", "\x1b[?7l\x1b[4;100HX\x1b[?7h", "Y"},
		{"nowrap-wide", "\x1b[?7l\x1b[4;99H日", "Z\x1b[?7hQ"},
		{"nowrap-wide-overlap", "\x1b[?7l\x1b[4;99H日Z", "Q\x1b[?7hR"},
		{"nowrap-wide-discard", "\x1b[?7l\x1b[4;100HX日", "Y\x1b[?7hZ"},
		{"nowrap-backspace", "\x1b[?7l\x1b[4;100HX\b", "Y\x1b[?7hZ"},
		{"nowrap-soft-reset", "\x1b[?7l\x1b[4;100HX\x1b[!p", "Y"},
		{"hidden-plain-curly-restore", "A\x1b7\x1b[4:3;58;5;9mB\x1b8", "\x1b[59mX"},
		{"hidden-enabled-reset", "\x1b[4:3mA\x1b7\x1b[0mB\x1b8", "\x1b[24mX"},
		{"hidden-link-only", "\x1b]8;id=live;https://example.test/live\aA\x1b7\x1b]8;;\a\x1b[4:5mB\x1b8", "\x1b[59mX\x1b]8;;\aY"},
		{"hidden-1048", "A\x1b[?1048h\x1b[4:3;58;5;9mB\x1b[?1048l", "\x1b[58;5;4mX\x1b[4mY"},
		{"hidden-1049", "\x1b[4:3mA\x1b[?1049h\x1b[0mB", "\x1b[?1049lX\x1b[59mY"},
		{"hidden-wide-edit", "\x1b7\x1b[4:3m\x1b8日Z\x1b[D\x1b[@", "\x1b[2b\u0301\x1b[59mX"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, counter := config(t)
			before, _ := json.Marshal(tc.before)
			after, _ := json.Marshal(tc.after)
			script := `const fs=require('fs');fs.appendFileSync(process.argv[2],process.pid+'\n');process.stdin.setRawMode(true);process.stdin.resume();process.stdout.write('CURSOR_READY;');let pending='';process.stdin.on('data',d=>{pending=(pending+d.toString()).slice(-256);if(pending.includes('BEFORE')){pending='';process.stdout.write(` + string(before) + `+'\x1b]777;BEFORE_CURSOR_MARK\x07');}else if(pending.includes('AFTER')){pending='';process.stdout.write(` + string(after) + `+'\x1b]777;AFTER_CURSOR_MARK\x07');}else if(pending.includes('CHECK')){pending='';process.stdout.write('\x1b]777;SNAPSHOT_CURSOR_MARK\x07');}else if(pending.includes('FINISH')){pending='';process.stdout.write('\x1b]777;FINAL_CURSOR_MARK\x07');}});`
			if err := os.WriteFile(c.Launch.Args[0], []byte(script), 0600); err != nil {
				t.Fatal(err)
			}
			identity := ensure(t, c)
			cleanupOwner(t, c, identity)
			if identity.Replay != "screen-v3" {
				t.Fatal("capture did not use current owner model", identity.Replay)
			}
			first, reference := attachProfile(t, c, identity, "")
			expect(t, reference, "CURSOR_READY;")
			if _, err := first.Write([]byte("BEFORE")); err != nil {
				t.Fatal(err)
			}
			expect(t, reference, "BEFORE_CURSOR_MARK\a")
			legacyAttempted, legacyRefused := false, false
			if strings.HasPrefix(tc.name, "hidden-") {
				legacyAttempted = true
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				older, err := nativeprovider.Attach(ctx, identity, c.Key, 100, 30)
				if err != nil {
					if !strings.Contains(err.Error(), screenstate.ErrUnsupported.Error()) {
						cancel()
						t.Fatal("unexpected legacy refusal", err)
					}
					legacyRefused = true
				} else {
					_ = older.Close()
				}
				probed, err := nativeprovider.Probe(ctx, identity, c.Key)
				cancel()
				if err != nil || probed.Instance != identity.Instance || probed.RootPID != identity.RootPID {
					t.Fatal("legacy negotiation replaced job", err)
				}
			}
			second, restored := attach(t, c, identity)
			if _, err := second.Write([]byte("CHECK")); err != nil {
				t.Fatal(err)
			}
			expect(t, reference, "SNAPSHOT_CURSOR_MARK\a")
			expect(t, restored, "SNAPSHOT_CURSOR_MARK\a")
			originalBefore, snapshotBefore := reference.text(), restored.text()
			if _, err := second.Write([]byte("AFTER")); err != nil {
				t.Fatal(err)
			}
			expect(t, reference, "AFTER_CURSOR_MARK\a")
			expect(t, restored, "AFTER_CURSOR_MARK\a")
			third, recaptured := attach(t, c, identity)
			if _, err := third.Write([]byte("FINISH")); err != nil {
				t.Fatal(err)
			}
			for _, view := range []*capture{reference, restored, recaptured} {
				expect(t, view, "FINAL_CURSOR_MARK\a")
			}
			if strings.Contains(restored.text(), "BEFORE_CURSOR_MARK") || strings.Contains(recaptured.text(), "BEFORE_CURSOR_MARK") || strings.Contains(recaptured.text(), "AFTER_CURSOR_MARK") || strings.Contains(recaptured.text(), "SNAPSHOT_CURSOR_MARK") {
				t.Fatal("snapshot repeated a private marker")
			}
			if starts(t, counter) != 1 {
				t.Fatal("cursor capture created another job")
			}
			profile, token := second.SnapshotProfile()
			nextProfile, nextToken := third.SnapshotProfile()
			if profile != screenstate.XtermUnderlineRendererProfile || nextProfile != profile || len(token) != 32 || len(nextToken) != 32 || token == nextToken {
				t.Fatal("fresh v2 metadata missing")
			}
			records = append(records, map[string]any{"name": tc.name, "cols": 100, "rows": 30, "original": reference.text(), "original_before": originalBefore, "snapshot_before": snapshotBefore, "snapshot": restored.text(), "recaptured": recaptured.text(), "owner_pid": identity.OwnerPID, "root_pid": identity.RootPID, "starts": 1, "replay": identity.Replay, "snapshot_profile": profile, "snapshot_token": token, "recaptured_profile": nextProfile, "recaptured_token": nextToken, "legacy_attempted": legacyAttempted, "legacy_refused": legacyRefused})
		})
	}
	if target := os.Getenv("WEBMUX_NATIVE_CURSOR_CAPTURES"); target != "" {
		data, err := json.Marshal(records)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNativeProviderSecurityReplyRetainsUncertainOwnership(t *testing.T) {
	permitBreakaway(t)
	for _, mode := range []string{"blocked", "unrecognized"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("WEBMUX_TEST_SECURITY_REPLY", mode)
			c, counter := config(t)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, _, err := nativeprovider.Ensure(ctx, c)
			if err == nil || !strings.Contains(err.Error(), "no replacement job was authorized") || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unsafe startup diagnostic: %v", err)
			}
			if strings.Contains(err.Error(), "Windows Security protection history") != (mode == "blocked") {
				t.Fatalf("incorrect security classification: %v", err)
			}
			if ctx.Err() != context.DeadlineExceeded {
				t.Fatal("bootstrap error bypassed concurrent-owner observation budget")
			}
			if _, err := os.Stat(counter); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("error response started a terminal job: %v", err)
			}
		})
	}
}

func TestNativeProviderSecurityReplyStillFindsSurvivor(t *testing.T) {
	permitBreakaway(t)
	t.Setenv("WEBMUX_TEST_SECURITY_REPLY", "blocked")
	t.Setenv("WEBMUX_TEST_SECURITY_REPLY_WITH_OWNER", "1")
	c, counter := config(t)
	i := ensure(t, c)
	cleanupOwner(t, c, i)
	_, out := attach(t, c, i)
	expect(t, out, fmt.Sprintf("JOB_READY:%d;", i.RootPID))
	if starts(t, counter) != 1 {
		t.Fatal("security response duplicated surviving job")
	}
}
