package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/terminal"
)

// Observe the connection boundary, without injecting a platform-specific reset.
// Holding the 101 write after delivery keeps revocation before the handler's
// post-upgrade check; client data can already be queued on the connection.
type closingOrderConn struct {
	net.Conn
	resumeUpgrade chan struct{}
	policyWritten chan struct{}
	closingRead   chan struct{}
	closed        chan struct{}
	policyOnce    sync.Once
	readOnce      sync.Once
	closeOnce     sync.Once
}

func (c *closingOrderConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if bytes.HasPrefix(p, []byte("HTTP/1.1 101 ")) && err == nil {
		<-c.resumeUpgrade
	}
	if n >= 4 && p[0] == 0x88 && p[2] == 0x03 && p[3] == 0xf0 {
		c.policyOnce.Do(func() { close(c.policyWritten) })
	}
	return n, err
}

func (c *closingOrderConn) Read(p []byte) (int, error) {
	select {
	case <-c.policyWritten:
		c.readOnce.Do(func() { close(c.closingRead) })
	default:
	}
	return c.Conn.Read(p)
}

func (c *closingOrderConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

type closingOrderWriter struct {
	http.ResponseWriter
	observed *closingOrderConn
}

func (w closingOrderWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := w.ResponseWriter.(http.Hijacker).Hijack()
	if err != nil {
		return nil, nil, err
	}
	// The client sends no WebSocket data until it has received 101. Preserve
	// this fixture invariant rather than silently discard buffered input.
	if rw.Reader.Buffered() != 0 || rw.Writer.Buffered() != 0 {
		_ = c.Close()
		panic("unexpected buffered data before fixture upgrade")
	}
	w.observed.Conn = c
	return w.observed, bufio.NewReadWriter(bufio.NewReader(w.observed), bufio.NewWriter(w.observed)), nil
}

func TestCommonTerminalRevocationDrainsClosingHandshake(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	nativeSessionFixture(t, s, 1)
	key := commonTerminalGrant(t, s)
	rows, _ := commonTerminalPage(t, h, key, "")
	selection, _ := json.Marshal(rows[0].Selection)
	observed := &closingOrderConn{
		resumeUpgrade: make(chan struct{}), policyWritten: make(chan struct{}),
		closingRead: make(chan struct{}), closed: make(chan struct{}),
	}
	var resume sync.Once
	release := func() { resume.Do(func() { close(observed.resumeUpgrade) }) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(closingOrderWriter{ResponseWriter: w, observed: observed}, r)
	}))
	defer func() { release(); server.Close() }()
	path := "/session-access/v1/runtimes/webmux/sessions/" + rows[0].ID + "/terminal"
	ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+path,
		http.Header{"Authorization": {"Bearer " + key}, "X-Session-Selection": {string(selection)}})
	if err != nil {
		if response != nil {
			t.Fatal(response.Status, err)
		}
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	d, _ := s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "session.read")
	federationConfig(t, s, d)
	if err := ws.WriteJSON(map[string]any{"type": "input", "data": "must not dispatch"}); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case <-observed.closingRead:
	case <-observed.closed:
		t.Fatal("transport closed before reading the peer's close handshake")
	case <-time.After(3 * time.Second):
		t.Fatal("revoked terminal did not start its bounded close handshake")
	}
	for {
		if _, _, err = ws.ReadMessage(); err != nil {
			break
		}
	}
	if !websocket.IsCloseError(err, 1008) {
		t.Fatal("revoked terminal lost policy close", err)
	}
	select {
	case <-observed.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("terminal retained the transport after the peer acknowledged close")
	}
}

func TestTerminalPolicyCloseBoundsUnresponsivePeer(t *testing.T) {
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		c.SetReadLimit(1 << 20)
		newTerminalSocketClose(c).Reject("Unauthorized")
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	// Intentionally do not read or acknowledge the server's Close.
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("unresponsive peer retained the terminal handler")
	}
}

type closingInputProcess struct {
	*openingProcess
	inputs chan string
}

func (p *closingInputProcess) Write(data []byte) (int, error) {
	p.inputs <- string(data)
	return len(data), nil
}

func TestCommonTerminalRevocationFencesInputAndPreservesOtherGrant(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	if err := s.sessions.Close(); err != nil {
		t.Fatal(err)
	}
	p := &closingInputProcess{openingProcess: newOpeningProcess(), inputs: make(chan string, 8)}
	broker, err := session.NewWithLauncher(s.store, slog.New(slog.NewTextHandler(io.Discard, nil)),
		func(terminal.LaunchRequest, string) (session.Process, error) { return p, nil })
	if err != nil {
		t.Fatal(err)
	}
	s.sessions = broker
	created, err := broker.Create("owner", session.CreateRequest{Hostname: "owned.invalid", Username: "fixture", Transport: "ssh"})
	if err != nil || created.State != "connecting" {
		t.Fatal("controlled terminal did not start", err, created.State)
	}
	key := commonTerminalGrant(t, s)
	d, _ := s.serverDirectory()
	other := d.Grants[0]
	other.ID = "unchanged-terminal"
	other.Credential = strings.Repeat("other-terminal-fixture-", 2)
	d.Grants = append(d.Grants, other)
	federationConfig(t, s, d)
	observed := &closingOrderConn{
		resumeUpgrade: make(chan struct{}), policyWritten: make(chan struct{}),
		closingRead: make(chan struct{}), closed: make(chan struct{}),
	}
	close(observed.resumeUpgrade)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+key {
			h.ServeHTTP(closingOrderWriter{ResponseWriter: w, observed: observed}, r)
		} else {
			h.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	connect := func(key string) *websocket.Conn {
		t.Helper()
		rows, _ := commonTerminalPage(t, h, key, "")
		raw, _ := json.Marshal(rows[0].Selection)
		path := "/session-access/v1/runtimes/webmux/sessions/" + created.ID + "/terminal"
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+path,
			http.Header{"Authorization": {"Bearer " + key}, "X-Session-Selection": {string(raw)}})
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		return c
	}
	first, second := connect(key), connect(other.Credential)
	defer first.Close()
	defer second.Close()
	input := func(c *websocket.Conn, text string) {
		t.Helper()
		if err := c.WriteJSON(map[string]any{"type": "input", "data": text}); err != nil {
			t.Fatal(err)
		}
	}
	wantInput := func(want string) {
		t.Helper()
		select {
		case got := <-p.inputs:
			if got != want {
				t.Fatalf("unexpected process input %q; want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("authorized input did not reach controlled process")
		}
	}
	wantOutput := func(c *websocket.Conn, want string) {
		t.Helper()
		for {
			var event session.Event
			if err := c.ReadJSON(&event); err != nil {
				t.Fatal(err)
			}
			if data, ok := event["data"].(string); ok && strings.Contains(data, want) {
				return
			}
		}
	}
	input(first, "allowed before revocation")
	wantInput("allowed before revocation")
	if _, err := p.writer.Write([]byte("visible before revocation")); err != nil {
		t.Fatal(err)
	}
	wantOutput(first, "visible before revocation")
	if live, err := broker.Get("owner", created.ID); err != nil || live.State != "connected" {
		t.Fatal("controlled output did not establish a live terminal", err, live.State)
	}
	d.Grants[0].Scopes = fixtureSessionSet(t, "session.read")
	federationConfig(t, s, d)
	input(first, "must not dispatch")
	for {
		if _, _, err = first.ReadMessage(); err != nil {
			break
		}
	}
	if !websocket.IsCloseError(err, 1008) {
		t.Fatal("revoked stream lost policy close", err)
	}
	select {
	case <-observed.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("revoked stream did not release its transport")
	}
	// This unchanged grant is also a FIFO barrier: any input admitted by the
	// now-closed reader must reach the same process before this next message.
	input(second, "unchanged grant remains authorized")
	wantInput("unchanged grant remains authorized")
	if _, err := p.writer.Write([]byte("other grant still streaming")); err != nil {
		t.Fatal(err)
	}
	wantOutput(second, "other grant still streaming")
	select {
	case <-p.done:
		t.Fatal("revoking a viewer terminated its owned process")
	default:
	}
}
