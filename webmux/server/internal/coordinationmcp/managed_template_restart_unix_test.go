//go:build darwin || linux

package coordinationmcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Only the fixture's native model turns reach this loopback provider. Holding
// their responses gives the restart test real in-progress native turns/goals,
// without a paid model, shell work or another account's provider configuration.
type managedRestartModel struct {
	url      string
	started  chan struct{}
	release  chan struct{}
	once     sync.Once
	requests atomic.Int32
	titles   atomic.Int32
}

func newManagedRestartModel(t *testing.T) *managedRestartModel {
	t.Helper()
	m := &managedRestartModel{started: make(chan struct{}, 2), release: make(chan struct{})}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/responses" {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		if err != nil {
			http.Error(w, "fixture request too large", http.StatusRequestEntityTooLarge)
			return
		}
		var prompt struct {
			Instructions string `json:"instructions"`
			Input        []struct {
				Role    string `json:"role"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
		_ = json.Unmarshal(body, &prompt)
		texts := []string{}
		for _, item := range prompt.Input {
			for _, part := range item.Content {
				texts = append(texts, part.Text)
			}
		}
		text := strings.Join(texts, " ")
		// Native TUI title generation appends its own final user message to the
		// original context. Match that observed title-only contract and
		// the exact owned prompt; do not excuse arbitrary extra work requests.
		lastText := ""
		lastRole := ""
		if len(prompt.Input) != 0 {
			last := prompt.Input[len(prompt.Input)-1]
			lastRole = last.Role
			for _, part := range last.Content {
				lastText += part.Text
			}
		}
		if lastRole == "user" &&
			strings.Contains(lastText, "Do not use quotes, markdown, or trailing punctuation.") &&
			strings.Contains(lastText, "Do not answer the request.") &&
			strings.HasSuffix(strings.TrimSpace(lastText), "User prompt:\nWait for the private fixture provider response; this is the only requested task.") {
			if m.titles.Add(1) > 4 {
				http.Error(w, "unexpected repeated title inference", http.StatusConflict)
				return
			}
			writeManagedFixtureResponse(w, "Owned restart fixture")
			return
		}
		request := m.requests.Add(1)
		if request > 2 {
			roles := []string{}
			for _, item := range prompt.Input {
				roles = append(roles, item.Role)
			}
			t.Logf("unexpected fixture inference %d: roles=%v title_contract=%v owned_prompt=%v", request, roles, strings.Contains(text, "Do not answer the request."), strings.Contains(text, "User prompt:\nWait for the private fixture provider response; this is the only requested task."))
			http.Error(w, "unexpected fixture inference", http.StatusConflict)
			return
		}
		select {
		case m.started <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		select {
		case <-m.release:
		case <-r.Context().Done():
			return
		}
		writeManagedFixtureResponse(w, "Owned restart fixture complete.")
	}))
	m.url = s.URL
	t.Cleanup(func() { m.once.Do(func() { close(m.release) }); s.Close() })
	return m
}

func writeManagedFixtureResponse(w http.ResponseWriter, text string) {
	id := "owned-" + rand.Text()
	w.Header().Set("Content-Type", "text/event-stream")
	rows := []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": id}},
		{"type": "response.output_item.done", "item": map[string]any{"type": "message", "id": id + "-message", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": text}}}},
		{"type": "response.completed", "response": map[string]any{"id": id, "usage": map[string]int{"input_tokens": 17, "output_tokens": 3, "total_tokens": 20}}},
	}
	for _, row := range rows {
		raw, _ := json.Marshal(row)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", row["type"], raw)
	}
}

func (m *managedRestartModel) holdOwnedJobs(t *testing.T, ctx context.Context, rpc *bindingProbeRPC, threads []string) func() {
	t.Helper()
	type ownedJob struct {
		thread, turn string
		goal         map[string]json.RawMessage
	}
	jobs := []ownedJob{}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		for _, job := range jobs {
			if _, err := rpc.call(cleanup, "thread/goal/set", map[string]any{"threadId": job.thread, "objective": "Preserve this owned fixture goal across WebMux restart.", "status": "paused", "origin": "user"}); err != nil {
				t.Errorf("pause owned fixture goal for teardown: %v", err)
			}
		}
		m.once.Do(func() { close(m.release) })
		for _, job := range jobs {
			for {
				raw, err := rpc.call(cleanup, "thread/turns/list", map[string]any{"threadId": job.thread, "limit": 1, "sortDirection": "desc", "itemsView": "summary"})
				var result struct {
					Data []struct {
						ID     string `json:"id"`
						Status string `json:"status"`
					} `json:"data"`
				}
				if err == nil && json.Unmarshal(raw, &result) == nil && len(result.Data) == 1 && result.Data[0].ID == job.turn && result.Data[0].Status == "completed" {
					break
				}
				if cleanup.Err() != nil {
					t.Errorf("owned fixture turn did not finish during teardown: %v", err)
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		t.Logf("loopback provider handled %d original work requests and %d bounded native title requests; no paid provider requests", m.requests.Load(), m.titles.Load())
	})
	for _, thread := range threads {
		raw, err := rpc.call(ctx, "turn/start", map[string]any{"threadId": thread, "input": []map[string]string{{"type": "text", "text": "Wait for the private fixture provider response; this is the only requested task."}}})
		var started struct {
			Turn struct {
				ID string `json:"id"`
			} `json:"turn"`
		}
		if err != nil || json.Unmarshal(raw, &started) != nil || started.Turn.ID == "" {
			t.Fatal("owned native turn not started", err)
		}
		select {
		case <-m.started:
		case <-ctx.Done():
			t.Fatal("owned inference did not reach loopback provider")
		}
		raw, err = rpc.call(ctx, "thread/goal/set", map[string]any{"threadId": thread, "objective": "Preserve this owned fixture goal across WebMux restart.", "status": "active", "origin": "user"})
		var goal struct {
			Goal map[string]json.RawMessage `json:"goal"`
		}
		if err != nil || json.Unmarshal(raw, &goal) != nil || string(goal.Goal["status"]) != `"active"` {
			t.Fatal("owned goal unavailable", err)
		}
		jobs = append(jobs, ownedJob{thread, started.Turn.ID, goal.Goal})
	}
	return func() {
		for _, job := range jobs {
			raw, err := rpc.call(ctx, "thread/goal/get", map[string]any{"threadId": job.thread})
			var goal struct {
				Goal map[string]json.RawMessage `json:"goal"`
			}
			if err != nil || json.Unmarshal(raw, &goal) != nil {
				t.Fatal("original fixture goal lost", err)
			}
			for _, field := range []string{"threadId", "createdAt", "objective", "status"} {
				if len(job.goal[field]) == 0 || !bytes.Equal(job.goal[field], goal.Goal[field]) {
					t.Fatal("original goal changed across service restart", field)
				}
			}
			raw, err = rpc.call(ctx, "thread/turns/list", map[string]any{"threadId": job.thread, "limit": 1, "sortDirection": "desc", "itemsView": "summary"})
			var turns struct {
				Data []struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"data"`
			}
			if err != nil || json.Unmarshal(raw, &turns) != nil || len(turns.Data) != 1 || turns.Data[0].ID != job.turn || turns.Data[0].Status != "inProgress" {
				t.Fatal("original active turn changed", err, string(raw))
			}
		}
		if m.requests.Load() != 2 {
			t.Fatal("unexpected extra native model request", m.requests.Load())
		}
		if m.titles.Load() > 4 {
			t.Fatal("unexpected repeated native title requests", m.titles.Load())
		}
	}
}

func qualifyManagedServiceRestart(t *testing.T, ctx context.Context, root, codexHome, socket, before, after string, verify func()) {
	t.Helper()
	assets := filepath.Join(root, "service-assets")
	if err := os.MkdirAll(filepath.Join(assets, "web"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "web", "index.html"), []byte("<!doctype html><title>Owned headless restart fixture</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(assets, "config.defaults"), os.DirFS(filepath.Join("..", "..", "..", "config.defaults"))); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "service-home")
	config := filepath.Join(home, "config")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "service-user"), 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"auth.yaml":          "auth:\n  mode: none\n  users: []\n",
		"operation.yaml":     "version: 1\nmode: coordinator\n",
		"codex-runtime.yaml": fmt.Sprintf("version: 1\nwebmux_owner: anonymous\nnative_uid: %d\nsocket_path: %q\nallow_messages: true\nreservations:\n  - path: %q\n    application_id: restart-fixture\n", os.Geteuid(), socket, filepath.Join(root, "restart-reservations.json")),
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(config, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "restart-reservations.json"), []byte(`{"contract":"cooperating-session-reservations/v1","application_id":"restart-fixture","catalog":"codex","complete":true,"excluded_session_ids":[],"private_roots":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	type service struct {
		cmd     *exec.Cmd
		done    chan error
		output  *bindingViewerOutput
		stopped bool
	}
	start := func(binary string) *service {
		p := &service{cmd: exec.Command(binary, "-root", assets, "-home", home, "-listen", "127.0.0.1:0"), done: make(chan error, 1), output: &bindingViewerOutput{}}
		p.cmd.Env = []string{"HOME=" + filepath.Join(root, "service-user"), "CODEX_HOME=" + codexHome, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + root}
		p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		p.cmd.Stdout = p.output
		p.cmd.Stderr = p.output
		if err := p.cmd.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { p.done <- p.cmd.Wait() }()
		t.Cleanup(func() {
			if !p.stopped {
				_ = p.cmd.Process.Kill()
				<-p.done
			}
		})
		pattern := regexp.MustCompile(`url=http://127\.0\.0\.1:([0-9]+)`)
		client := &http.Client{Timeout: time.Second}
		for deadline := time.Now().Add(12 * time.Second); ; {
			select {
			case err := <-p.done:
				p.stopped = true
				t.Fatal("owned service exited", err, p.output.text())
			default:
			}
			match := pattern.FindStringSubmatch(p.output.text())
			if len(match) == 2 {
				r, err := client.Get("http://127.0.0.1:" + match[1] + "/api/health")
				if err == nil {
					r.Body.Close()
					if r.StatusCode == 200 {
						break
					}
				}
			}
			if time.Now().After(deadline) {
				t.Fatal("owned service not healthy", p.output.text())
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
		return p
	}
	stop := func(p *service) {
		if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-p.done:
			p.stopped = true
			if err != nil {
				t.Fatal("owned service shutdown", err, p.output.text())
			}
		case <-time.After(12 * time.Second):
			t.Fatal("owned service did not stop")
		}
	}
	t.Log("verifying original jobs before WebMux startup")
	verify()
	first := start(before)
	verify()
	stop(first)
	verify() // Native jobs and private signing pipes outlive the WebMux process.
	if err := os.WriteFile(filepath.Join(config, "operation.yaml"), []byte("version: 1\nmode: terminal\n"), 0600); err != nil {
		t.Fatal(err)
	}
	beforeTerminal, err := os.ReadFile(filepath.Join(codexHome, ".webmux-mcp-template.json"))
	if err != nil {
		t.Fatal(err)
	}
	terminal := start(after)
	verify()
	stop(terminal)
	afterTerminal, err := os.ReadFile(filepath.Join(codexHome, ".webmux-mcp-template.json"))
	if err != nil || !bytes.Equal(beforeTerminal, afterTerminal) {
		t.Fatal("Terminal mode changed managed helper", err)
	}
	if err := os.WriteFile(filepath.Join(config, "operation.yaml"), []byte("version: 1\nmode: coordinator\n"), 0600); err != nil {
		t.Fatal(err)
	}
	second := start(after)
	for deadline := time.Now().Add(12 * time.Second); ; {
		raw, err := os.ReadFile(filepath.Join(codexHome, ".webmux-mcp-template.json"))
		var record struct {
			Current struct {
				Command string `json:"command"`
			} `json:"current"`
		}
		if err == nil && json.Unmarshal(raw, &record) == nil && record.Current.Command == after {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("service startup did not refresh owned helper", second.output.text())
		}
		time.Sleep(50 * time.Millisecond)
	}
	verify()
	stop(second)
	verify()
	t.Logf("actual WebMux service processes %d/%d/%d stopped cleanly; Terminal mode retained helper; original active goals, turns and private grants survived automatic helper upgrade", first.cmd.Process.Pid, terminal.cmd.Process.Pid, second.cmd.Process.Pid)
}
