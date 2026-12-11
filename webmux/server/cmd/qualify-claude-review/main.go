package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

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
	case "initial-receipt":
		if len(args) != 3 {
			return errors.New("missing initial fixture receipt")
		}
		var hook struct {
			Source string `json:"source"`
			ID     string `json:"session_id"`
		}
		if err := json.NewDecoder(io.LimitReader(os.Stdin, 32768)).Decode(&hook); err != nil {
			return err
		}
		if hook.Source != "startup" || hook.ID != args[1] {
			return errors.New("unexpected initial session hook")
		}
		return os.WriteFile(args[2], []byte("ready"), 0600)
	case "review-receipt":
		if len(args) != 2 {
			return errors.New("missing original conversation")
		}
		key := os.Getenv("WEBMUX_RECOVERY_KEY")
		snapshot := recovery.HostRPC(context.Background(), recovery.RPCRequest{
			Protocol: 1, Operation: "snapshot", Key: key,
			SessionID: os.Getenv("WEBMUX_RECOVERY_SESSION"),
		})
		if snapshot.Error != "" {
			return nil
		}
		for _, event := range snapshot.Events {
			if recovery.Verify(event, key) && event.Kind == "cli" && event.CLI == "claude" &&
				event.NativeEvidence == "native-hook" && event.SessionID == args[1] &&
				filepath.Base(event.StateFile) == args[1]+".jsonl" {
				fmt.Println("verified")
				break
			}
		}
		return nil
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
		if err := recovery.InitializeHostState(os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY"), true); err != nil {
			return err
		}
		return recovery.ResumeOnHost(payload)
	default:
		return errors.New("unknown diagnostic operation")
	}
}
