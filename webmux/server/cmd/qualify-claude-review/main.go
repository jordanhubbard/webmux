package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jordanhubbard/webmux/server/internal/recovery"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("missing diagnostic operation")
	}
	switch args[0] {
	case "--recovery-claude-hook":
		return recovery.ClaudeSessionHook(args[1:], os.Stdin)
	case "pty":
		if len(args) < 3 {
			return errors.New("missing terminal command")
		}
		child, err := terminal.Start(terminal.Command{
			Path: args[2], Args: args[3:], Dir: args[1], Env: os.Environ(),
			Rows: 45, Cols: 125,
		})
		if err != nil {
			return err
		}
		defer child.Close()
		go func() {
			_, _ = io.Copy(child, os.Stdin)
			_ = child.Close()
		}()
		_, _ = io.Copy(os.Stdout, child)
		exit := child.Wait()
		return exit.Err
	case "review":
		if len(args) != 2 {
			return errors.New("expected one original conversation ID")
		}
		dir, err := os.Getwd()
		if err != nil {
			return err
		}
		payload, err := recovery.EncodeResume(recovery.Activity{
			CLI: "claude", NativeSessionID: args[1], Cwd: dir,
			Argv: []string{"claude", "--permission-mode", "plan", "--tools", ""},
		}, "")
		if err != nil {
			return err
		}
		return recovery.ResumeOnHost(payload)
	default:
		return errors.New("unknown diagnostic operation")
	}
}
