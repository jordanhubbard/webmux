//go:build darwin || linux

package recovery

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Opt-in native integration: no production credentials, settings or paid calls.
// The PTY qualifier separately covers actual interactive UI behavior.
func TestPiOfficialNativeObserver(t *testing.T) {
	if os.Getenv("WEBMUX_TEST_NATIVE_PI") != "1" {
		t.Skip("set WEBMUX_TEST_NATIVE_PI=1 to use installed official Pi")
	}
	binary, err := exec.LookPath("pi")
	if err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command(binary, "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "0.84.2" {
		t.Fatal("native Pi 0.84.2 required")
	}
	root := t.TempDir()
	gate := make(chan struct{})
	arrived := make(chan struct{}, 1)
	var release sync.Once
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider path: %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		select {
		case arrived <- struct{}{}:
		default:
		}
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"done\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer func() { release.Do(func() { close(gate) }); provider.Close() }()
	models := fmt.Sprintf(`{"providers":{"fixture":{"baseUrl":%q,"api":"openai-completions","apiKey":"fixture-only","models":[{"id":"fixture","reasoning":false,"contextWindow":32000,"maxTokens":1000}]}}}`, provider.URL+"/v1")
	if err := os.WriteFile(filepath.Join(root, "models.json"), []byte(models), 0600); err != nil {
		t.Fatal(err)
	}
	observer := newPiObserver("0.84.2", nil)
	if observer == nil {
		t.Fatal("observer unavailable")
	}
	defer observer.close()
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, binary, "--offline", "--no-extensions", "--no-context-files", "--no-skills", "--no-prompt-templates", "--no-themes", "-e", observer.extension, "--provider", "fixture", "--model", "fixture", "--session-dir", filepath.Join(root, "sessions"), "--no-tools", "--print", "Reply briefly")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "PI_CODING_AGENT_DIR=" + root, "PI_OFFLINE=1", "TERM=dumb"}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			<-done
		}
	}()
	select {
	case <-arrived:
	case err := <-done:
		finished = true
		t.Fatalf("Pi exited before provider request: %v", err)
	case <-ctx.Done():
		t.Fatal("native provider request deadline")
	}
	status, err := observer.read(cmd.Process.Pid)
	if err != nil || status.Phase != "active" || status.Run == "" || status.Session == "" {
		t.Fatalf("native observation failed: %+v %v", status, err)
	}
	if _, err := observer.read(cmd.Process.Pid + 1); err == nil {
		t.Fatal("accepted wrong native listener PID")
	}
	release.Do(func() { close(gate) })
	select {
	case err := <-done:
		finished = true
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("native completion deadline")
	}
	if piObservedStateFile(status, root) == "" {
		raw, readErr := os.ReadFile(status.File)
		t.Fatalf("native Pi journal did not validate: status=%+v read=%v journal=%s", status, readErr, raw)
	}
	observer.close()
	if _, err := observer.read(cmd.Process.Pid); err == nil {
		t.Fatal("closed native observer remained available")
	}
}
