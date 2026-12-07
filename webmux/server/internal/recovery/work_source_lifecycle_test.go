package recovery

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
)

func TestWorkSourceNativeChild(t *testing.T) {
	if os.Getenv("GO_WORK_SOURCE_FIXTURE_ROLE") != "native" {
		return
	}
	marker := os.Getenv("GO_WORK_SOURCE_FIXTURE_MARKER")
	raw, _ := json.Marshal(map[string]any{"instance": os.Getenv(coordinationclient.WorkerInstanceEnv), "pid": os.Getpid()})
	if err := os.WriteFile(marker, raw, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(os.Getenv("GO_WORK_SOURCE_FIXTURE_RELEASE")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("owned source fixture did not receive release")
}
func TestWorkSourceWrapperSubprocess(t *testing.T) {
	if os.Getenv("GO_WORK_SOURCE_FIXTURE_ROLE") != "wrapper" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Setenv("GO_WORK_SOURCE_FIXTURE_ROLE", "native"); err != nil {
		t.Fatal(err)
	}
	if err = runCLI("codex", []string{"-test.run=^TestWorkSourceNativeChild$"}, self); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerSourceEndsWithItsOwnedNativeChild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("real process-tree fixture needs native Windows job containment; protocol tests run on Windows")
	}
	hostFixture(t)
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("WEBMUX_RECOVERY_INSTANCE", "work-source-shell")
	t.Setenv("WEBMUX_RECOVERY_NATIVE_PARENT", "")
	t.Setenv(coordinationclient.WorkerInstanceEnv, "")
	accessFile := filepath.Join(t.TempDir(), "access.json")
	access := coordinationclient.Access{Contract: coordination.Contract, Endpoint: "http://127.0.0.1:9", Capability: "wmc1.isolated.fixture", Subject: coordination.Ref{Node: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Owner: "owner", Session: testHostSession, Incarnation: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}
	if err := coordinationclient.WriteAccess(accessFile, access); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_COORDINATION_FILE", accessFile)
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", testHostSession)
	root := t.TempDir()
	marker := filepath.Join(root, "native-started.json")
	release := filepath.Join(root, "release")
	t.Setenv("GO_WORK_SOURCE_FIXTURE_MARKER", marker)
	t.Setenv("GO_WORK_SOURCE_FIXTURE_RELEASE", release)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(self, "-test.run=^TestWorkSourceWrapperSubprocess$")
	command.Env = append(os.Environ(), "GO_WORK_SOURCE_FIXTURE_ROLE=wrapper")
	command.Dir = root
	privateProcess(command)
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	defer func() { _ = os.WriteFile(release, []byte("finish"), 0600); stopPrivateProcess(command) }()
	var observed struct {
		Instance string `json:"instance"`
		PID      int    `json:"pid"`
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw, e := os.ReadFile(marker)
		if e == nil && json.Unmarshal(raw, &observed) == nil {
			break
		}
		select {
		case err = <-done:
			t.Fatalf("wrapper exited before native fixture: %v", err)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	if observed.Instance != "" || observed.PID == 0 {
		t.Fatal("native child inherited pane authority or did not start", observed)
	}
	state := hostSnapshot(t)
	if len(state.WorkSources) != 1 {
		t.Fatal("expected one wrapper-owned source registration")
	}
	// The wrapper owns the source selector; the native backend must not
	// inherit it. This private fixture has exactly one published source.
	for instance := range state.WorkSources {
		observed.Instance = instance
	}
	info := state.WorkSources[observed.Instance]
	if !sourceOpaque(observed.Instance) {
		t.Fatal("wrapper published an invalid source selector")
	}
	snapshot, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &info)
	if err != nil || snapshot.Instance != observed.Instance || snapshot.Directory != func() string {
		p, e := filepath.EvalSymlinks(root)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}() {
		t.Fatal(snapshot, err)
	}
	if err = os.WriteFile(release, []byte("finish"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("native wrapper did not finish")
	}
	if _, err = readCLIWorkSource(context.Background(), testHostSession, testHostKey, &info); err == nil {
		t.Fatal("ended native child still answered liveness challenge")
	}
	if _, exists := hostSnapshot(t).WorkSources[observed.Instance]; exists {
		t.Fatal("ended invocation retained a selectable source endpoint")
	}
}
