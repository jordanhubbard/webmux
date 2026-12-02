package cli_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/cli"
)

func TestSessionSendResolvesMemberAndPostsMessage(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-send" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/session-coordination":
			io.WriteString(w, `{"members":[{"ref":{"node_id":"n","owner":"o","session_id":"gone","incarnation":"i"},"present":false},{"ref":{"node_id":"n","owner":"o","session_id":"s1","incarnation":"i"},"present":true}]}`)
		case "POST /api/session-coordination/messages":
			_ = json.NewDecoder(r.Body).Decode(&got)
			io.WriteString(w, `{"status":"admitted","record_id":"rec1","state":"admitted"}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	env := map[string]string{"WEBMUX_TOKEN": "tok-send", "WEBMUX_SERVER": srv.URL}
	ctx := context.Background()
	code, out, errOut := run(t, ctx, env, "session", "send", "s1", "--text", "rebase please", "--kind", "handoff", "--request-id", "req-fixed-1", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.Contains(out, `"record_id":"rec1"`) || !strings.Contains(out, "req-fixed-1") {
		t.Fatalf("output %q", out)
	}
	target, _ := got["target"].(map[string]any)
	if got["text"] != "rebase please" || got["kind"] != "handoff" || got["request_id"] != "req-fixed-1" || target["session_id"] != "s1" {
		t.Fatalf("posted %+v", got)
	}
	// Absent or non-present members are not addressable.
	for _, id := range []string{"gone", "nope"} {
		if code, _, _ := run(t, ctx, env, "session", "send", id, "--text", "x"); code != cli.ExitNotFound {
			t.Errorf("%s: exit %d, want not found", id, code)
		}
	}
	for _, args := range [][]string{
		{"session", "send"}, {"session", "send", "a", "b", "--text", "x"},
		{"session", "send", "a", "--text", "x", "--kind", "claim"},
		{"session", "send", "a", "--text", strings.Repeat("x", 8193)},
	} {
		if code, _, _ := run(t, ctx, env, args...); code != cli.ExitUsage {
			t.Errorf("%v: exit %d, want usage", args, code)
		}
	}
	if code, _, _ := run(t, ctx, map[string]string{"WEBMUX_TOKEN": "wrong-token", "WEBMUX_SERVER": srv.URL}, "session", "send", "s1", "--text", "x"); code != cli.ExitAuth {
		t.Errorf("bad token exit %d, want auth", code)
	}
}
