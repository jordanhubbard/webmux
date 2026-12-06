//go:build !windows

package httpapi

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/operatingmode"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

func TestModeTransitionsPreserveLiveTerminalProcess(t *testing.T) {
	directory := t.TempDir()
	script := filepath.Join(directory, "child.sh")
	pidFile, outputFile := script+".pid", script+".received"
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"+`printf '%s' "$$" > "$0.pid"; while IFS= read -r line; do printf '%s\n' "$line" >> "$0.received"; done`), 0700); err != nil {
		t.Fatal(err)
	}
	s, _ := terminalModeFixture(t, nil)
	s.EnableSessionCoordination("http://127.0.0.1:1")
	// Run a real PTY child, with no dependency on user shell configuration or a
	// production binary's --browser-shell entry point inside the Go test process.
	terminal, err := s.sessions.Create("owner", session.CreateRequest{Transport: "exec", Hostname: "localhost", Username: "fixture", ExecCommand: "'" + strings.ReplaceAll(script, "'", "'\"'\"'") + "'"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(check func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !check() {
			if time.Now().After(deadline) {
				t.Fatal("PTY child failed to make progress")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	var original string
	waitFor(func() bool {
		output, _ := os.ReadFile(pidFile)
		original = strings.TrimSpace(string(output))
		return original != ""
	})
	pid, err := strconv.Atoi(original)
	if err != nil {
		t.Fatal(err)
	}
	for i, mode := range []operatingmode.Mode{operatingmode.Coordinator, operatingmode.Terminal, operatingmode.Coordinator, operatingmode.Terminal} {
		if _, err = s.applyOperatingMode(mode, nil); err != nil {
			t.Fatal(err)
		}
		if err = syscall.Kill(pid, 0); err != nil {
			t.Fatal("mode switch stopped original shell", mode, err)
		}
		marker := fmt.Sprintf("mode-switch-%d", i)
		if err = s.sessions.Input("owner", terminal.ID, marker+"\n"); err != nil {
			t.Fatal(err)
		}
		waitFor(func() bool { output, _ := os.ReadFile(outputFile); return strings.Contains(string(output), marker) })
	}
}
