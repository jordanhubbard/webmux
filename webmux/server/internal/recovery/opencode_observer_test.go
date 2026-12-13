package recovery

import (
	"context"
	"encoding/json"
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
	"testing"
	"time"
)

func TestOpenCodeObserverEligibilityAndStartupFraming(t *testing.T) {
	for _, version := range []string{openCodeV2Version, "opencode v2.5.1"} {
		for _, args := range [][]string{{}, {"--session", "ses_12345678"}, {"--standalone"}} {
			if !openCodeObserverEligible(version, args) {
				t.Fatalf("eligible arguments refused for %s: %v", version, args)
			}
		}
	}
	for _, args := range [][]string{{"--prompt", "original user request"}, {"--server", "http://localhost:4096"}, {"run", "task"}, {"--continue"}, {"--fork"}, {"../other-project"}, {"--session", "bad"}, {"--session"}, {"--auto=true"}, {"--unknown"}} {
		if openCodeObserverEligible("opencode v2.4.1", args) {
			t.Fatalf("unsafe/unqualified arguments admitted: %v", args)
		}
	}
	if openCodeObserverEligible("opencode v2.4.2", nil) {
		t.Fatal("unqualified version admitted")
	}
	output := &openCodeStartup{url: make(chan string, 1)}
	_, _ = output.Write([]byte("server listening on http://127.0.0.1:5"))
	select {
	case <-output.url:
		t.Fatal("partial port accepted")
	default:
	}
	_, _ = output.Write([]byte("3575\n"))
	select {
	case value := <-output.url:
		if value != "http://127.0.0.1:53575" {
			t.Fatal(value)
		}
	default:
		t.Fatal("complete native endpoint missing")
	}
}

func TestOpenCodeReceiptIdentityAndResponseBoundaries(t *testing.T) {
	expected := OpenCodeStatus{Session: "ses_12345678", Generation: strings.Repeat("a", 32), Directory: t.TempDir(), Phase: "active"}
	receipt := OpenCodeAdviceReceipt{ID: "dispatch", Generation: expected.Generation, Entry: openCodeMessageID("dispatch"), Digest: OpenCodeAdviceDigest("advice"), Outcome: "journaled"}
	if !VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "advice") {
		t.Fatal("valid receipt refused")
	}
	if VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "changed") {
		t.Fatal("changed advice accepted")
	}
	receipt.Step = &OpenCodeStepReceipt{Assistant: "msg_fixture", Delivered: 4, Started: 5, Settled: 7, Outcome: "completed"}
	if !VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "advice") {
		t.Fatal("matching delivered advice with step evidence was refused")
	}
	key, nonce := strings.Repeat("b", 32), strings.Repeat("c", 32)
	result := OpenCodeActionResult{Session: "fixture-terminal", Instance: expected.Generation, Nonce: nonce, Receipt: &receipt}
	result.MAC = workSourceMAC(key, result)
	if !VerifyOpenCodeActionResult(result, key, result.Session, result.Instance, nonce) {
		t.Fatal("signed OpenCode step evidence was refused")
	}
	receipt.Step.Outcome = "failed"
	if VerifyOpenCodeActionResult(result, key, result.Session, result.Instance, nonce) {
		t.Fatal("modified OpenCode step outcome retained its signature")
	}
	receipt.Outcome = "queued"
	if VerifyOpenCodeAdviceReceipt(receipt, expected, "dispatch", "advice") {
		t.Fatal("queued advice accepted with a settled step outcome")
	}
	for _, body := range []string{`{"data":null}`, `{"data":{}} {"data":{}}`, `{"data":{},"unexpected":true}`, strings.Repeat("x", 129<<10)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, body) }))
		o := &openCodeObserver{base: server.URL, done: make(chan struct{}), client: server.Client()}
		var value map[string]any
		if _, err := o.request(context.Background(), "GET", "/", nil, &value); err == nil {
			t.Errorf("invalid envelope accepted: %.50s", body)
		}
		server.Close()
	}
}

func TestOfficialOpenCodeObserverSteering(t *testing.T) {
	if os.Getenv("WEBMUX_QUALIFY_OPENCODE") != "1" {
		t.Skip("set WEBMUX_QUALIFY_OPENCODE=1 for official OpenCode 2.4.1")
	}
	for _, test := range []struct {
		name   string
		status int
	}{
		{"completed", http.StatusOK},
		{"failed", http.StatusBadRequest},
		{"retried", http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			testOfficialOpenCodeObserverSteering(t, test.status)
		})
	}
}

func testOfficialOpenCodeObserverSteering(t *testing.T, providerStatus int) {
	t.Helper()
	binary, err := exec.LookPath("opencode")
	if err != nil {
		t.Fatal(err)
	}
	version, err := cliOutput(binary, "--version")
	if err != nil || version != "opencode v2.4.1" {
		t.Fatalf("official version: %s, %v", version, err)
	}
	var mu sync.Mutex
	var requests []string
	first, second, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		var request struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(raw, &request)
		title := len(request.Messages) > 0 && request.Messages[0].Role == "system" && strings.HasPrefix(fmt.Sprint(request.Messages[0].Content), "You name conversations")
		number := 0
		if !title {
			mu.Lock()
			requests = append(requests, string(raw))
			number = len(requests)
			mu.Unlock()
		}
		if number == 1 {
			close(first)
			select {
			case <-release:
			case <-time.After(15 * time.Second):
				return
			}
		}
		if number == 2 && providerStatus != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(providerStatus)
			io.WriteString(w, `{"error":{"message":"fixture provider refusal","type":"fixture"}}`)
			if providerStatus == http.StatusBadRequest {
				close(second)
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, choice := range []map[string]any{{"index": 0, "delta": map[string]string{"role": "assistant", "content": "fixture response"}, "finish_reason": nil}, {"index": 0, "delta": map[string]string{}, "finish_reason": "stop"}} {
			chunk, _ := json.Marshal(map[string]any{"id": "chatcmpl-fixture", "object": "chat.completion.chunk", "created": 1, "model": "fixture", "choices": []any{choice}})
			fmt.Fprintf(w, "data: %s\n\n", chunk)
		}
		io.WriteString(w, "data: [DONE]\n\n")
		if number == 2 || number == 3 && providerStatus == http.StatusServiceUnavailable {
			close(second)
		}
	}))
	home, cwd := t.TempDir(), t.TempDir()
	config := map[string]any{"model": "fixture/coder", "providers": map[string]any{"fixture": map[string]any{"name": "WebMux fixture", "package": "@opencode/ai/providers/openai-compatible", "settings": map[string]any{"baseURL": model.URL + "/v1"}, "models": map[string]any{"coder": map[string]any{"modelID": "fixture", "capabilities": map[string]any{"tools": false, "input": []string{"text"}, "output": []string{"text"}}, "limit": map[string]int{"context": 32768, "output": 1024}}}}}}
	raw, _ := json.Marshal(config)
	if err := os.WriteFile(filepath.Join(cwd, "opencode.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "OPENCODE_CONFIG_DIR=" + filepath.Join(home, "config/opencode"), "OPENCODE_DISABLE_MODELS_FETCH=true"}
	o, args, err := newOpenCodeObserver(binary, version, cwd, nil, env)
	if err != nil {
		releaseOnce.Do(func() { close(release) })
		model.Close()
		t.Fatal(err)
	}
	defer func() { releaseOnce.Do(func() { close(release) }); o.close(); model.Close() }()
	if len(args) != 4 || args[0] != "--server" || args[2] != "--session" || args[3] != o.session {
		t.Fatalf("native launch: %v", args)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	idle, err := o.read(ctx)
	if err != nil || idle.Phase != "idle" {
		t.Fatalf("initial state: %v %v", idle, err)
	}
	if _, err := o.sendAdvice(ctx, idle, "idle-refusal", "must not start", func() error { return nil }); err != ErrOpenCodeNotDispatched {
		t.Fatalf("idle advice: %v", err)
	}
	var initial map[string]any
	if _, err = o.request(ctx, "POST", "/api/session/"+o.session+"/prompt", map[string]string{"text": "Initial fixture task"}, &initial); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal("initial model request missing")
	}
	active, err := o.read(ctx)
	if err != nil || active.Phase != "active" {
		t.Fatalf("active state: %v %v", active, err)
	}
	other, _, err := newOpenCodeObserver(binary, version, cwd, []string{"--session", o.session}, env)
	if other != nil {
		other.close()
	}
	if other != nil || !errors.Is(err, errOpenCodeConversationOwner) {
		t.Fatalf("a second backend obtained the active conversation: %v", err)
	}
	if current, err := o.read(ctx); err != nil || current != active {
		t.Fatalf("refusing the second owner disturbed the active backend: %v %v", current, err)
	}
	text := "WEBMUX_NATIVE_GO_STEER_FIXTURE"
	receipt, err := o.sendAdvice(ctx, active, "native-control", text, func() error { return nil })
	if err != nil || receipt.Outcome != "queued" || !VerifyOpenCodeAdviceReceipt(receipt, active, "native-control", text) {
		t.Fatalf("native admission: %v %v", receipt, err)
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-second:
	case <-ctx.Done():
		t.Fatal("steering did not reach next native model request")
	}
	mu.Lock()
	captured := append([]string(nil), requests...)
	mu.Unlock()
	wantCalls := 2
	if providerStatus == http.StatusServiceUnavailable {
		wantCalls++
	}
	if len(captured) != wantCalls || strings.Contains(captured[0], text) {
		t.Fatalf("native model steering membership: requests=%d", len(captured))
	}
	for _, request := range captured[1:] {
		if !strings.Contains(request, text) {
			t.Fatal("native model request omitted the steering input")
		}
	}
	for tries := 0; tries < 30; tries++ {
		receipt, err = o.adviceReceipt(ctx, active, "native-control", text, func() error { return nil })
		if err == nil && receipt.Outcome == "journaled" && receipt.Step != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	wantOutcome := "completed"
	if providerStatus == http.StatusBadRequest {
		wantOutcome = "failed"
	}
	if err != nil || receipt.Outcome != "journaled" || receipt.Step == nil ||
		receipt.Step.Outcome != wantOutcome || !VerifyOpenCodeAdviceReceipt(receipt, active, "native-control", text) {
		t.Fatalf("native consumed receipt: %v %v", receipt, err)
	}
	stale := active
	stale.Generation = strings.Repeat("b", 32)
	if _, err = o.sendAdvice(ctx, stale, "stale", "must not send", func() error { return nil }); err != ErrOpenCodeNotDispatched {
		t.Fatalf("stale generation: %v", err)
	}
	if _, err = o.sendAdvice(ctx, active, "revoked", "must not send", func() error { return ErrOpenCodeNotDispatched }); err != ErrOpenCodeNotDispatched {
		t.Fatalf("revoked advice: %v", err)
	}
	o.close()
	reopened, _, err := newOpenCodeObserver(binary, version, cwd, []string{"--session", active.Session}, env)
	if err != nil {
		t.Fatalf("the original conversation remained claimed after backend exit: %v", err)
	}
	defer reopened.close()
	if reopened.session != active.Session {
		t.Fatal("the replacement backend opened a different conversation")
	}
}
