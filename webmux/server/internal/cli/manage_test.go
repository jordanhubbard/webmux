package cli_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jordanhubbard/webmux/server/internal/cli"
)

func TestSessionCreateInputTerminateOnRealServer(t *testing.T) {
	url, token, _ := realServer(t)
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	ctx := context.Background()

	code, out, errOut := run(t, ctx, env, "session", "create", "--local", "--json")
	if code != 0 {
		t.Fatalf("create: %d %s", code, errOut)
	}
	if !strings.Contains(out, `"transport":"local"`) {
		t.Fatalf("create output %q", out)
	}
	_, list, _ := run(t, ctx, env, "session", "list", "--json")
	idStart := strings.Index(list, `"id":"`) + len(`"id":"`)
	id := list[idStart : idStart+strings.Index(list[idStart:], `"`)]

	// An independent viewer proves the text reached the session's PTY: the tty
	// echoes typed input back (in this fixture the "shell" is the test binary,
	// so the command is echoed rather than evaluated).
	req, _ := http.NewRequest("POST", url+"/api/auth/ticket", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var ticket struct{ Ticket string }
	_ = json.NewDecoder(resp.Body).Decode(&ticket)
	resp.Body.Close()
	viewer, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http")+"/api/term/"+id+"?ticket="+ticket.Ticket, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer viewer.Close()
	if code, _, errOut = run(t, ctx, env, "session", "input", id, "--text", "input-marker-7f3a", "--enter"); code != 0 {
		t.Fatalf("input: %d %s", code, errOut)
	}
	var seen strings.Builder
	_ = viewer.SetReadDeadline(time.Now().Add(10 * time.Second))
	for !strings.Contains(seen.String(), "input-marker-7f3a") {
		_, data, err := viewer.ReadMessage()
		if err != nil {
			t.Fatalf("viewer never saw the typed input (%v); saw %q", err, seen.String())
		}
		seen.Write(data)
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
