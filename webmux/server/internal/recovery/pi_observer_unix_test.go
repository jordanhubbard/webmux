//go:build darwin || linux

package recovery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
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
	secondGate := make(chan struct{})
	arrived := make(chan string, 4)
	var release sync.Once
	var releaseSecond sync.Once
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider path: %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		n := calls.Add(1)
		arrived <- string(raw)
		wait := gate
		if n > 1 {
			wait = secondGate
		}
		select {
		case <-wait:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"done\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer func() {
		release.Do(func() { close(gate) })
		releaseSecond.Do(func() { close(secondGate) })
		provider.Close()
	}()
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
	const adviceID = "evaluator-native-go-pi-advice"
	const text = "WebMux independent evaluator: preserve the original fixture task and required validation."
	allow := func() error { return nil }
	if _, err := observer.sendAdvice(cmd.Process.Pid, status, adviceID, text, nil); !errors.Is(err, ErrPiNotDispatched) {
		t.Fatal("missing permit did not refuse input", err)
	}
	checks := 0
	revoked := func() error {
		checks++
		if checks > 1 {
			return errors.New("revoked")
		}
		return nil
	}
	if _, err := observer.sendAdvice(cmd.Process.Pid, status, adviceID, text, revoked); !errors.Is(err, ErrPiNotDispatched) || checks != 2 {
		t.Fatal("permit not checked immediately before write", checks, err)
	}
	wrong := status
	wrong.Generation = "a2530ae1-5803-4d2b-83f3-bdbfa19e022b"
	if _, err := observer.sendAdvice(cmd.Process.Pid, wrong, adviceID, text, allow); !errors.Is(err, ErrPiNotDispatched) {
		t.Fatal("stale generation accepted", err)
	}
	queued, err := observer.sendAdvice(cmd.Process.Pid, status, adviceID, text, allow)
	if err != nil || queued.Outcome != "queued" || queued.Digest != PiAdviceDigest(text) {
		t.Fatal("native advice was not queued", queued, err)
	}
	if calls.Load() != 1 {
		t.Fatal("queued advice started another provider request before active request completed")
	}
	readback, err := observer.adviceReceipt(cmd.Process.Pid, status, adviceID, text, allow)
	if err != nil || readback.Outcome != "queued" {
		t.Fatal("queued readback failed", readback, err)
	}
	release.Do(func() { close(gate) })
	select {
	case body := <-arrived:
		if !strings.Contains(body, text) {
			t.Fatal("next actual model request omitted native advice")
		}
	case <-ctx.Done():
		t.Fatal("next native provider request deadline")
	}
	readback, err = observer.adviceReceipt(cmd.Process.Pid, status, adviceID, text, allow)
	if err != nil || readback.Outcome != "journaled" || readback.Entry == "" {
		t.Fatal("native consumption receipt missing", readback, err)
	}
	if _, err := observer.adviceReceipt(cmd.Process.Pid, status, adviceID, text+" changed", allow); !errors.Is(err, ErrPiDeliveryUnknown) {
		t.Fatal("receipt accepted mismatched content", err)
	}
	again, err := observer.sendAdvice(cmd.Process.Pid, status, adviceID, text, allow)
	if err != nil || again != readback {
		t.Fatal("same native request did not resolve by readback", again, err)
	}
	releaseSecond.Do(func() { close(secondGate) })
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
	if calls.Load() != 2 {
		t.Fatal("native input was replayed", calls.Load())
	}
	observer.close()
	if _, err := observer.read(cmd.Process.Pid); err == nil {
		t.Fatal("closed native observer remained available")
	}
}
