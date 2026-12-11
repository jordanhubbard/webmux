// Package cli implements the read-only headless `webmux session` and
// `webmux events` commands. It is a thin client of the server's REST and SSE
// API: every decision (ownership, state, status) is made by the server.
//
// Authority: these commands use only an explicit user bearer token supplied
// through WEBMUX_TOKEN or --token-file. They never read the session-scoped
// coordination capability or any other ambient session credential.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// DefaultServer is the documented local listen address (README Quick Start).
const DefaultServer = "http://127.0.0.1:8080"

const maxBody = 8 << 20

// Error codes, mapped to exit codes by Run.
const (
	CodeError       = "error"
	CodeUsage       = "usage"
	CodeTimeout     = "timeout"
	CodeAuth        = "auth"
	CodeNotFound    = "not_found"
	CodeInterrupted = "interrupted"
)

// Error carries a stable machine code.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// ProgramStatus mirrors the server's reported (untrusted) program status.
type ProgramStatus struct {
	State     string `json:"state"`
	Kind      string `json:"kind,omitempty"`
	Progress  *int   `json:"progress,omitempty"`
	App       string `json:"app,omitempty"`
	Title     string `json:"title,omitempty"`
	Message   string `json:"message,omitempty"`
	Source    string `json:"source"`
	UpdatedAt string `json:"updated_at"`
	Stale     bool   `json:"stale"`
	Records   int    `json:"records"`
}

// Session is the stable CLI view of a server session.
type Session struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"`
	Host          string         `json:"host"`
	Transport     string         `json:"transport"`
	State         string         `json:"state"`
	Title         string         `json:"title"`
	ProgramStatus *ProgramStatus `json:"program_status"`
	CreatedAt     string         `json:"created_at"`
	UpdatedAt     string         `json:"updated_at"`
}

type wireSession struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"`
	Hostname      string         `json:"hostname"`
	Transport     string         `json:"transport"`
	State         string         `json:"state"`
	Title         string         `json:"title"`
	ProgramStatus *ProgramStatus `json:"program_status"`
	CreatedAt     string         `json:"created_at"`
	UpdatedAt     string         `json:"updated_at"`
}

func (w wireSession) view() Session {
	return Session{w.ID, w.Kind, w.Hostname, w.Transport, w.State, w.Title, w.ProgramStatus, w.CreatedAt, w.UpdatedAt}
}

// FeedEvent is the SSE envelope of GET /api/events.
type FeedEvent struct {
	Seq       uint64         `json:"seq"`
	Epoch     string         `json:"epoch"`
	Type      string         `json:"type"`
	Time      string         `json:"time"`
	SessionID string         `json:"session_id,omitempty"`
	Data      map[string]any `json:"data"`
}

// Client talks to one WebMux server with one explicit bearer token.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
	// RetryDelay is the pause before reconnecting a dropped event stream.
	RetryDelay time.Duration
}

// loopbackHost reports whether host is a literal loopback address or localhost.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NewClient validates the server URL. Plain http is refused for non-loopback
// hosts so the bearer token is never sent in clear text across a network.
func NewClient(server, token string) (*Client, error) {
	u, err := url.Parse(server)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return nil, errf(CodeUsage, "invalid server URL")
	}
	if u.User != nil {
		return nil, errf(CodeUsage, "server URL must not contain credentials")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !loopbackHost(u.Hostname()) {
			return nil, errf(CodeUsage, "refusing plain http to non-loopback host %q: use https", u.Hostname())
		}
	default:
		return nil, errf(CodeUsage, "server URL scheme must be http or https")
	}
	if token == "" {
		return nil, errf(CodeAuth, "no token: set WEBMUX_TOKEN or pass --token-file")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery, u.Fragment = "", ""
	return &Client{
		base: u, token: token, RetryDelay: time.Second,
		// Never follow redirects: the bearer token must not leave the chosen origin.
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (c *Client) newRequest(ctx context.Context, path string, q url.Values) (*http.Request, error) {
	u := *c.base
	u.Path += path
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	return req, nil
}

// statusError converts a non-200 response into an *Error.
func statusError(resp *http.Response) *Error {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	msg := body.Error
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	code := CodeError
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		code = CodeAuth
	case http.StatusNotFound:
		code = CodeNotFound
	}
	return errf(code, "server returned %d: %s", resp.StatusCode, msg)
}

func transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return errf(CodeError, "request failed: %v", err)
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	req, err := c.newRequest(ctx, path, nil)
	if err != nil {
		return errf(CodeError, "bad request: %v", err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return transportError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return errf(CodeError, "invalid server response: %v", err)
	}
	return nil
}

// ListSessions is GET /api/sessions.
func (c *Client) ListSessions(ctx context.Context) ([]Session, error) {
	var wire []wireSession
	if err := c.getJSON(ctx, "/api/sessions", &wire); err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(wire))
	for _, w := range wire {
		out = append(out, w.view())
	}
	return out, nil
}

// GetSession is GET /api/sessions/{id}.
func (c *Client) GetSession(ctx context.Context, id string) (Session, error) {
	var w wireSession
	if err := c.getJSON(ctx, "/api/sessions/"+url.PathEscape(id), &w); err != nil {
		return Session{}, err
	}
	return w.view(), nil
}

// TailOptions selects the event stream.
type TailOptions struct {
	Types   []string
	Session string
	// After resumes from this sequence (0 = live only).
	After uint64
}

// Handler receives stream callbacks, always on the Tail goroutine.
type Handler struct {
	// Open is called each time a stream connection is established.
	Open func()
	// Event is called for every data event except stream.resync.
	Event func(FeedEvent)
	// Resync is called for stream.resync; the caller should refetch state.
	Resync func(FeedEvent)
	// RateLimited is called when the server refuses an event subscription with HTTP 429.
	RateLimited func()
}

// Tail follows GET /api/events until ctx ends or a non-retryable error
// occurs. It reconnects with Last-Event-ID after drops and treats
// slow_consumer/closed resyncs as a position reset.
func (c *Client) Tail(ctx context.Context, opts TailOptions, h Handler) error {
	q := url.Values{}
	if len(opts.Types) > 0 {
		q.Set("types", strings.Join(opts.Types, ","))
	}
	if opts.Session != "" {
		q.Set("session", opts.Session)
	}
	if opts.After > 0 {
		q.Set("after", fmt.Sprint(opts.After))
	}
	lastID := ""
	for {
		req, err := c.newRequest(ctx, "/api/events", q)
		if err != nil {
			return errf(CodeError, "bad request: %v", err)
		}
		req.Header.Set("Accept", "text/event-stream")
		if lastID != "" {
			rq := req.URL.Query()
			rq.Del("after")
			req.URL.RawQuery = rq.Encode()
			req.Header.Set("Last-Event-ID", lastID)
		}
		resp, err := c.http.Do(req)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
		case resp.StatusCode == http.StatusOK:
			if h.Open != nil {
				h.Open()
			}
			c.readStream(resp.Body, &lastID, q, h)
			resp.Body.Close()
		case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
			resp.Body.Close()
			if resp.StatusCode == http.StatusTooManyRequests && h.RateLimited != nil {
				h.RateLimited()
			}
		default:
			defer resp.Body.Close()
			return statusError(resp)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(c.RetryDelay):
		}
	}
}

// readStream parses SSE frames until the connection ends.
func (c *Client) readStream(body io.Reader, lastID *string, q url.Values, h Handler) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	var id, data string
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if data != "" {
				c.dispatch(id, data, lastID, q, h)
			}
			id, data = "", ""
		case strings.HasPrefix(line, "id:"):
			id = strings.TrimSpace(line[3:])
		case strings.HasPrefix(line, "data:"):
			data += strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")
		}
	}
}

func (c *Client) dispatch(id, data string, lastID *string, q url.Values, h Handler) {
	var ev FeedEvent
	if json.Unmarshal([]byte(data), &ev) != nil {
		return
	}
	if ev.Type == "stream.resync" {
		reason, _ := ev.Data["reason"].(string)
		if reason == "slow_consumer" || reason == "closed" || ev.Seq == 0 {
			*lastID = ""
			q.Del("after")
		} else if id != "" {
			*lastID = id
		}
		if h.Resync != nil {
			h.Resync(ev)
		}
		return
	}
	if id != "" {
		*lastID = id
	}
	if h.Event != nil {
		h.Event(ev)
	}
}

// ReadTokenFile reads a bearer token from a file (first line, trimmed).
func ReadTokenFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", errf(CodeUsage, "cannot read token file: %v", errors.Unwrap(err))
	}
	tok := strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])
	if tok == "" {
		return "", errf(CodeUsage, "token file is empty")
	}
	return tok, nil
}

// SendResult is the server's answer to a message send.
type SendResult struct {
	Status string `json:"status"`
	Record string `json:"record_id,omitempty"`
	State  string `json:"state,omitempty"`
}

// SendMessage leaves a durable message in a session's coordination inbox:
// GET /api/session-coordination to find the member, then POST
// /api/session-coordination/messages. Nothing is typed into the terminal.
func (c *Client) SendMessage(ctx context.Context, sessionID, kind, requestID, text string) (SendResult, error) {
	var view struct {
		Members []struct {
			Ref     json.RawMessage `json:"ref"`
			Present bool            `json:"present"`
		} `json:"members"`
	}
	if err := c.getJSON(ctx, "/api/session-coordination", &view); err != nil {
		return SendResult{}, err
	}
	var target json.RawMessage
	for _, m := range view.Members {
		var ref struct {
			Session string `json:"session_id"`
		}
		if json.Unmarshal(m.Ref, &ref) == nil && ref.Session == sessionID && m.Present {
			target = m.Ref
			break
		}
	}
	if target == nil {
		return SendResult{}, errf(CodeNotFound, "session %s is not an active coordination member", Sanitize(sessionID))
	}
	body, err := json.Marshal(map[string]any{"request_id": requestID, "kind": kind, "text": text, "target": target})
	if err != nil {
		return SendResult{}, errf(CodeError, "bad request: %v", err)
	}
	req, err := c.newRequest(ctx, "/api/session-coordination/messages", nil)
	if err != nil {
		return SendResult{}, errf(CodeError, "bad request: %v", err)
	}
	req.Method = http.MethodPost
	req.Body = io.NopCloser(strings.NewReader(string(body)))
	req.ContentLength = int64(len(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return SendResult{}, transportError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return SendResult{}, statusError(resp)
	}
	var out SendResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return SendResult{}, errf(CodeError, "invalid server response: %v", err)
	}
	return out, nil
}

// doJSON sends an authenticated JSON request and decodes a JSON reply into out
// when out is non-nil. A 204 or empty body is not an error.
func (c *Client) doJSON(ctx context.Context, method, path string, body, out any, ok ...int) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return errf(CodeError, "bad request: %v", err)
		}
		reader = strings.NewReader(string(b))
	}
	req, err := c.newRequest(ctx, path, nil)
	if err != nil {
		return errf(CodeError, "bad request: %v", err)
	}
	req.Method = method
	if reader != nil {
		req.Body = io.NopCloser(reader)
		req.GetBody = nil
		req.ContentLength = int64(reader.(*strings.Reader).Len())
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return transportError(ctx, err)
	}
	defer resp.Body.Close()
	accepted := false
	for _, code := range ok {
		accepted = accepted || resp.StatusCode == code
	}
	if !accepted {
		return statusError(resp)
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
			return errf(CodeError, "invalid server response: %v", err)
		}
	}
	return nil
}

// CreateOptions selects what a new session runs. There is deliberately no
// password field: use a saved host, a template, or the local shell.
type CreateOptions struct {
	TemplateID string `json:"template_id,omitempty"`
	HostID     string `json:"host_id,omitempty"`
	Transport  string `json:"transport,omitempty"`
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
}

// CreateSession is POST /api/sessions.
func (c *Client) CreateSession(ctx context.Context, opts CreateOptions) (Session, error) {
	var w wireSession
	if err := c.doJSON(ctx, http.MethodPost, "/api/sessions", opts, &w, http.StatusCreated, http.StatusOK); err != nil {
		return Session{}, err
	}
	return w.view(), nil
}

// TerminateSession is DELETE /api/sessions/{id}.
func (c *Client) TerminateSession(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/sessions/"+url.PathEscape(id), nil, nil, http.StatusNoContent, http.StatusOK)
}

// InputResult reports what happened to terminal input.
type InputResult struct{ Delivered bool }

// SendInput writes raw text to a session's terminal over the terminal
// WebSocket. It authenticates with a one-time ticket so the bearer token never
// appears in a URL. Returns an error if the server reports input_error within
// settle, or the socket is refused.
func (c *Client) SendInput(ctx context.Context, id, text string, settle time.Duration) error {
	var ticket struct {
		Ticket string `json:"ticket"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/auth/ticket", nil, &ticket, http.StatusOK); err != nil {
		return err
	}
	u := *c.base
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path += "/api/term/" + url.PathEscape(id)
	q := url.Values{}
	q.Set("ticket", ticket.Ticket)
	u.RawQuery = q.Encode()
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, resp, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		if resp != nil {
			defer resp.Body.Close()
			return statusError(resp)
		}
		return transportError(ctx, err)
	}
	defer conn.Close()
	conn.SetReadLimit(4 << 20)
	// Attaching is what starts a session's connection, and input is refused until
	// it is connected, so wait for the server to say so first.
	if err := waitConnected(ctx, conn, connectTimeout); err != nil {
		return err
	}
	if err := conn.WriteJSON(map[string]string{"type": "input", "data": text}); err != nil {
		return errf(CodeError, "sending input: %v", err)
	}
	deadline := time.Now().Add(settle)
	for {
		_ = conn.SetReadDeadline(deadline)
		var msg struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) && closeErr.Code != websocket.CloseNormalClosure && closeErr.Code != websocket.CloseGoingAway {
				return errf(CodeError, "terminal closed: %s", Sanitize(closeErr.Text))
			}
			return nil // deadline reached or normal close: no refusal observed
		}
		switch msg.Type {
		case "input_error":
			return errf(CodeError, "input not delivered: %s", Sanitize(msg.Message))
		case "error":
			return errf(CodeNotFound, "%s", Sanitize(msg.Message))
		}
	}
}

// connectTimeout bounds how long SendInput waits for a session to connect.
var connectTimeout = 20 * time.Second

func waitConnected(ctx context.Context, conn *websocket.Conn, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if err := ctx.Err(); err != nil {
			return transportError(ctx, err)
		}
		_ = conn.SetReadDeadline(deadline)
		var msg struct {
			Type    string `json:"type"`
			State   string `json:"state"`
			Message string `json:"message"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) {
				return errf(CodeError, "terminal closed: %s", Sanitize(closeErr.Text))
			}
			return errf(CodeTimeout, "session did not connect within %s", timeout)
		}
		if msg.Type != "status" {
			continue
		}
		switch msg.State {
		case "connected":
			return nil
		case "disconnected", "error":
			return errf(CodeError, "session is %s: %s", Sanitize(msg.State), Sanitize(msg.Message))
		}
	}
}
