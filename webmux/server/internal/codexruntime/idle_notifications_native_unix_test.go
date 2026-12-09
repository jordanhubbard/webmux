//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// This opt-in control owns an empty native home and daemon. Only thread
// metadata is changed; no personal daemon, authentication or model turn is used.
func TestOwnedNativeIdleNotifications(t *testing.T) {
	binary := os.Getenv("WEBMUX_TEST_OWNED_CODEX")
	if binary == "" {
		t.Skip("explicit disposable native Codex fixture not configured")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("absolute native executable required")
	}
	root, err := os.MkdirTemp("/tmp", "wm952-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err = os.MkdirAll(filepath.Join(home, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(root, "daemon.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	path := filepath.Join(root, "daemon.sock")
	command := exec.CommandContext(ctx, binary, "app-server", "--listen", "unix://"+path)
	command.Dir = root
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CODEX_HOME=" + filepath.Join(home, ".codex"), "TMPDIR=" + root, "LANG=C.UTF-8", "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_CACHE_HOME=" + filepath.Join(home, ".cache"), "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share")}
	command.Stdout, command.Stderr = log, log
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	defer func() {
		_ = command.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(time.Second):
			_ = command.Process.Kill()
			<-done
		}
	}()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if info, e := os.Stat(path); e == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		select {
		case e := <-done:
			done <- e // Keep cleanup's single wait result available.
			t.Fatal("owned daemon exited during startup", e)
		case <-ctx.Done():
			t.Fatal("owned daemon startup deadline")
		case <-ticker.C:
		}
	}
	reader, err := Dial(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if _, err = reader.List(ctx, ""); err != nil {
		t.Fatal("initial native metadata read", err)
	}
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	writer, response, err := dialer.DialContext(ctx, "ws://localhost/rpc", http.Header{})
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writer.SetReadLimit(maxMessage)
	deadline, _ := ctx.Deadline()
	_ = writer.SetReadDeadline(deadline)
	_ = writer.SetWriteDeadline(deadline)
	requestID := uint64(0)
	rpc := func(method string, params any) json.RawMessage {
		t.Helper()
		requestID++
		if e := writer.WriteJSON(map[string]any{"id": requestID, "method": method, "params": params}); e != nil {
			t.Fatal("owned metadata writer", e)
		}
		for n := 0; n <= maxNotifications; n++ {
			var reply struct {
				ID     uint64          `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  json.RawMessage `json:"error"`
			}
			if e := writer.ReadJSON(&reply); e != nil {
				t.Fatal("owned metadata writer response", e)
			}
			if reply.Method != "" {
				continue
			}
			if reply.ID != requestID || reply.Error != nil || reply.Result == nil {
				t.Fatal("owned metadata writer refused", method)
			}
			return reply.Result
		}
		t.Fatal("owned writer notification bound")
		return nil
	}
	rpc("initialize", map[string]any{"clientInfo": map[string]string{"name": "webmux952fixture", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}})
	if err = writer.WriteJSON(map[string]string{"method": "initialized"}); err != nil {
		t.Fatal(err)
	}
	var started struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(rpc("thread/start", map[string]any{"cwd": root, "approvalPolicy": "never", "sandbox": "read-only"}), &started) != nil || started.Thread.ID == "" {
		t.Fatal("owned private thread metadata unavailable")
	}
	for n := 0; n < maxNotifications+1; n++ {
		rpc("thread/name/set", map[string]string{"threadId": started.Thread.ID, "name": fmt.Sprintf("owned952-%d", n)})
	}
	if _, err = reader.List(ctx, ""); err != nil {
		t.Fatal("second native metadata read after idle updates", err)
	}
	// This owned thread has never started a model turn. Verify the real daemon
	// supplies a bounded status through the original includeTurns:false read.
	thread, err := reader.ReadThread(ctx, started.Thread.ID)
	if err != nil {
		t.Fatal("owned native thread status read", err)
	}
	if thread.ObservedStatus() != "idle" && thread.ObservedStatus() != "notLoaded" {
		t.Fatalf("never-run private thread has unexpected native status %q", thread.ObservedStatus())
	}
	if err = reader.current(); err != nil {
		t.Fatal("native endpoint incarnation changed", err)
	}
}
