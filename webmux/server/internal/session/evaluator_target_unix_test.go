//go:build !windows

package session

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEvaluatorCLIChild(t *testing.T) {
	if os.Getenv("WEBMUX_EVALUATOR_TEST_CHILD") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "WebMux independent evaluator:") {
			os.WriteFile(os.Getenv("WEBMUX_EVALUATOR_TEST_OUTPUT"), []byte(scanner.Text()), 0600)
		}
	}
	os.Exit(0)
}
func TestEvaluatorNativePaneDispatchAndForegroundGuard(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("native tmux required")
	}
	root, err := os.MkdirTemp("", "wm-eval-")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "s")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	run := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, tmux, append([]string{"-S", socket}, args...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	defer func() {
		if _, err := run("kill-server"); err != nil {
			t.Log("private fixture server already closed")
		}
		os.RemoveAll(root)
	}()
	source, _ := os.Executable()
	in, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	cli := filepath.Join(root, "claude")
	out, err := os.OpenFile(cli, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	out.Close()
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(root, "received")
	t.Setenv("WEBMUX_EVALUATOR_TEST_CHILD", "1")
	t.Setenv("WEBMUX_EVALUATOR_TEST_OUTPUT", output)
	if text, err := run("-f", "/dev/null", "new-session", "-d", "-s", "owned", cli, "-test.run=^TestEvaluatorCLIChild$"); err != nil {
		t.Fatalf("start: %s %v", text, err)
	}
	s := Session{ExecArgv: []string{tmux, "-S", socket, "attach-session", "-t", "owned"}, ExecCwd: root}
	n, err := inspectExternalTmux(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	var pane string
	eventually(t, func() bool { var e error; pane, _, e = evaluatorPane(ctx, s, n); return e == nil })
	receipt, err := sendEvaluatorPane(ctx, s, n, pane, "Use a completion watcher.")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(receipt, "not proof of execution") {
		t.Fatal(receipt)
	}
	eventually(t, func() bool {
		data, _ := os.ReadFile(output)
		return strings.Contains(string(data), "Use a completion watcher.")
	})
	os.Remove(output)
	changed := strings.Split(pane, "|")
	changed[1] = "99999999"
	if _, err = sendEvaluatorPane(ctx, s, n, strings.Join(changed, "|"), "Must not arrive."); err == nil {
		t.Fatal("changed process accepted")
	}
	text, err := run("show-buffer")
	if err == nil && strings.Contains(text, "Must not arrive") {
		t.Fatal("staged buffer leaked")
	}
	if _, err = os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("changed pane received input")
	}
}
