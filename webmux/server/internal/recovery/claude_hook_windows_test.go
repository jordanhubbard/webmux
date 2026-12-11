package recovery

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestWindowsClaudeHookAcceptsOnlyTheOriginalProcessTree(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SAFE_MODE", "")
	observation, _ := claudeObservationFixture(t)
	observer := newClaudeObserver("2.1.341 (Claude Code)", nil)
	if observer == nil {
		t.Fatal("private Windows hook observer unavailable")
	}
	defer observer.close()
	encoded, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEBMUX_TEST_CLAUDE_PIPE", observer.endpoint)
	t.Setenv("WEBMUX_TEST_CLAUDE_TOKEN", observer.token)
	t.Setenv("WEBMUX_TEST_CLAUDE_EVENT", string(encoded))
	root := windowsClaudeHookTestCommand("root")
	gate, err := root.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	defer func() {
		_ = gate.Close()
		_ = root.Process.Kill()
		<-done
	}()
	observer.pin(root.Process.Pid)
	observer.start(root.Process.Pid)
	go func() { done <- root.Wait() }()

	// This sibling has the exact launch token and account, but no membership
	// in the original provider's ancestry.
	if err := windowsClaudeHookTestCommand("callback").Run(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-observer.observations:
		t.Fatal("sibling process published a Claude observation")
	default:
	}
	if _, err := io.WriteString(gate, "1"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-observer.observations:
		if got != observation {
			t.Fatalf("unexpected observation: %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("original process callback did not reach the observer")
	}
}

func windowsClaudeHookTestCommand(role string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsClaudeHookChild$")
	cmd.Env = append(os.Environ(), "WEBMUX_TEST_CLAUDE_CHILD="+role)
	return cmd
}

func TestWindowsClaudeHookChild(t *testing.T) {
	switch os.Getenv("WEBMUX_TEST_CLAUDE_CHILD") {
	case "root":
		var trigger [1]byte
		if _, err := io.ReadFull(os.Stdin, trigger[:]); err != nil {
			t.Fatal(err)
		}
		if err := windowsClaudeHookTestCommand("callback").Run(); err != nil {
			t.Fatal(err)
		}
	case "callback":
		if err := ClaudeSessionHook([]string{
			os.Getenv("WEBMUX_TEST_CLAUDE_PIPE"), os.Getenv("WEBMUX_TEST_CLAUDE_TOKEN"),
		}, strings.NewReader(os.Getenv("WEBMUX_TEST_CLAUDE_EVENT"))); err != nil {
			t.Fatal(err)
		}
	}
}
