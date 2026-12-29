package cli_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/cli"
	"github.com/jordanhubbard/webmux/server/internal/httpapi"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func run(t *testing.T, ctx context.Context, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cli.Run(ctx, args, func(k string) string { return env[k] }, &out, &errb)
	return code, out.String(), errb.String()
}

// realServer starts the real httpapi handler and returns its URL and an owner token.
func realServer(t *testing.T) (url, token string, create func() string) {
	t.Helper()
	return realServerWithHandler(t, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
}

func realServerWithHandler(t *testing.T, logger *slog.Logger, wrap func(http.Handler) http.Handler) (url, token string, create func() string) {
	t.Helper()
	t.Setenv("WEBMUX_EXEC_COMMAND", "")
	defaults := t.TempDir()
	if err := os.WriteFile(filepath.Join(defaults, "auth.yaml"), []byte("auth:\n  mode: local\n  users: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(t.TempDir(), defaults)
	if err != nil {
		t.Fatal(err)
	}
	s, err := httpapi.New(store, httpapi.Options{Name: "fixture", Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	handler := s.Handler()
	if wrap != nil {
		handler = wrap(handler)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	password := rand.Text()
	post := func(path, body, tok string) []byte {
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
		return b
	}
	var tok struct{ Token string }
	_ = json.Unmarshal(post("/api/auth/bootstrap", `{"username":"owner","password":"`+password+`"}`, ""), &tok)
	create = func() string {
		var v struct{ ID string }
		_ = json.Unmarshal(post("/api/sessions", `{"hostname":"localhost","username":"fixture","transport":"exec","password":"x"}`, tok.Token), &v)
		return v.ID
	}
	return srv.URL, tok.Token, create
}

func TestRealServerListInspectWaitEvents(t *testing.T) {
	started := time.Now()
	// Late transport or handler callbacks must not log after the test ends.
	var finished atomic.Bool
	t.Cleanup(func() { finished.Store(true) })
	trace := func(format string, values ...any) {
		if !finished.Load() {
			t.Logf("%s: %s", time.Since(started).Round(time.Millisecond), fmt.Sprintf(format, values...))
		}
	}
	url, token, create := realServerWithHandler(t, slog.New(slog.NewTextHandler(io.Discard, nil)), func(handler http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			phase := ""
			if r.Method == http.MethodGet {
				switch {
				case r.URL.Path == "/api/events":
					phase = "event subscription"
				case strings.HasPrefix(r.URL.Path, "/api/sessions/"):
					phase = "session read"
				}
			}
			if phase == "" {
				handler.ServeHTTP(w, r)
				return
			}
			trace("%s started from %s", phase, r.RemoteAddr)
			traced := &waitResponseTrace{ResponseWriter: w, phase: phase, trace: trace}
			handler.ServeHTTP(traced, r)
			traced.finish()
		})
	})
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	ctx := context.Background()

	code, out, _ := run(t, ctx, env, "session", "list", "--json")
	if code != 0 || strings.TrimSpace(out) != "[]" {
		t.Fatalf("empty list: %d %q", code, out)
	}

	// events sees a session created after it connects.
	evCtx, stop := context.WithCancel(ctx)
	defer stop()
	var evOut bytes.Buffer
	evDone := make(chan int, 1)
	go func() {
		evDone <- cli.Run(evCtx, []string{"events", "--json", "--types", "session."}, func(k string) string { return env[k] }, &evOut, io.Discard)
	}()
	time.Sleep(300 * time.Millisecond)
	id := create()

	code, out, _ = run(t, ctx, env, "session", "list", "--json")
	var list []map[string]any
	if err := json.Unmarshal([]byte(out), &list); code != 0 || err != nil || len(list) != 1 {
		t.Fatalf("list: %d %q %v", code, out, err)
	}
	for _, k := range []string{"id", "kind", "host", "transport", "state", "title", "program_status", "created_at", "updated_at"} {
		if _, ok := list[0][k]; !ok {
			t.Errorf("missing stable field %q in %v", k, list[0])
		}
	}
	if list[0]["id"] != id || list[0]["transport"] != "exec" {
		t.Fatalf("unexpected %v", list[0])
	}
	if code, out, _ = run(t, ctx, env, "session", "list"); code != 0 || !strings.Contains(out, "ID") || !strings.Contains(out, id) {
		t.Fatalf("table: %d %q", code, out)
	}
	if code, out, _ = run(t, ctx, env, "session", "inspect", id, "--json"); code != 0 || !strings.Contains(out, id) {
		t.Fatalf("inspect: %d %q", code, out)
	}
	if code, out, _ = run(t, ctx, env, "session", "inspect", id); code != 0 || !strings.Contains(out, "state:") {
		t.Fatalf("inspect human: %d %q", code, out)
	}
	code, _, errOut := run(t, ctx, env, "session", "inspect", "nope", "--json")
	if code != cli.ExitNotFound || !strings.Contains(errOut, `"code":"not_found"`) {
		t.Fatalf("not found: %d %q", code, errOut)
	}

	// A condition that is already met returns immediately; one that never is times out.
	var snap struct{ State string }
	code, out, _ = run(t, ctx, env, "session", "inspect", id, "--json")
	if err := json.Unmarshal([]byte(out), &snap); code != 0 || err != nil || snap.State == "" {
		t.Fatalf("inspect did not supply a wait state: exit=%d, JSON error=%t", code, err != nil)
	}
	trace("CLI positive wait started for state %q", snap.State)
	start := time.Now()
	if code, _, e := run(t, waitClientTrace(ctx, trace), env, "session", "wait", id, "--state", snap.State, "--timeout", "5s"); code != 0 {
		t.Fatalf("wait met: %d %s", code, e)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("wait met took %v", time.Since(start))
	}
	start = time.Now()
	code, _, errOut = run(t, ctx, env, "session", "wait", id, "--status", "done", "--timeout", "600ms", "--json")
	if code != cli.ExitTimeout || !strings.Contains(errOut, `"code":"timeout"`) {
		t.Fatalf("timeout: %d %q", code, errOut)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatalf("timeout took %v", time.Since(start))
	}

	// Auth failure.
	bad := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": "not-a-token"}
	code, _, errOut = run(t, ctx, bad, "session", "list")
	if code != cli.ExitAuth || strings.Contains(errOut, "not-a-token") {
		t.Fatalf("auth: %d %q", code, errOut)
	}
	if code, _, _ = run(t, ctx, bad, "events", "--json"); code != cli.ExitAuth {
		t.Fatalf("events auth: %d", code)
	}

	stop()
	if code := <-evDone; code != 0 {
		t.Fatalf("events exit %d", code)
	}
	first := strings.SplitN(evOut.String(), "\n", 2)[0]
	var env2 map[string]any
	if err := json.Unmarshal([]byte(first), &env2); err != nil || env2["type"] != "session.created" || env2["session_id"] != id {
		t.Fatalf("events line %q (%v)", first, err)
	}
}

type sessionDeletionLog struct {
	trace func(string, ...any)
}

func (w sessionDeletionLog) Write(p []byte) (int, error) {
	line := string(p)
	if strings.Contains(line, `msg="session deletion `) {
		w.trace("%s", strings.TrimSpace(line))
	}
	return len(p), nil
}

func TestWaitStateSeenViaEventsOnRealServer(t *testing.T) {
	started := time.Now()
	trace := func(format string, values ...any) {
		t.Logf("%s: %s", time.Since(started).Round(time.Millisecond), fmt.Sprintf(format, values...))
	}
	logger := slog.New(slog.NewTextHandler(sessionDeletionLog{trace: trace}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	url, token, create := realServerWithHandler(t, logger, func(handler http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var phase string
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/events":
				phase = "event subscription"
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/sessions/"):
				phase = "session read"
			case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/sessions/"):
				phase = "session deletion"
			default:
				handler.ServeHTTP(w, r)
				return
			}
			trace("%s started", phase)
			handler.ServeHTTP(&waitResponseTrace{ResponseWriter: w, phase: phase, trace: trace}, r)
		})
	})
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	id := create()
	// Deleting the session while waiting for a state must yield not found.
	done := make(chan int, 1)
	stopped := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		<-stopped
	}()
	go func() {
		defer close(stopped)
		trace("CLI wait started")
		code, _, stderr := run(t, ctx, env, "session", "wait", id, "--state", "never-a-state", "--timeout", "10s")
		trace("CLI wait exited with %d: %s", code, strings.TrimSpace(stderr))
		done <- code
	}()
	time.Sleep(400 * time.Millisecond)
	req, _ := http.NewRequest("DELETE", url+"/api/sessions/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	trace("deletion response received with status %d", resp.StatusCode)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: got HTTP %d", resp.StatusCode)
	}
	select {
	case code := <-done:
		if code != cli.ExitNotFound {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("wait did not observe deletion")
	}
}

func TestWaitFindsDeletedSessionWithFullEventFeed(t *testing.T) {
	url, token, create := realServer(t)
	id := create()
	request := func(method, path string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	for range session.MaxEventSubsPerOwner {
		if status := request(http.MethodGet, "/api/events").StatusCode; status != http.StatusOK {
			t.Fatalf("fill event feed: HTTP %d", status)
		}
	}
	if status := request(http.MethodGet, "/api/events").StatusCode; status != http.StatusTooManyRequests {
		t.Fatalf("event feed should be full: HTTP %d", status)
	}
	if status := request(http.MethodDelete, "/api/sessions/"+id).StatusCode; status != http.StatusNoContent {
		t.Fatalf("delete session: HTTP %d", status)
	}
	env := map[string]string{"WEBMUX_SERVER": url, "WEBMUX_TOKEN": token}
	code, _, stderr := run(t, t.Context(), env, "session", "wait", id, "--state", "never-a-state", "--timeout", "3s", "--json")
	if code != cli.ExitNotFound || !strings.Contains(stderr, `"code":"not_found"`) {
		t.Fatalf("wait after deletion: exit %d, %s", code, stderr)
	}
}

type waitResponseTrace struct {
	http.ResponseWriter
	phase   string
	trace   func(string, ...any)
	written int
	body    bytes.Buffer
}

const maxTracedSessionBody = 64 << 10

// finish records that the handler returned, so net/http can complete the
// response. For a session read it reports the state in the whole body, which
// separates a server that never published a state from a client that never
// received it.
func (w *waitResponseTrace) finish() {
	if w.phase != "session read" {
		w.trace("%s handler returned after %d body bytes", w.phase, w.written)
		return
	}
	var snapshot struct{ State string }
	if err := json.Unmarshal(w.body.Bytes(), &snapshot); err != nil || snapshot.State == "" {
		w.trace("session read handler returned after %d body bytes without a decodable state", w.written)
		return
	}
	w.trace("session read handler returned after %d body bytes with state %q", w.written, snapshot.State)
}

// waitClientTrace records the CLI side of each HTTP request made with ctx:
// when the client asked for a connection, obtained one, sent the request and
// received the first response byte. The connection address matches the
// server-side "started from" trace for the same request. A stall between those points and the
// server-side trace attributes an unknown wait state to scheduling, transport,
// server response or response delivery without changing the CLI deadline.
func waitClientTrace(ctx context.Context, trace func(string, ...any)) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GetConn: func(hostPort string) { trace("CLI wait request asked for a connection") },
		GotConn: func(info httptrace.GotConnInfo) {
			trace("CLI wait request got connection %s (reused=%t, idle=%t)", info.Conn.LocalAddr(), info.Reused, info.WasIdle)
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err != nil {
				trace("CLI wait request write failed: %v", info.Err)
				return
			}
			trace("CLI wait request written")
		},
		GotFirstResponseByte: func() { trace("CLI wait request received the first response byte") },
	})
}

func (w *waitResponseTrace) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *waitResponseTrace) Flush() { w.ResponseWriter.(http.Flusher).Flush() }

func (w *waitResponseTrace) WriteHeader(status int) {
	w.trace("%s responded with status %d", w.phase, status)
	w.ResponseWriter.WriteHeader(status)
}

func (w *waitResponseTrace) Write(data []byte) (int, error) {
	n, err := w.ResponseWriter.Write(data)
	w.written += n
	if err == nil {
		switch w.phase {
		case "session read":
			if w.body.Len()+n <= maxTracedSessionBody {
				w.body.Write(data[:n])
			}
			var snapshot struct{ State string }
			if json.Unmarshal(data, &snapshot) == nil && snapshot.State != "" {
				w.trace("session read returned state %q", snapshot.State)
			}
		case "event subscription":
			if bytes.Contains(data, []byte("\nevent: session.deleted\n")) {
				w.trace("deletion event written to the stream")
			}
		}
	}
	return n, err
}

// fakeServer scripts the API for resume, resync and sanitizing tests.
type fakeServer struct {
	mu       sync.Mutex
	sessions string // JSON for GET /api/sessions and /api/sessions/x
	conns    []connInfo
	script   func(n int, w http.ResponseWriter, r *http.Request, flush func())
	lists    atomic.Int32
	gets     atomic.Int32
}

type connInfo struct{ lastEventID, query string }

func (f *fakeServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer secret-token" {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":"Unauthorized secret-token"}`)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /api/sessions", auth(func(w http.ResponseWriter, r *http.Request) {
		f.lists.Add(1)
		f.mu.Lock()
		defer f.mu.Unlock()
		_, _ = io.WriteString(w, "["+f.sessions+"]")
	}))
	mux.HandleFunc("GET /api/sessions/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		f.gets.Add(1)
		f.mu.Lock()
		defer f.mu.Unlock()
		_, _ = io.WriteString(w, f.sessions)
	}))
	mux.HandleFunc("GET /api/events", auth(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.conns = append(f.conns, connInfo{r.Header.Get("Last-Event-ID"), r.URL.RawQuery})
		n := len(f.conns)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		fl := w.(http.Flusher)
		flush := fl.Flush
		flush()
		f.script(n, w, r, flush)
	}))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func sse(w io.Writer, flush func(), epoch string, seq int, typ, session string, data string) {
	fmt.Fprintf(w, "id: %s:%d\nevent: %s\ndata: {\"seq\":%d,\"epoch\":%q,\"type\":%q,\"time\":\"t\",\"session_id\":%q,\"data\":%s}\n\n", epoch, seq, typ, seq, epoch, typ, session, data)
	flush()
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestEventsResumeAfterDisconnectAndResync(t *testing.T) {
	f := &fakeServer{sessions: `{"id":"s1","kind":"terminal","hostname":"h","transport":"exec","state":"connected","title":"t"}`}
	f.script = func(n int, w http.ResponseWriter, r *http.Request, flush func()) {
		switch n {
		case 1:
			sse(w, flush, "e1", 1, "session.created", "s1", `{}`)
			sse(w, flush, "e1", 2, "session.connected", "s1", `{}`)
			// connection drops here
		case 2:
			sse(w, flush, "e2", 9, "stream.resync", "", `{"reason":"epoch_changed"}`)
			sse(w, flush, "e2", 10, "session.exited", "s1", `{"exit_code":0}`)
			<-r.Context().Done()
		}
	}
	srv := f.start(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	out := &syncBuf{}
	done := make(chan int, 1)
	go func() {
		done <- cli.Run(ctx, []string{"events", "--json", "--after", "1", "--session", "s1", "--types", "session."}, func(k string) string {
			return map[string]string{"WEBMUX_SERVER": srv.URL, "WEBMUX_TOKEN": "secret-token"}[k]
		}, out, io.Discard)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "session.exited") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	if code := <-done; code != 0 {
		t.Fatalf("exit %d", code)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.conns) < 2 {
		t.Fatalf("expected reconnect, got %v", f.conns)
	}
	if !strings.Contains(f.conns[0].query, "after=1") || !strings.Contains(f.conns[0].query, "session=s1") || !strings.Contains(f.conns[0].query, "types=session.") {
		t.Fatalf("first query %q", f.conns[0].query)
	}
	if f.conns[1].lastEventID != "e1:2" || strings.Contains(f.conns[1].query, "after=") {
		t.Fatalf("resume must use Last-Event-ID e1:2, got %+v", f.conns[1])
	}
	if f.lists.Load() != 1 {
		t.Fatalf("resync must refetch the list once, got %d", f.lists.Load())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	var types []string
	for _, l := range lines {
		var v map[string]any
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			t.Fatalf("line not JSON: %q", l)
		}
		types = append(types, fmt.Sprint(v["type"]))
	}
	want := "session.created,session.connected,stream.resync,stream.snapshot,session.exited"
	if strings.Join(types, ",") != want {
		t.Fatalf("types %v", types)
	}
}

func TestWaitStatusUsesEventsAndIgnoresStale(t *testing.T) {
	f := &fakeServer{sessions: `{"id":"s1","state":"connected","program_status":{"state":"working","source":"reported","stale":false}}`}
	f.script = func(n int, w http.ResponseWriter, r *http.Request, flush func()) {
		time.Sleep(200 * time.Millisecond)
		f.mu.Lock()
		f.sessions = `{"id":"s1","state":"connected","program_status":{"state":"done","source":"reported","stale":false,"title":"\u001b[31mred‮"}}`
		f.mu.Unlock()
		sse(w, flush, "e1", 1, "program.status_changed", "s1", `{"state":"done"}`)
		<-r.Context().Done()
	}
	srv := f.start(t)
	env := map[string]string{"WEBMUX_SERVER": srv.URL, "WEBMUX_TOKEN": "secret-token"}
	start := time.Now()
	code, out, errOut := run(t, context.Background(), env, "session", "wait", "s1", "--status", "done", "--timeout", "10s")
	if code != 0 {
		t.Fatalf("exit %d %s", code, errOut)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
	if strings.ContainsAny(out, "\x1b‮") || !strings.Contains(out, "red") {
		t.Fatalf("unsanitized output %q", out)
	}
	if n := f.gets.Load(); n > 4 {
		t.Fatalf("too many refetches: %d", n)
	}

	// A stale reported status does not satisfy --status.
	f.mu.Lock()
	f.sessions = `{"id":"s1","state":"connected","program_status":{"state":"working","source":"reported","stale":true}}`
	f.mu.Unlock()
	f.script = func(n int, w http.ResponseWriter, r *http.Request, flush func()) { <-r.Context().Done() }
	if code, _, _ := run(t, context.Background(), env, "session", "wait", "s1", "--status", "working", "--timeout", "500ms"); code != cli.ExitTimeout {
		t.Fatalf("stale matched, exit %d", code)
	}
}

func TestWaitInterruptedBySignalContext(t *testing.T) {
	f := &fakeServer{sessions: `{"id":"s1","state":"connecting"}`}
	f.script = func(n int, w http.ResponseWriter, r *http.Request, flush func()) { <-r.Context().Done() }
	srv := f.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	code, _, _ := run(t, ctx, map[string]string{"WEBMUX_SERVER": srv.URL, "WEBMUX_TOKEN": "secret-token"}, "session", "wait", "s1", "--state", "connected", "--timeout", "30s")
	if code != cli.ExitInterrupted {
		t.Fatalf("exit %d", code)
	}
}

func TestWaitChecksCurrentStateBeforeEventStreamOpens(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/events", func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	})
	mux.HandleFunc("GET /api/sessions/s1", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"id":"s1","state":"connected"}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	env := map[string]string{"WEBMUX_SERVER": srv.URL, "WEBMUX_TOKEN": "secret-token"}
	code, out, stderr := run(t, t.Context(), env, "session", "wait", "s1", "--state", "connected", "--timeout", "2s", "--json")
	if code != 0 || !strings.Contains(out, `"state":"connected"`) {
		t.Fatalf("wait for current state: exit %d, output %q, stderr %q", code, out, stderr)
	}
}

func TestHumanOutputStripsEscapesAndNeverLeaksToken(t *testing.T) {
	f := &fakeServer{sessions: `{"id":"s1","kind":"terminal","hostname":"h\u001b]0;pwn\u0007","transport":"exec","state":"connected","title":"a‮b\u001b[2Jc\nd","program_status":{"state":"working","source":"reported","message":"\u009b31m"}}`}
	f.script = func(n int, w http.ResponseWriter, r *http.Request, flush func()) { <-r.Context().Done() }
	srv := f.start(t)
	env := map[string]string{"WEBMUX_SERVER": srv.URL, "WEBMUX_TOKEN": "secret-token"}
	for _, args := range [][]string{{"session", "list"}, {"session", "inspect", "s1"}} {
		code, out, errOut := run(t, context.Background(), env, args...)
		if code != 0 {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
		for _, r := range out {
			if r == 0x1b || r == 0x07 || r == 0x9b || r == 0x202e {
				t.Fatalf("%v: control char %U in %q", args, r, out)
			}
		}
		if !strings.Contains(out, "a") || strings.Contains(out, "secret-token") {
			t.Fatalf("output %q", out)
		}
	}
	// Server error text echoing the token is redacted, in both output modes.
	bad := map[string]string{"WEBMUX_SERVER": srv.URL, "WEBMUX_TOKEN": "secret-token-x"}
	for _, args := range [][]string{{"session", "list"}, {"session", "list", "--json"}} {
		code, out, errOut := run(t, context.Background(), bad, args...)
		if code != cli.ExitAuth || strings.Contains(out+errOut, "secret-token-x") {
			t.Fatalf("%v: %d %q %q", args, code, out, errOut)
		}
	}
	// A server that echoes the exact token in an error message is redacted.
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = io.WriteString(w, `{"error":"bad `+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+`"}`)
	}))
	defer echo.Close()
	code, out, errOut := run(t, context.Background(), map[string]string{"WEBMUX_SERVER": echo.URL, "WEBMUX_TOKEN": "tok-12345"}, "session", "list")
	if code != cli.ExitError || strings.Contains(out+errOut, "tok-12345") || !strings.Contains(errOut, "[redacted]") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
}

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		"plain":                  "plain",
		"a\x1b[31mb":             "a[31mb",
		"x\x1b]0;t\x07y":         "x]0;ty",
		"‮evil⁦":                 "evil",
		"zero​width":             "zerowidth",
		"line\nbreak\ttab":       "line break tab",
		"c1\u009bcontrol":        "c1control",
		"sep arator":             "separator",
		strings.Repeat("a", 300): strings.Repeat("a", 256) + "...",
	}
	for in, want := range cases {
		if got := cli.Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestServerSelectionAndCredentialRules(t *testing.T) {
	ctx := context.Background()
	// Plain http to a non-loopback host is refused before any request is made.
	for _, srv := range []string{"http://example.com", "http://192.0.2.10:8080", "http://[2001:db8::1]"} {
		code, _, errOut := run(t, ctx, map[string]string{"WEBMUX_TOKEN": "tok-abc"}, "session", "list", "--server", srv)
		if code != cli.ExitUsage || !strings.Contains(errOut, "plain http") || strings.Contains(errOut, "tok-abc") {
			t.Fatalf("%s: %d %q", srv, code, errOut)
		}
	}
	for _, srv := range []string{"http://localhost:1", "http://127.0.0.1:1", "http://[::1]:1", "https://example.com"} {
		if _, err := cli.NewClient(srv, "t"); err != nil {
			t.Errorf("%s should be accepted: %v", srv, err)
		}
	}
	for _, srv := range []string{"ftp://x", "http://user:pw@localhost", "nonsense", ""} {
		if _, err := cli.NewClient(srv, "t"); err == nil && srv != "" {
			t.Errorf("%q should be rejected", srv)
		}
	}
	// WEBMUX_SERVER is honoured and also validated.
	if code, _, _ := run(t, ctx, map[string]string{"WEBMUX_SERVER": "http://example.com", "WEBMUX_TOKEN": "t"}, "session", "list"); code != cli.ExitUsage {
		t.Fatalf("env server not validated: %d", code)
	}
	// Tokens are never accepted on the command line.
	for _, args := range [][]string{{"session", "list", "--token", "x"}, {"session", "list", "--token=x"}} {
		if code, _, _ := run(t, ctx, map[string]string{"WEBMUX_TOKEN": "t"}, args...); code != cli.ExitUsage {
			t.Fatalf("%v: %d", args, code)
		}
	}
	// No token: auth failure, and ambient session credentials are not consulted.
	ambient := map[string]string{"WEBMUX_COORDINATION_FILE": "/nonexistent", "WEBMUX_RECOVERY_KEY": "k", "WEBMUX_RECOVERY_SESSION": "s", "WEBMUX_SERVER": "http://127.0.0.1:1"}
	if code, _, e := run(t, ctx, ambient, "session", "list"); code != cli.ExitAuth || !strings.Contains(e, "WEBMUX_TOKEN") {
		t.Fatalf("ambient credentials used? %d %q", code, e)
	}
	// Token file works; missing/empty file is a usage error.
	dir := t.TempDir()
	good := filepath.Join(dir, "tok")
	_ = os.WriteFile(good, []byte("secret-token\n"), 0o600)
	empty := filepath.Join(dir, "empty")
	_ = os.WriteFile(empty, nil, 0o600)
	f := &fakeServer{sessions: `{"id":"s1"}`}
	f.script = func(int, http.ResponseWriter, *http.Request, func()) {}
	srv := f.start(t)
	if code, _, e := run(t, ctx, nil, "session", "list", "--server", srv.URL, "--token-file", good); code != 0 {
		t.Fatalf("token file: %d %s", code, e)
	}
	for _, p := range []string{empty, filepath.Join(dir, "missing")} {
		if code, _, _ := run(t, ctx, nil, "session", "list", "--server", srv.URL, "--token-file", p); code != cli.ExitUsage {
			t.Fatalf("%s: %d", p, code)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{"WEBMUX_TOKEN": "t"}
	for _, args := range [][]string{
		{}, {"session"}, {"session", "bogus"}, {"bogus"},
		{"session", "inspect"}, {"session", "inspect", "a", "b"},
		{"session", "wait", "a"}, {"session", "wait", "a", "--state", "x", "--status", "idle"},
		{"session", "wait", "a", "--status", "bogus"}, {"session", "wait", "a", "--state", "x", "--timeout", "-1s"},
		{"session", "list", "extra"}, {"events", "extra"}, {"events", "--after", "x"},
	} {
		if code, _, _ := run(t, ctx, env, args...); code != cli.ExitUsage {
			t.Errorf("%v: exit %d, want usage", args, code)
		}
	}
	code, out, _ := run(t, ctx, env, "events", "-h")
	if code != 0 || !strings.Contains(out, "usage:") {
		t.Fatalf("help: %d", code)
	}
	// --json usage errors are JSON on stderr.
	_, _, e := run(t, ctx, env, "session", "wait", "a", "--json")
	if !strings.Contains(e, `"error"`) && !strings.Contains(e, "specify exactly one") {
		t.Fatalf("stderr %q", e)
	}
}
