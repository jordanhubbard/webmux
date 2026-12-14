//go:build linux

package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/storage"
	"github.com/jordanhubbard/webmux/server/internal/workersupervisor"
)

// This child owns the actual Server and store exclusively. Its parent kills it
// without Close or test cleanup, while the independent worker/supervisor remain.
func TestManagedCreationCrashChild(t *testing.T) {
	if os.Getenv("WEBMUX_MANAGED_CRASH_CHILD") != "1" || os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("private abrupt-controller fixture only")
	}
	home, root := os.Getenv("WEBMUX_MANAGED_CRASH_HOME"), os.Getenv("WEBMUX_MANAGED_CRASH_ROOT")
	if !filepath.IsAbs(home) || !filepath.IsAbs(root) {
		t.Fatal("absolute private fixture paths required")
	}
	store, err := storage.Open(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(store, Options{Name: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	listener := httptest.NewServer(s.CoordinationAgentHandler())
	defer listener.Close()
	s.EnableSessionCoordination(listener.URL)
	body, err := os.ReadFile(filepath.Join(root, "crash-request.json"))
	if err != nil {
		t.Fatal(err)
	}
	reply := request(s.Handler(), "POST", "/api/coordinator/managed-sessions", string(body), token(t, s, "owner"))
	requireStatus(t, reply, 202)
	claims, err := s.sessionCoord.service.ManagedExecutions("owner")
	if err != nil || len(claims) != 1 || !claims[0].Coordination {
		t.Fatal("child did not register exactly one execution with coordination access", err)
	}
	raw, err := json.Marshal(claims[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "crash-ready.tmp"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(root, "crash-ready.tmp"), filepath.Join(root, "crash-ready.json")); err != nil {
		t.Fatal(err)
	}
	<-time.After(time.Minute)
	t.Fatal("parent never killed the controller")
}

func fixtureCrashManagedCreation(t *testing.T, ctx context.Context, home, root, body string) plane.ManagedExecution {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "crash-request.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.OpenFile(filepath.Join(root, "crash-child.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(executable, "-test.run=^TestManagedCreationCrashChild$", "-test.v", "-test.timeout=75s")
	cmd.Env = append(os.Environ(), "WEBMUX_MANAGED_CRASH_CHILD=1", "WEBMUX_MANAGED_CRASH_HOME="+home, "WEBMUX_MANAGED_CRASH_ROOT="+root)
	cmd.Stdout, cmd.Stderr = log, log
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stopped := false
	defer func() {
		if !stopped {
			cmd.Process.Kill()
			<-done
		}
	}()
	var claim plane.ManagedExecution
	for {
		raw, readErr := os.ReadFile(filepath.Join(root, "crash-ready.json"))
		if readErr == nil {
			if json.Unmarshal(raw, &claim) != nil || claim.PID == 0 {
				t.Fatal("invalid child claim")
			}
			break
		}
		if !os.IsNotExist(readErr) {
			t.Fatal(readErr)
		}
		select {
		case err := <-done:
			stopped = true
			t.Fatal("child exited before abrupt kill; private log retained", err)
		case <-ctx.Done():
			t.Fatal("child creation deadline", ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	client, err := workersupervisor.Open(workersupervisor.Ticket{ID: claim.SupervisorID, Directory: claim.SupervisorDirectory})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	before, err := client.State(ctx)
	if err != nil || before.Phase != "running" {
		t.Fatal("worker not running before controller crash", err)
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = <-done
	stopped = true
	if err == nil || cmd.ProcessState.Success() {
		t.Fatal("controller did not terminate abruptly")
	}
	after, err := client.State(ctx)
	if err != nil || after.Phase != "running" || after.Domain != before.Domain {
		t.Fatal("controller crash replaced or stopped independent execution", err)
	}
	t.Log("SIGKILL terminated controller without Close; exact independent native execution remains running")
	return claim
}
