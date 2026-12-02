package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jordanhubbard/webmux/server/internal/cli"
)

func TestSessionCreateAndTerminateOnRealServer(t *testing.T) {
	url, token, _ := realServer(t)
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	ctx := context.Background()

	code, out, errOut := run(t, ctx, env, "session", "create", "--local", "--json")
	if code != 0 {
		t.Fatalf("create: %d %s", code, errOut)
	}
	var created struct {
		ID        string `json:"id"`
		Transport string `json:"transport"`
	}
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.ID == "" || created.Transport != "local" {
		t.Fatalf("create output %q: %v", out, err)
	}
	id := created.ID
	if code, out, _ = run(t, ctx, env, "session", "inspect", id, "--json"); code != 0 {
		t.Fatalf("inspect: %d %q", code, out)
	}
	if code, _, _ = run(t, ctx, env, "session", "input", "no-such-session", "--text", "x"); code == 0 {
		t.Fatal("input to an unknown session succeeded")
	}
	if code, _, _ = run(t, ctx, map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": "bogus"}, "session", "input", id, "--text", "x"); code != cli.ExitAuth {
		t.Fatalf("bad token input exit %d, want auth", code)
	}
	if code, out, _ = run(t, ctx, env, "session", "terminate", id); code != 0 || !strings.Contains(out, "terminated") {
		t.Fatalf("terminate: %d %q", code, out)
	}
	if code, _, _ = run(t, ctx, env, "session", "inspect", id); code != cli.ExitNotFound {
		t.Fatalf("inspect after terminate: %d", code)
	}
	if code, _, _ = run(t, ctx, env, "session", "terminate", id); code != cli.ExitNotFound {
		t.Fatalf("second terminate: %d", code)
	}
}

// TestSessionInputReachesLongLivedProcess types into a session running cat (after
// it prints, since a session is "connected" on its first output) and
// watches an independent viewer socket: the tty echoes the typed bytes, which
// proves they reached the session's PTY.
func TestSessionInputReachesLongLivedProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX cat; Windows ConPTY echo is qualified separately")
	}
	url, token, _ := realServer(t)
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	ctx := context.Background()
	auth := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, url+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	resp := auth("POST", "/api/sessions", `{"hostname":"localhost","username":"fixture","transport":"exec","exec_command":"echo ready; cat","password":"x"}`)
	var created struct{ ID string }
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if created.ID == "" {
		t.Fatal("no session id")
	}
	id := created.ID
	resp = auth("POST", "/api/auth/ticket", "")
	var ticket struct{ Ticket string }
	_ = json.NewDecoder(resp.Body).Decode(&ticket)
	resp.Body.Close()
	// Attaching a viewer is what connects the session.
	viewer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http")+"/api/term/"+id+"?ticket="+ticket.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	if code, _, errOut := run(t, ctx, env, "session", "input", id, "--text", "input-marker-7f3a", "--enter"); code != 0 {
		t.Fatalf("input: %d %s", code, errOut)
	}
	var seen strings.Builder
	_ = viewer.SetReadDeadline(time.Now().Add(15 * time.Second))
	for !strings.Contains(seen.String(), "input-marker-7f3a") {
		_, data, err := viewer.ReadMessage()
		if err != nil {
			t.Fatalf("viewer never saw the typed input (%v); saw %q", err, seen.String())
		}
		seen.Write(data)
	}
	if code, _, _ := run(t, ctx, env, "session", "terminate", id); code != 0 {
		t.Fatalf("terminate: %d", code)
	}
}

func TestSessionManageUsageErrors(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"WEBMUX_TOKEN": "t"}
	for _, args := range [][]string{
		{"session", "create"}, {"session", "create", "--local", "--host", "b"},
		{"session", "create", "--local", "--cols", "-1"}, {"session", "create", "extra", "--local"},
		{"session", "terminate"}, {"session", "terminate", "a", "b"},
		{"session", "input"}, {"session", "input", "a", "b", "--text", "x"},
		{"session", "input", "a", "--text", strings.Repeat("x", 64<<10+1)},
	} {
		if code, _, _ := run(t, ctx, env, args...); code != cli.ExitUsage {
			t.Errorf("%v: exit %d, want usage", args, code)
		}
	}
}
