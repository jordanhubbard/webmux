//go:build linux || darwin

package recovery

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

func TestShellEventDoesNotWaitForPausedTmuxClient(t *testing.T) {
	paused, pausedTTY, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer paused.Close()
	defer pausedTTY.Close()
	viewer, viewerTTY, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	defer viewerTTY.Close()

	fd := int(pausedTTY.Fd())
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	// A transient EAGAIN can occur before the kernel has moved bytes into
	// the master queue. Wait until the unread queue stays full.
	lastWrite := time.Now()
	end := lastWrite.Add(3 * time.Second)
	for time.Since(lastWrite) < 200*time.Millisecond {
		if time.Now().After(end) {
			t.Fatal("could not keep the owned PTY output queue full")
		}
		_, err := unix.Write(fd, []byte("fixture terminal output backlog "))
		switch {
		case err == nil:
			lastWrite = time.Now()
		case errors.Is(err, unix.EAGAIN):
			time.Sleep(5 * time.Millisecond)
		default:
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	tmux := `#!/bin/sh
case "$1" in
display-message) printf '%s\n' '$0' ;;
list-clients) printf '%s\n' "$TEST_PAUSED_TTY" "$TEST_VIEWER_TTY" ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(tmux), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("TMUX", "owned-test-fixture")
	t.Setenv("TMUX_PANE", "%0")
	t.Setenv("TEST_PAUSED_TTY", pausedTTY.Name())
	t.Setenv("TEST_VIEWER_TTY", viewerTTY.Name())

	const session = "2e386de3-68ce-4ca7-a84e-13407e029a16"
	const key = "854cd91a27b3420c86e6868af2dc0e0e"
	t.Setenv("WEBMUX_RECOVERY_CACHE_HOME", t.TempDir())
	t.Setenv("WEBMUX_RECOVERY_SESSION", session)
	t.Setenv("WEBMUX_RECOVERY_KEY", key)
	if err := InitializeHostState(session, key, true); err != nil {
		t.Fatal(err)
	}
	event := Event{Kind: "shell", Instance: "shell-1"}
	packet, err := SignedPacket(event, key)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Emit(event, io.Discard) }()
	received := make(chan string, 1)
	go func() {
		buf := make([]byte, len(packet))
		n, _ := io.ReadFull(viewer, buf)
		received <- string(buf[:n])
	}()
	select {
	case got := <-received:
		var decoder Decoder
		visible, events := decoder.Feed(got)
		if visible != "" || len(events) != 1 || !Verify(events[0], key) {
			t.Fatal("responsive client did not receive the signed packet")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("paused client prevented delivery to the responsive client")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("paused client blocked the prompt hook")
	}
	state, err := withAuthenticatedHostState(session, key, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if state.Control == nil || !state.Control.Ready || state.Control.Instance != event.Instance {
		t.Fatal("the execution host lost shell readiness")
	}
}
