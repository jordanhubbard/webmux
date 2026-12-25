package cli_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/jordanhubbard/webmux/server/internal/cli"
)

func TestSessionCreateSendsExpectedRequests(t *testing.T) {
	var posted []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/sessions" || r.Header.Get("Authorization") != "Bearer tok-create" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		posted = append(posted, body)
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"id":"new-session-id","kind":"terminal","transport":"local","state":"connecting"}`)
	}))
	defer srv.Close()
	env := map[string]string{"WEBMUX_SERVER": srv.URL, "WEBMUX_TOKEN": "tok-create"}
	ctx := context.Background()
	for _, tc := range []struct {
		args []string
		want map[string]any
	}{
		{[]string{"--local", "--cols", "100", "--rows", "30"}, map[string]any{"transport": "local", "cols": 100.0, "rows": 30.0}},
		{[]string{"--template", "tpl-1"}, map[string]any{"template_id": "tpl-1"}},
		{[]string{"--host", "host-1"}, map[string]any{"host_id": "host-1"}},
	} {
		posted = nil
		code, out, errOut := run(t, ctx, env, append([]string{"session", "create"}, tc.args...)...)
		if code != 0 || strings.TrimSpace(out) != "new-session-id" || len(posted) != 1 {
			t.Fatalf("%v: %d %q %q posted=%v", tc.args, code, out, errOut, posted)
		}
		if !reflect.DeepEqual(posted[0], tc.want) {
			t.Fatalf("%v posted %v, want %v", tc.args, posted[0], tc.want)
		}
		// Only these keys may ever be sent: no credential or identity fields.
		allowed := map[string]bool{"transport": true, "cols": true, "rows": true, "template_id": true, "host_id": true}
		for key := range posted[0] {
			if !allowed[key] {
				t.Fatalf("create sent unexpected field %q", key)
			}
		}
	}
}

func TestSessionTerminateAndInputErrorsOnRealServer(t *testing.T) {
	url, token, create := realServer(t)
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	ctx := context.Background()
	id := create()
	if code, out, errOut := run(t, ctx, env, "session", "inspect", id, "--json"); code != 0 {
		t.Fatalf("inspect: %d %q %q", code, out, errOut)
	}
	if code, _, _ := run(t, ctx, env, "session", "input", "no-such-session", "--text", "x"); code == 0 {
		t.Fatal("input to an unknown session succeeded")
	}
	if code, _, _ := run(t, ctx, map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": "bogus"}, "session", "input", id, "--text", "x"); code != cli.ExitAuth {
		t.Fatalf("bad token input exit %d, want auth", code)
	}
	if code, out, errOut := run(t, ctx, env, "session", "terminate", id); code != 0 || !strings.Contains(out, "terminated") {
		t.Fatalf("terminate: %d %q %q", code, out, errOut)
	}
	if code, _, _ := run(t, ctx, env, "session", "inspect", id); code != cli.ExitNotFound {
		t.Fatalf("inspect after terminate: %d", code)
	}
	if code, _, _ := run(t, ctx, env, "session", "terminate", id); code != cli.ExitNotFound {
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
	resp := auth("POST", "/api/sessions", `{"hostname":"localhost","username":"fixture","transport":"exec","exec_command":"echo ready; cat"}`)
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

// TestSessionTerminateLocalSession covers the advertised Stop contract (#934)
// and the Unix tmux safeguard for hosts without verified Stop (#1563).
func TestSessionTerminateLocalSession(t *testing.T) {
	wantRefusal := "exit the shell"
	protectedProvider := runtime.GOOS == "linux" || runtime.GOOS == "windows"
	if protectedProvider {
		wantRefusal = "original stop"
	}
	url, token, _ := realServer(t)
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	ctx := context.Background()
	code, out, errOut := run(t, ctx, env, "session", "create", "--local", "--json")
	if code != 0 {
		t.Fatalf("create local session: %d %q %q", code, out, errOut)
	}
	var created struct{ ID string }
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.ID == "" {
		t.Fatalf("create output %q: %v", out, err)
	}
	// The CLI's Session projection intentionally contains only its supported
	// fields. Read lifecycle metadata from the server's full session contract.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/sessions/"+created.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var advertised struct {
		LocalLifecycle *struct{ Contract string } `json:"local_lifecycle"`
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("session contract status: %d", response.StatusCode)
	}
	if err := json.NewDecoder(response.Body).Decode(&advertised); err != nil {
		t.Fatal(err)
	}
	if protectedProvider && (advertised.LocalLifecycle == nil || advertised.LocalLifecycle.Contract != "webmux-local-provider-lifecycle/v1") {
		t.Fatalf("%s local session must advertise the protected lifecycle contract, got %+v", runtime.GOOS, advertised.LocalLifecycle)
	}
	code, out, errOut = run(t, ctx, env, "session", "terminate", created.ID)
	if code == 0 || !strings.Contains(out+errOut, wantRefusal) {
		t.Fatalf("protected local terminate: %d %q %q; want a refusal containing %q", code, out, errOut, wantRefusal)
	}
	code, out, errOut = run(t, ctx, env, "session", "inspect", created.ID, "--json")
	var retained struct{ ID string }
	if err := json.Unmarshal([]byte(out), &retained); code != 0 || err != nil || retained.ID != created.ID {
		t.Fatalf("refused termination must retain session %q: %d %q %q (%v)", created.ID, code, out, errOut, err)
	}
}
