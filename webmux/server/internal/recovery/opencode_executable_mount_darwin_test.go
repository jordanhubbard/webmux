package recovery

import (
	"context"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

func TestOfficialOpenCodeMountedExecutableAndViewer(t *testing.T) {
	owner, _ := officialOpenCodeOwner(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	stock, err := os.Open(owner.Args[2])
	if err != nil {
		t.Fatal(err)
	}
	defer stock.Close()
	dir := t.TempDir()
	binary := filepath.Join(dir, "opencode")
	fixture, err := os.OpenFile(binary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, copyErr := io.Copy(fixture, stock)
	if closeErr := fixture.Close(); copyErr != nil || closeErr != nil {
		t.Fatalf("copy native fixture: %v; close: %v", copyErr, closeErr)
	}
	const title = "Sealed volume viewer control"
	seed, _, err := newOpenCodeObserver(binary, openCodeV2Version, owner.Dir, nil, owner.Env, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var selected openCodeSessionState
	_, err = seed.request(ctx, "POST", "/api/session", map[string]any{"title": title}, &selected)
	seed.close()
	if err != nil {
		t.Fatal(err)
	}
	expected, err := readNativeExecutable(ctx, binary)
	if err != nil {
		t.Fatal(err)
	}
	executable, closeExecutable, err := prepareOpenCodeExecutable(ctx, expected)
	if err != nil {
		t.Fatal(err)
	}
	defer closeExecutable()
	replacement := filepath.Join(dir, "replacement")
	if err := os.WriteFile(replacement, []byte("#!/bin/sh\necho replacement\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, binary); err != nil {
		t.Fatal(err)
	}
	if version, err := cliTextWithExecutable(ctx, owner.Dir, binary, executable, false, "--version"); err != nil || version != openCodeV2Version {
		t.Fatalf("mounted metadata used a different executable: version %q, error %v", version, err)
	}

	observer, args, err := newOpenCodeObserver(binary, openCodeV2Version, owner.Dir, []string{"--session", selected.ID},
		owner.Env, false, &openCodeBackendLaunch{executable: executable})
	if err != nil {
		t.Fatal(err)
	}
	defer observer.close()
	var restored openCodeSessionState
	if _, err := observer.request(ctx, "GET", "/api/session/"+url.PathEscape(selected.ID), nil, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.ID != selected.ID || !sameDirectory(restored.Location.Directory, owner.Dir) {
		t.Fatal("mounted backend selected the wrong conversation")
	}
	args = append(args, owner.Dir)
	cmd := exec.CommandContext(ctx, binary, args...)
	if err := pinOpenCodeCommand(cmd, executable); err != nil {
		t.Fatal(err)
	}
	cmd.Dir = owner.Dir
	cmd.Env = append(openCodePrivateEnvironment(owner.Env, observer.password), "TERM=xterm-256color")
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	defer cmd.Wait()
	defer syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	output := make(chan error, 1)
	go func() {
		var screen strings.Builder
		buffer := make([]byte, 4096)
		for screen.Len() < 1<<20 {
			n, err := terminal.Read(buffer)
			screen.Write(buffer[:n])
			if strings.Contains(screen.String(), title) {
				output <- nil
				return
			}
			if err != nil {
				output <- err
				return
			}
		}
		output <- io.ErrShortBuffer
	}()
	select {
	case err := <-output:
		if err != nil {
			t.Fatalf("mounted viewer did not display the selected conversation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("mounted viewer did not display the selected conversation before the deadline")
	}
}
