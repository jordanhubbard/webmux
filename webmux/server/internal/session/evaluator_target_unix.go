//go:build !windows

package session

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var evaluatorPaneFormat = regexp.MustCompile(`^%[0-9]+\|[1-9][0-9]*\|(codex|claude)\|0$`)

func evaluatorArgv(s Session, n externalTmuxSnapshot) []string {
	argv, _ := externalTmuxAttachArgv(s.ExecArgv)
	argv = externalServerArgv(argv, n.Socket)
	argv[0] = n.Executable
	return argv
}
func evaluatorPane(ctx context.Context, s Session, n externalTmuxSnapshot) (string, string, error) {
	argv := evaluatorArgv(s, n)
	target := strings.Split(n.Identity, "|")[2]
	text, err := externalQuery(ctx, argv, s.ExecCwd, "list-panes", "-s", "-t", target, "-F", "#{pane_id}|#{pane_pid}|#{pane_current_command}|#{pane_dead}")
	// Never guess among panes, shells or an unknown foreground program.
	if err != nil || !evaluatorPaneFormat.MatchString(text) {
		return "", "", errors.New("no uniquely bound live coding CLI pane")
	}
	return text, strings.Split(text, "|")[2], nil
}
func sendEvaluatorPane(ctx context.Context, s Session, n externalTmuxSnapshot, pane, message string) (string, error) {
	argv := evaluatorArgv(s, n)
	i := externalCommandIndex(argv)
	buffer, err := uuid()
	if err != nil {
		return "", err
	}
	buffer = "evaluator-" + buffer
	// Payload is stdin data, never a tmux command, shell command or format.
	cmd := exec.CommandContext(ctx, argv[0], append(append([]string{}, argv[1:i]...), "load-buffer", "-b", buffer, "-")...)
	cmd.Dir = s.ExecCwd
	cmd.Stdin = strings.NewReader("\n\nWebMux independent evaluator: " + message)
	if err = cmd.Run(); err != nil {
		return "", errors.New("cannot stage evaluator input")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = externalQuery(cleanup, argv, s.ExecCwd, "delete-buffer", "-b", buffer)
	}()
	fields := strings.Split(pane, "|")
	identity := strings.Split(n.Identity, "|")
	// tmux evaluates the foreground and incarnation guard on the exact receiving
	// server. Only a single already-reviewed coding pane may receive the paste.
	terms := []string{"#{==:#{pane_pid}," + fields[1] + "}", "#{==:#{pane_current_command}," + fields[2] + "}", "#{==:#{pane_dead},0}", "#{==:#{pid}," + identity[0] + "}", "#{==:#{start_time}," + identity[1] + "}", "#{==:#{session_id}," + identity[2] + "}", "#{==:#{session_created}," + identity[3] + "}"}
	condition := terms[0]
	for _, term := range terms[1:] {
		condition = "#{&&:" + condition + "," + term + "}"
	}
	then := "paste-buffer -p -b " + buffer + " -t " + fields[0] + " ; send-keys -t " + fields[0] + " Enter ; display-message -p evaluator-input-sent"
	text, err := externalQuery(ctx, argv, s.ExecCwd, "if-shell", "-F", "-t", fields[0], condition, then, "display-message -p evaluator-target-changed")
	if err != nil || text != "evaluator-input-sent" {
		return "", errors.New("native pane dispatch refused or uncertain; do not replay")
	}
	return "terminal-input-sent; bracketed paste into the revalidated coding CLI pane; not proof of execution", nil
}
