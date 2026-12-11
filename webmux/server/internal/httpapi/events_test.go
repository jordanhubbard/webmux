package httpapi

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

type sseClient struct {
	cancel context.CancelFunc
	resp   *http.Response
	lines  chan string
}

func openSSE(t *testing.T, base, path, token string, header map[string]string) (*sseClient, int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", base+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	c := &sseClient{cancel: cancel, resp: resp, lines: make(chan string, 256)}
	if resp.StatusCode != 200 {
		cancel()
		_ = resp.Body.Close()
		return c, resp.StatusCode
	}
	go func() {
		defer close(c.lines)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			c.lines <- sc.Text()
		}
	}()
	t.Cleanup(c.close)
	return c, 200
}

func (c *sseClient) close() { c.cancel(); _ = c.resp.Body.Close() }

// next returns the next data envelope, skipping comments.
func (c *sseClient) next(t *testing.T) session.FeedEvent {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case line, ok := <-c.lines:
			if !ok {
				t.Fatal("stream ended")
			}
			if strings.HasPrefix(line, "data: ") {
				var ev session.FeedEvent
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev); err != nil {
					t.Fatal(err)
				}
				return ev
			}
		case <-timeout:
			t.Fatal("timed out")
		}
	}
}

func (c *sseClient) expectNone(t *testing.T) {
	t.Helper()
	select {
	case line, ok := <-c.lines:
		if ok && strings.HasPrefix(line, "data: ") {
			t.Fatalf("unexpected event %s", line)
		}
	case <-time.After(150 * time.Millisecond):
	}
}

func eventFixture(t *testing.T) (base, owner, other string, handler http.Handler) {
	t.Helper()
	t.Setenv("WEBMUX_EXEC_COMMAND", "")
	_, handler = fixture(t, "local")
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	password := rand.Text()
	creds := func(u string) string { return `{"username":"` + u + `","password":"` + password + `"}` }
	owner = responseToken(t, request(handler, "POST", "/api/auth/bootstrap", creds("owner"), ""))
	requireStatus(t, request(handler, "POST", "/api/auth/register", creds("other"), owner), 201)
	other = responseToken(t, request(handler, "POST", "/api/auth/login", creds("other"), ""))
	return srv.URL, owner, other, handler
}

func createFor(t *testing.T, handler http.Handler, token string) string {
	t.Helper()
	w := request(handler, "POST", "/api/sessions", `{"hostname":"localhost","username":"fixture","transport":"exec","password":"x"}`, token)
	requireStatus(t, w, 201)
	var v session.Session
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v.ID
}

func TestEventsRequireAuthentication(t *testing.T) {
	base, _, _, handler := eventFixture(t)
	requireStatus(t, request(handler, "GET", "/api/events", "", ""), 401)
	requireStatus(t, request(handler, "GET", "/api/events", "", "bogus"), 401)
	if _, code := openSSE(t, base, "/api/events", "", nil); code != 401 {
		t.Fatalf("status %d", code)
	}
	_, code := openSSE(t, base, "/api/events?after=nope", "", nil)
	if code != 401 {
		t.Fatalf("auth precedes validation: %d", code)
	}
}

func TestEventsCloseBeforeHTTPDrain(t *testing.T) {
	api, handler := fixture(t, "local")
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	owner := responseToken(t, request(handler, "POST", "/api/auth/bootstrap",
		`{"username":"owner","password":"`+rand.Text()+`"}`, ""))
	stream, code := openSSE(t, srv.URL, "/api/events", owner, nil)
	if code != http.StatusOK {
		t.Fatalf("open stream: status %d", code)
	}

	api.CloseEventStreams()
	ev := stream.next(t)
	if ev.Type != "stream.resync" || ev.Data["reason"] != session.ResyncClosed {
		t.Fatalf("unexpected final event: %+v", ev)
	}

	requireStatus(t, request(handler, "GET", "/api/events", "", owner), http.StatusServiceUnavailable)
	requireStatus(t, request(handler, "GET", "/api/sessions", "", owner), http.StatusOK)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Config.Shutdown(ctx); err != nil {
		t.Fatalf("HTTP drain did not finish with the client still connected: %v", err)
	}
}

func TestEventsStreamOrderResumeAndOwnerIsolation(t *testing.T) {
	base, owner, other, handler := eventFixture(t)
	live, code := openSSE(t, base, "/api/events", owner, nil)
	if code != 200 || live.resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d %v", code, live.resp.Header)
	}
	spy, _ := openSSE(t, base, "/api/events", other, nil)
	id1 := createFor(t, handler, owner)
	id2 := createFor(t, handler, owner)
	e1, e2 := live.next(t), live.next(t)
	if e1.Type != "session.created" || e1.SessionID != id1 || e2.SessionID != id2 || e2.Seq != e1.Seq+1 || e1.Epoch == "" || e1.Time == "" {
		t.Fatalf("%+v %+v", e1, e2)
	}
	spy.expectNone(t)
	// Another owner's own activity gets its own numbering, and never owner's.
	idOther := createFor(t, handler, other)
	if ev := spy.next(t); ev.SessionID != idOther || ev.Seq != 1 {
		t.Fatalf("other: %+v", ev)
	}
	live.expectNone(t)

	// Resume with after and with Last-Event-ID.
	resumed, _ := openSSE(t, base, "/api/events?after="+itoa(e1.Seq)+"&epoch="+e1.Epoch, owner, nil)
	if ev := resumed.next(t); ev.Seq != e2.Seq || ev.SessionID != id2 {
		t.Fatalf("resume: %+v", ev)
	}
	last, _ := openSSE(t, base, "/api/events", owner, map[string]string{"Last-Event-ID": e1.Epoch + ":" + itoa(e1.Seq)})
	if ev := last.next(t); ev.Seq != e2.Seq {
		t.Fatalf("last-event-id: %+v", ev)
	}
	// Filters.
	filtered, _ := openSSE(t, base, "/api/events?after=0&types=viewer.,session.deleted&session="+id1, owner, nil)
	requireStatus(t, request(handler, "DELETE", "/api/sessions/"+id2, "", owner), 204)
	requireStatus(t, request(handler, "DELETE", "/api/sessions/"+id1, "", owner), 204)
	if ev := filtered.next(t); ev.Type != "session.deleted" || ev.SessionID != id1 {
		t.Fatalf("filtered: %+v", ev)
	}
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

func TestEventsResyncReasonsAndBadInput(t *testing.T) {
	base, owner, _, handler := eventFixture(t)
	id := createFor(t, handler, owner)
	_ = id
	ahead, _ := openSSE(t, base, "/api/events?after=999", owner, nil)
	if ev := ahead.next(t); ev.Type != "stream.resync" || ev.Data["reason"] != session.ResyncAhead || ev.Seq != 1 {
		t.Fatalf("%+v", ev)
	}
	epoch, _ := openSSE(t, base, "/api/events?after=1&epoch=deadbeef", owner, nil)
	if ev := epoch.next(t); ev.Type != "stream.resync" || ev.Data["reason"] != session.ResyncEpochChanged {
		t.Fatalf("%+v", ev)
	}
	if _, code := openSSE(t, base, "/api/events?after=-1", owner, nil); code != 400 {
		t.Fatalf("status %d", code)
	}
}

func TestEventsKeepaliveCleanupAndSubscriberCap(t *testing.T) {
	old := eventKeepalive
	eventKeepalive = 20 * time.Millisecond
	t.Cleanup(func() { eventKeepalive = old })
	base, owner, other, _ := eventFixture(t)
	before := runtime.NumGoroutine()
	c, _ := openSSE(t, base, "/api/events", owner, nil)
	deadline := time.After(10 * time.Second)
	for sawKeepalive := false; !sawKeepalive; {
		select {
		case l := <-c.lines:
			sawKeepalive = l == ": keepalive"
		case <-deadline:
			t.Fatal("no keepalive")
		}
	}
	var open []*sseClient
	for i := 1; i < session.MaxEventSubsPerOwner; i++ {
		cc, code := openSSE(t, base, "/api/events", owner, nil)
		if code != 200 {
			t.Fatalf("stream %d: %d", i, code)
		}
		open = append(open, cc)
	}
	if _, code := openSSE(t, base, "/api/events", owner, nil); code != http.StatusTooManyRequests {
		t.Fatalf("cap: %d", code)
	}
	if _, code := openSSE(t, base, "/api/events", other, nil); code != 200 {
		t.Fatalf("cap is per owner: %d", code)
	}
	for _, cc := range open {
		cc.close()
	}
	c.close()
	// Slots and goroutines are released after disconnect.
	deadline = time.After(10 * time.Second)
	for {
		cc, code := openSSE(t, base, "/api/events", owner, nil)
		if code == 200 {
			cc.close()
			break
		}
		select {
		case <-deadline:
			t.Fatal("subscriber slots not released")
		case <-time.After(10 * time.Millisecond):
		}
	}
	for end := time.Now().Add(10 * time.Second); runtime.NumGoroutine() > before+10 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+10 {
		t.Fatalf("goroutines %d -> %d", before, n)
	}
}
