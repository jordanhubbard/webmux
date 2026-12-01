package recovery

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type publicationOutcome struct {
	Prepared bool   `json:"prepared"`
	Retry    string `json:"retry,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Only a test subprocess with an explicit request in the owning test's private
// directory enters this mode. No product fault switches or real child launch.
func TestHostPublicationChild(t *testing.T) {
	mode := os.Getenv("WEBMUX_TEST_PUBLICATION_CHILD")
	if mode == "" {
		return
	}
	runtime.LockOSThread() // Make syscall-fault stage selection deterministic.
	data, err := os.ReadFile(os.Getenv("WEBMUX_TEST_PUBLICATION_REQUEST"))
	if err != nil {
		t.Fatal(err)
	}
	var request RPCRequest
	if err := json.Unmarshal(data, &request); err != nil {
		t.Fatal(err)
	}
	if mode == "verify" {
		state := hostSnapshot(t)
		if len(state.Consumed) != 1 || state.Consumed[0] != testActionID || state.Control.Mode != "consumed" {
			t.Fatal("lost consumed intent after process death")
		}
		called := false
		_, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", func(HostState, RecoveryAction) (preparedAction, error) {
			called = true
			return preparedAction{Kind: "shell"}, nil
		})
		if err == nil || called {
			t.Fatal("duplicate action reached execution preparation")
		}
		return
	}
	prepared, err := acceptWaitingAction(request, testHostSession, testHostKey, "current-worker", preflightAction)
	outcome := publicationOutcome{Prepared: err == nil && prepared.Kind == "shell", Retry: refusalRetry(err)}
	if err != nil {
		outcome.Error = err.Error()
	}
	if mode == "fault" {
		data, err := json.Marshal(outcome)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Getenv("WEBMUX_TEST_PUBLICATION_OUTCOME"), data, 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !outcome.Prepared {
		t.Fatal(outcome)
	}
	fmt.Println("publication-acknowledged")
	time.Sleep(time.Minute) // Owning test kills the acknowledged actor immediately.
	t.Fatal("owning test failed to kill its acknowledged actor")
}

func publicationChild(t *testing.T, request RPCRequest, mode string) *exec.Cmd {
	t.Helper()
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestHostPublicationChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), "WEBMUX_TEST_PUBLICATION_CHILD="+mode, "WEBMUX_TEST_PUBLICATION_REQUEST="+path)
	return cmd
}

func TestHostPublicationSurvivesAcknowledgedProcessDeath(t *testing.T) {
	request := waitingFixture(t)
	cmd := publicationChild(t, request, "consume")
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(output).ReadString('\n'); ready <- strings.TrimSpace(line) }()
	select {
	case line := <-ready:
		if line != "publication-acknowledged" {
			t.Fatalf("no committed consumption acknowledgement: %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("owned publication actor did not acknowledge")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("owned actor exited cleanly instead of hard death")
	}
	verify := publicationChild(t, request, "verify")
	if output, err := verify.CombinedOutput(); err != nil {
		t.Fatalf("fresh reader after process death: %s %v", output, err)
	}
}
