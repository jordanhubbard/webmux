//go:build !windows

package recovery

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestProviderReattachesAndSerializesConcurrentCreation(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	hostFixture(t)
	dir, err := os.MkdirTemp("/tmp", "wm-provider-")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("SHELL", "/bin/bash")
	t.Setenv("WEBMUX_COORDINATION_FILE", "/another-session/private.json")
	t.Setenv("WEBMUX_COORDINATION_EXPECTED_SESSION", "another-session")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	// Exercise the native tmux parser with a helper path requiring quoting.
	// The sleeping child is a provider-lifetime fixture, not a coding CLI.
	helper := filepath.Join(dir, "helper with 'quote")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	var mutex sync.Mutex
	created := 0
	for i := 0; i < 5; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			event, err := ensureProvider(context.Background(), testHostSession, testHostKey, helper)
			if err != nil {
				t.Error(err)
				return
			}
			if !event.Survived {
				mutex.Lock()
				created++
				mutex.Unlock()
			}
		}()
	}
	group.Wait()
	if created != 1 {
		t.Fatalf("concurrent reconnects created %d providers", created)
	}
	target := "=webmux-" + testHostSession
	for key, want := range map[string]string{"WEBMUX_COORDINATION_FILE": "", "WEBMUX_COORDINATION_EXPECTED_SESSION": testHostSession, "WEBMUX_COORDINATION_CLI": helper} {
		value, err := exec.Command(tmux, "show-environment", "-t", target, key).Output()
		if err != nil || strings.TrimSpace(string(value)) != key+"="+want {
			t.Fatalf("pane inherited foreign coordination identity for %s: %v", key, err)
		}
	}
	pid, err := exec.Command(tmux, "list-panes", "-t", target, "-F", "#{pane_pid}").Output()
	if err != nil || strings.TrimSpace(string(pid)) == "" {
		t.Fatal("provider did not start", err)
	}
	event, err := ensureProvider(context.Background(), testHostSession, testHostKey, helper)
	if err != nil || !event.Survived {
		t.Fatal("surviving provider was replaced", event, err)
	}
	after, err := exec.Command(tmux, "list-panes", "-t", target, "-F", "#{pane_pid}").Output()
	if err != nil || string(after) != string(pid) {
		t.Fatal("reconnect changed the provider process", err)
	}
	if err := RecordHostEvent(Event{Kind: "command", Command: "git status", Cwd: dir}); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(tmux, "kill-server").Run(); err != nil {
		t.Fatal(err)
	}
	event, err = ensureProvider(context.Background(), testHostSession, testHostKey, helper)
	if err != nil || event.Survived || event.Mode != "waiting" {
		t.Fatal("lost provider did not select explicit recovery", event, err)
	}
	flag, err := exec.Command(tmux, "show-environment", "-t", target, "WEBMUX_RECOVERY_WAIT").Output()
	if err != nil || strings.TrimSpace(string(flag)) != "WEBMUX_RECOVERY_WAIT=1" {
		t.Fatal("replacement provider was not gated before shell input", string(flag), err)
	}
}

func TestReconnectUpdatesOnlyReachableWaitingProvider(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Unix peer process identity is unavailable")
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux is not installed")
	}
	hostFixture(t)
	dir, err := os.MkdirTemp("/tmp", "wm-helper-upgrade-")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", dir)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("SHELL", "/bin/bash")
	t.Cleanup(func() {
		_ = exec.Command(tmux, "kill-server").Run()
		_ = os.RemoveAll(dir)
	})
	oldHelper := filepath.Join(dir, "old helper")
	newHelper := filepath.Join(dir, "new helper")
	endpoint := filepath.Join(dir, "waiting.sock")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	oldScript := "#!/bin/sh\nif [ \"$WEBMUX_RECOVERY_SESSION\" = " + quote(testHostSession) + " ]; then\n" +
		"  export WEBMUX_TEST_WAITING_ENDPOINT=" + quote(endpoint) + "\n" +
		"  exec " + quote(binary) + " -test.run=^TestWaitingEndpointProcess$\nfi\nexec sleep 60\n"
	if err := os.WriteFile(oldHelper, []byte(oldScript), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newHelper, []byte("#!/bin/sh\nexec sleep 60\n"), 0700); err != nil {
		t.Fatal(err)
	}
	active := "22222222-2222-4222-8222-222222222222"
	stale := "33333333-3333-4333-8333-333333333333"
	foreign := "44444444-4444-4444-8444-444444444444"
	ids := []string{active, stale, foreign, testHostSession}
	before := make(map[string]string)
	for _, id := range ids {
		if err := InitializeHostState(id, testHostKey, true); err != nil {
			t.Fatal(err)
		}
		if _, err := ensureProvider(context.Background(), id, testHostKey, oldHelper); err != nil {
			t.Fatal(err)
		}
		if _, err := updateHostState(id, testHostKey, false, func(state *HostState) error {
			mode := "waiting"
			workerEndpoint := endpoint
			switch id {
			case active:
				mode = "active"
			case stale:
				workerEndpoint = filepath.Join(dir, "absent.sock")
			}
			state.CLI = &Event{Kind: "cli", CLI: "claude", SessionID: "saved-conversation", Cwd: dir}
			state.Control = &Event{Kind: "control", Mode: mode, Helper: oldHelper, Instance: "original-worker", Endpoint: workerEndpoint}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		target, _, err := liveRestartTarget(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		before[id] = target
	}
	deadline := time.Now().Add(4 * time.Second)
	for !waitingSocketOwnsPane(context.Background(), endpoint, before[testHostSession]) {
		if time.Now().After(deadline) {
			t.Fatal("old pane did not start its waiting listener")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, id := range ids {
		event, err := ensureProvider(context.Background(), id, testHostKey, newHelper)
		replaced := id == testHostSession
		if err != nil || event.Survived == replaced {
			t.Fatal("unexpected provider outcome", id, event, err)
		}
		after, _, err := liveRestartTarget(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !replaced {
			if before[id] != after {
				t.Fatalf("changed existing pane %s", id)
			}
			continue
		}
		previous := strings.Split(before[id], "|")
		current := strings.Split(after, "|")
		if previous[4] != current[4] || previous[5] == current[5] {
			t.Fatal("waiting helper failed to replace only the pane process")
		}
		state, err := updateHostState(id, testHostKey, false, nil)
		if err != nil || state.CLI == nil || state.CLI.SessionID != "saved-conversation" ||
			state.Control == nil || state.Control.Mode != "waiting" || state.Control.Helper != newHelper || state.Replay != nil {
			t.Fatal("waiting recovery evidence changed", state, err)
		}
		if event, err := ensureProvider(context.Background(), id, testHostKey, newHelper); err != nil || !event.Survived {
			t.Fatal("reattach repeated the refresh", event, err)
		}
	}
}

func TestWaitingEndpointProcess(t *testing.T) {
	endpoint := os.Getenv("WEBMUX_TEST_WAITING_ENDPOINT")
	if endpoint == "" {
		return
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for {
		connection, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		var request RPCRequest
		if err := readWorkerRPC(connection, &request); err == nil {
			_ = json.NewEncoder(connection).Encode(RPCResponse{Protocol: 1, Outcome: "rejected"})
		}
		_ = connection.Close()
	}
}
