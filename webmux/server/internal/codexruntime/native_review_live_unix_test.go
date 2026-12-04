//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// This opt-in starts only a disposable app-server process under a fresh
// CODEX_HOME, using a loopback deterministic Responses provider and no keys.
// It never connects to or restarts the user's shared daemon.
func TestNativeReviewIsolatedExecutable(t *testing.T) {
	if os.Getenv("WEBMUX_ISOLATED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("isolated native executable qualification requires explicit opt-in")
	}
	binary := os.Getenv("WEBMUX_CODEX_BINARY")
	if !filepath.IsAbs(binary) {
		t.Fatal("pin an absolute native executable")
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	version, err := exec.Command(binary, "--version").Output()
	if err != nil {
		t.Fatal("native version read failed")
	}
	t.Logf("isolated native executable %s sha256=%s", strings.TrimSpace(string(version)), hex.EncodeToString(sum[:]))
	base := os.Getenv("WEBMUX_NATIVE_FIXTURE_ROOT")
	if !filepath.IsAbs(base) {
		t.Fatal("isolated native fixture requires an owner-private state directory outside system temp")
	}
	if err = os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	if !protectedPath(base) {
		t.Fatal("fixture state ancestry must match installed owner-protected socket contract")
	}
	root, err := os.MkdirTemp(base, "run-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	home := filepath.Join(root, "home")
	workspace := filepath.Join(root, "workspace")
	for _, p := range []string{home, workspace} {
		if err = os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var providerCalls atomic.Int64
	marker := "NATIVE_OWNER_REVIEW_FRESH_INPUT_OK"
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/responses" {
			http.Error(w, "fixture route", 404)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("isolated provider received a credential")
		}
		requestRaw, readErr := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024+1))
		if readErr != nil || len(requestRaw) > 4*1024*1024 {
			t.Error("bounded isolated provider request")
			return
		}
		var packet struct {
			Input []struct {
				Role    string `json:"role"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"input"`
		}
		if json.Unmarshal(requestRaw, &packet) != nil {
			t.Error("isolated provider request shape")
			return
		}
		lastUser := ""
		for _, item := range packet.Input {
			if item.Role == "user" {
				lastUser = ""
				for _, part := range item.Content {
					lastUser += part.Text
				}
			}
		}
		n := providerCalls.Add(1)
		if n == 3 && !strings.Contains(lastUser, "A distinct synthetic instruction after cancellation") {
			t.Error("native explicit start did not select its new item")
		}
		if n == 4 && !strings.Contains(lastUser, "Retained older fixture input") {
			t.Error("native continuation was not the already-admitted older fixture item")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		var item map[string]any
		switch n {
		case 1, 3, 4:
			text := "NATIVE_SEED_OK"
			if n == 3 {
				text = marker
			}
			if n == 4 {
				text = "NATIVE_ALREADY_ADMITTED_QUEUE_CONSUMED"
			}
			item = map[string]any{"type": "message", "id": fmt.Sprintf("msg-%d", n), "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}}
		case 2:
			arguments, _ := json.Marshal(map[string]any{"cmd": "printf NEVER_AUTOMATICALLY_APPROVED > " + filepath.Join(workspace, "must-not-exist"), "sandbox_permissions": "require_escalated", "justification": "Disposable native review routing test; decline this command"})
			item = map[string]any{"type": "function_call", "call_id": "native-decision", "name": "exec_command", "arguments": string(arguments)}
		default:
			t.Error("native provider unexpectedly repeated a turn")
			http.Error(w, "fixture exhausted", 500)
			return
		}
		events := []any{map[string]any{"type": "response.output_item.done", "item": item}, map[string]any{"type": "response.completed", "response": map[string]any{"id": fmt.Sprintf("response-%d", n), "usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0}}}}
		for _, e := range events {
			raw, _ := json.Marshal(e)
			fmt.Fprintf(w, "data: %s\n\n", raw)
		}
	}))
	defer model.Close()
	config := fmt.Sprintf("model = \"mock-model\"\nmodel_provider = \"fixture\"\napproval_policy = \"on-request\"\napprovals_reviewer = \"user\"\nsandbox_mode = \"read-only\"\nthread_unload_delay_secs = 1\n[model_providers.fixture]\nname = \"Isolated fixture\"\nbase_url = %q\nwire_api = \"responses\"\nrequires_openai_auth = false\nrequest_max_retries = 0\nstream_max_retries = 0\n[analytics]\nenabled = false\n", model.URL+"/v1")
	if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(root, "native.sock")
	log, err := os.OpenFile(filepath.Join(root, "native.log"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.Command(binary, "app-server", "--listen", "unix://"+socket)
	cmd.Dir = workspace
	cmd.Stdout = log
	cmd.Stderr = log
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "CODEX_HOME=") || strings.HasPrefix(e, "OPENAI_API_KEY=") || strings.HasPrefix(e, "OPENAI_BASE_URL=") {
			continue
		}
		cmd.Env = append(cmd.Env, e)
	}
	cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cmd.Process.Kill()
		cmd.Wait()
		if report := os.Getenv("WEBMUX_NATIVE_FIXTURE_REPORT_DIR"); filepath.IsAbs(report) {
			if os.MkdirAll(report, 0700) == nil {
				if raw, e := os.ReadFile(filepath.Join(root, "native.log")); e == nil {
					os.WriteFile(filepath.Join(report, "native-runtime-private.log"), raw, 0600)
				}
			}
		}
	}()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if info, e := os.Stat(socket); e == nil && info.Mode()&os.ModeSocket != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("isolated native socket startup deadline")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Match the installed protected control-socket mode on this disposable
	// listener; do not relax the production client's endpoint checks.
	if err = os.Chmod(socket, 0600); err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{NetDialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	control, _, err := dialer.Dial("ws://localhost", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	var sequence int64
	completed := map[string]string{}
	rpc := func(method string, params any) json.RawMessage {
		sequence++
		id := sequence
		control.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := control.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		control.SetReadDeadline(time.Now().Add(10 * time.Second))
		for {
			var m map[string]json.RawMessage
			if err := control.ReadJSON(&m); err != nil {
				t.Fatal("isolated control read", method, err)
			}
			if m["method"] != nil {
				var method string
				json.Unmarshal(m["method"], &method)
				if method == "turn/completed" {
					var p struct {
						ThreadID string `json:"threadId"`
						Turn     struct {
							ID     string `json:"id"`
							Status string `json:"status"`
						} `json:"turn"`
					}
					if json.Unmarshal(m["params"], &p) == nil {
						completed[p.Turn.ID] = p.Turn.Status
					}
				}
				continue
			}
			var got int64
			if json.Unmarshal(m["id"], &got) != nil || got != id {
				t.Fatal("isolated control correlation")
			}
			if m["error"] != nil {
				if report := os.Getenv("WEBMUX_NATIVE_FIXTURE_REPORT_DIR"); filepath.IsAbs(report) {
					os.MkdirAll(report, 0700)
					os.WriteFile(filepath.Join(report, "native-rpc-error-private.json"), m["error"], 0600)
				}
				var e struct {
					Code int `json:"code"`
				}
				json.Unmarshal(m["error"], &e)
				t.Fatalf("isolated native %s rejected code %d", method, e.Code)
			}
			return m["result"]
		}
	}
	rpc("initialize", map[string]any{"clientInfo": map[string]any{"name": "webmux_isolated_qualification", "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}})
	var start struct {
		Thread Thread `json:"thread"`
	}
	if json.Unmarshal(rpc("thread/start", map[string]any{"cwd": workspace, "approvalPolicy": "on-request", "sandbox": "read-only", "ephemeral": false}), &start) != nil || start.Thread.ID == "" {
		t.Fatal("isolated native fixture creation")
	}
	target := start.Thread
	var seed struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(rpc("turn/start", map[string]any{"threadId": target.ID, "input": []any{map[string]any{"type": "text", "text": "Synthetic seed", "text_elements": []any{}}}}), &seed) != nil || seed.Turn.ID == "" {
		t.Fatal("isolated seed turn identity")
	}
	for end := time.Now().Add(20 * time.Second); completed[seed.Turn.ID] == "" && time.Now().Before(end); {
		rpc("thread/read", map[string]any{"threadId": target.ID, "includeTurns": false})
		time.Sleep(20 * time.Millisecond)
	}
	if completed[seed.Turn.ID] != "completed" {
		t.Fatal("native seed turn completion event not observed")
	}
	seedVerified := false
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); {
		detail := rpc("thread/read", map[string]any{"threadId": target.ID, "includeTurns": true})
		if nativeFixtureCompletedTurn(detail, seed.Turn.ID, "NATIVE_SEED_OK") {
			seedVerified = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !seedVerified {
		t.Fatal("isolated seed completion was not independently observed")
	}

	waitThread := func(want string) {
		end := time.Now().Add(20 * time.Second)
		for time.Now().Before(end) {
			raw := rpc("thread/read", map[string]any{"threadId": target.ID, "includeTurns": false})
			var v struct {
				Thread Thread `json:"thread"`
			}
			if json.Unmarshal(raw, &v) == nil && v.Thread.ID == target.ID && v.Thread.ObservedStatus() == want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("isolated fixture status did not become %s", want)
	}
	waitThread("idle")
	rpc("thread/unsubscribe", map[string]any{"threadId": target.ID})
	waitThread("notLoaded")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := DialForOwnerReviews(ctx, socket)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	source := producer(t, "isolated-fixture", []string{}, []string{})
	catalog, err := NewAuthorizedCatalog(client, Enrollment{WebMuxOwner: "fixture-owner", NativeUID: uint32(os.Geteuid()), Reservations: []ReservationSource{source}})
	if err != nil {
		t.Fatal(err)
	}
	admitted, err := catalog.QueueMessage(ctx, "fixture-owner", target, "one-native-original", "Synthetic instruction requiring a native decision", allow)
	if err != nil || admitted.ClientMessageID != "one-native-original" {
		t.Fatal("isolated unloaded queue admission", err)
	}
	var question NativeReview
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); {
		rows, e := catalog.PendingReviews(ctx, "fixture-owner", target.ID, allow)
		if e != nil {
			t.Fatal(e)
		}
		if len(rows) > 0 {
			if len(rows) != 1 || rows[0].ThreadID != target.ID || rows[0].Method != "item/commandExecution/requestApproval" {
				t.Fatal("isolated native question identity/schema")
			}
			question = rows[0]
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if question.ID == "" {
		t.Fatal("actual native human question was not observed")
	}
	if report := os.Getenv("WEBMUX_NATIVE_FIXTURE_REPORT_DIR"); filepath.IsAbs(report) {
		os.MkdirAll(report, 0700)
		raw, _ := json.Marshal(question)
		os.WriteFile(filepath.Join(report, "native-question-private.json"), raw, 0600)
	}
	time.Sleep(6 * time.Second)
	response, err := catalog.RespondReview(ctx, "fixture-owner", target.ID, question.ID, json.RawMessage(`{"decision":"cancel"}`), allow)
	if err != nil || !response.ResponseSubmitted {
		t.Fatal("actual native owner cancel transport", err)
	}
	waitThread("idle")
	// Preserve another already-admitted fixture item while automatic
	// consumption is paused. The next invocation must start only its new ID.
	old := rpc("thread/queue/add", map[string]any{"threadId": target.ID, "clientUserMessageId": "retained-old-original", "input": []any{map[string]any{"type": "text", "text": "Retained older fixture input; do not select this item", "text_elements": []any{}}}})
	var oldAck struct {
		Queued struct {
			ID string `json:"id"`
		} `json:"queuedSubmission"`
	}
	if json.Unmarshal(old, &oldAck) != nil || oldAck.Queued.ID == "" {
		t.Fatal("older fixture queue admission")
	}
	// A distinct fresh instruction after explicit cancellation is not a replay
	// of the canceled original and must not run the declined command.
	fresh, err := catalog.QueueMessage(ctx, "fixture-owner", target, "distinct-fresh-original", "A distinct synthetic instruction after cancellation; reply with the completion marker", allow)
	if err != nil || fresh.ClientMessageID != "distinct-fresh-original" || fresh.StartOutcome != "acknowledged" || fresh.StartedTurnID == "" {
		t.Fatal("fresh native instruction after cancellation", err)
	}
	waitThread("idle")
	var detail json.RawMessage
	freshVerified := false
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); {
		detail = rpc("thread/read", map[string]any{"threadId": target.ID, "includeTurns": true})
		var observed struct {
			Thread struct {
				Turns []struct {
					ID     string          `json:"id"`
					Status string          `json:"status"`
					Items  json.RawMessage `json:"items"`
				} `json:"turns"`
			} `json:"thread"`
		}
		if json.Unmarshal(detail, &observed) == nil {
			for _, turn := range observed.Thread.Turns {
				if turn.ID == fresh.StartedTurnID && turn.Status == "completed" && strings.Contains(string(turn.Items), marker) {
					freshVerified = true
				}
			}
		}
		if freshVerified {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !freshVerified {
		q, e := client.QueueEvidence(context.Background(), target.ID, "", allow)
		t.Logf("post-cancel native provider_calls=%d queued_items=%d evidence_error=%v", providerCalls.Load(), len(q.Data), e)
		if report := os.Getenv("WEBMUX_NATIVE_FIXTURE_REPORT_DIR"); filepath.IsAbs(report) {
			os.WriteFile(filepath.Join(report, "post-cancel-thread-private.json"), detail, 0600)
		}
		t.Fatal("actual native persisted completion marker not observed")
	}
	if _, e := os.Stat(filepath.Join(workspace, "must-not-exist")); !os.IsNotExist(e) {
		t.Fatal("declined fixture command executed")
	}
	// Starting this new item permits the native service's normal subsequent
	// processing of other already-admitted work. This is not a resend by this
	// adapter and must not be suppressed by a bridge history veto.
	for end := time.Now().Add(5 * time.Second); providerCalls.Load() < 4 && time.Now().Before(end); {
		time.Sleep(100 * time.Millisecond)
	}
	if providerCalls.Load() != 4 {
		t.Fatal("native execution count was not exact", providerCalls.Load())
	}
	t.Log("verified isolated native notLoaded -> exact queue admission -> native human command question -> delayed offered cancel; distinct exact-start turn persisted its own completion, native subsequently consumed another previously admitted item, and canceled command did not execute")
}

func nativeFixtureCompletedTurn(raw json.RawMessage, id, marker string) bool {
	var observed struct {
		Thread struct {
			Turns []struct {
				ID     string          `json:"id"`
				Status string          `json:"status"`
				Items  json.RawMessage `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &observed) != nil {
		return false
	}
	for _, turn := range observed.Thread.Turns {
		if turn.ID == id && turn.Status == "completed" && strings.Contains(string(turn.Items), marker) {
			return true
		}
	}
	return false
}
