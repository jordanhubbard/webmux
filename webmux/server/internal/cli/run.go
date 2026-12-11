package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
)

// Exit codes.
const (
	ExitOK          = 0
	ExitError       = 1
	ExitUsage       = 2
	ExitTimeout     = 3
	ExitAuth        = 4
	ExitNotFound    = 5
	ExitInterrupted = 130
)

const usageText = `usage:
  webmux session list [--json]
  webmux session inspect <id> [--json]
  webmux session wait <id> (--state <state> | --status <status>) [--timeout 60s] [--json]
  webmux session send <id> [--text TEXT | stdin] [--kind message|handoff] [--request-id ID] [--json]
  webmux session create (--template ID | --host ID | --local) [--cols N --rows N] [--json]
  webmux session terminate <id> [--json]
  webmux session input <id> [--text TEXT | stdin] [--enter] [--json]
  webmux events [--types a,b] [--session id] [--after N] [--json]

common flags:
  --server URL       WebMux server (default $WEBMUX_SERVER, else ` + DefaultServer + `)
  --token-file PATH  file holding a user bearer token (default: $WEBMUX_TOKEN)
  --json             machine-readable output

states:   connecting, connected, disconnected (alias: exited), error
statuses: working, idle, done, blocked, error (terminal-reported, untrusted)
exit codes: 0 ok, 1 error, 2 usage, 3 timeout, 4 auth, 5 not found
`

// stdinReader supplies message text when --text is absent; tests replace it.
var stdinReader io.Reader = os.Stdin

// minCheckInterval bounds how often wait refetches a session.
var minCheckInterval = 250 * time.Millisecond

type env struct {
	ctx    context.Context
	getenv func(string) string
	out    io.Writer
	errw   io.Writer
	json   bool
	token  string
	client *Client
}

// Run executes args (the words after "webmux", starting with "session" or
// "events") and returns the process exit code.
func Run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	e := &env{ctx: ctx, getenv: getenv, out: stdout, errw: stderr}
	err := e.dispatch(args)
	if err == nil {
		return ExitOK
	}
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(stdout, usageText)
		return ExitOK
	}
	var ce *Error
	if !errors.As(err, &ce) {
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			ce = errf(CodeTimeout, "timed out")
		case errors.Is(err, context.Canceled):
			ce = errf(CodeInterrupted, "interrupted")
		default:
			ce = errf(CodeError, "%v", err)
		}
	}
	msg := ce.Message
	if len(e.token) >= 8 {
		msg = strings.ReplaceAll(msg, e.token, "[redacted]")
	}
	if e.json {
		b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": ce.Code, "message": msg}})
		fmt.Fprintln(stderr, string(b))
	} else {
		fmt.Fprintln(stderr, "webmux: "+Sanitize(msg))
		if ce.Code == CodeUsage {
			fmt.Fprint(stderr, usageText)
		}
	}
	switch ce.Code {
	case CodeUsage:
		return ExitUsage
	case CodeTimeout:
		return ExitTimeout
	case CodeAuth:
		return ExitAuth
	case CodeNotFound:
		return ExitNotFound
	case CodeInterrupted:
		return ExitInterrupted
	}
	return ExitError
}

func (e *env) dispatch(args []string) error {
	if len(args) == 0 {
		return errf(CodeUsage, "missing command")
	}
	switch args[0] {
	case "events":
		return e.events(args[1:])
	case "session":
		if len(args) < 2 {
			return errf(CodeUsage, "missing session subcommand")
		}
		switch args[1] {
		case "list":
			return e.list(args[2:])
		case "inspect":
			return e.inspect(args[2:])
		case "wait":
			return e.wait(args[2:])
		case "send":
			return e.send(args[2:])
		case "create":
			return e.create(args[2:])
		case "terminate":
			return e.terminate(args[2:])
		case "input":
			return e.input(args[2:])
		}
		return errf(CodeUsage, "unknown session subcommand %q", Sanitize(args[1]))
	}
	return errf(CodeUsage, "unknown command %q", Sanitize(args[0]))
}

// parse handles flags interspersed with positionals and returns the positionals.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, errf(CodeUsage, "%v", err)
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

type common struct {
	server, tokenFile string
	json              bool
}

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.server, "server", "", "")
	fs.StringVar(&c.tokenFile, "token-file", "", "")
	fs.BoolVar(&c.json, "json", false, "")
}

// connect resolves the node and credential. Only an explicit user token is
// used; session-scoped coordination credentials are deliberately not consulted.
func (e *env) connect(c common) error {
	e.json = c.json
	server := c.server
	if server == "" {
		server = e.getenv("WEBMUX_SERVER")
	}
	if server == "" {
		server = DefaultServer
	}
	token := ""
	if c.tokenFile != "" {
		t, err := ReadTokenFile(c.tokenFile)
		if err != nil {
			return err
		}
		token = t
	} else {
		token = strings.TrimSpace(e.getenv("WEBMUX_TOKEN"))
	}
	e.token = token
	cl, err := NewClient(server, token)
	if err != nil {
		return err
	}
	e.client = cl
	return nil
}

func (e *env) emitJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(e.out, string(b))
	return err
}

func (e *env) list(args []string) error {
	var c common
	fs := flag.NewFlagSet("session list", flag.ContinueOnError)
	c.register(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	if len(pos) != 0 {
		return errf(CodeUsage, "session list takes no arguments")
	}
	if err := e.connect(c); err != nil {
		return err
	}
	list, err := e.client.ListSessions(e.ctx)
	if err != nil {
		return err
	}
	return e.printSessions(list)
}

func (e *env) printSessions(list []Session) error {
	if e.json {
		return e.emitJSON(list)
	}
	tw := tabwriter.NewWriter(e.out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tKIND\tHOST\tTRANSPORT\tSTATE\tSTATUS\tTITLE")
	for _, s := range list {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", Sanitize(s.ID), Sanitize(s.Kind), Sanitize(s.Host), Sanitize(s.Transport), Sanitize(s.State), statusText(s.ProgramStatus), Sanitize(s.Title))
	}
	return tw.Flush()
}

func statusText(p *ProgramStatus) string {
	if p == nil {
		return "-"
	}
	s := Sanitize(p.State)
	if p.Stale {
		s += " (stale)"
	}
	return s
}

func (e *env) inspect(args []string) error {
	var c common
	fs := flag.NewFlagSet("session inspect", flag.ContinueOnError)
	c.register(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	if len(pos) != 1 {
		return errf(CodeUsage, "session inspect requires exactly one session id")
	}
	if err := e.connect(c); err != nil {
		return err
	}
	s, err := e.client.GetSession(e.ctx, pos[0])
	if err != nil {
		return err
	}
	return e.printSession(s)
}

func (e *env) printSession(s Session) error {
	if e.json {
		return e.emitJSON(s)
	}
	tw := tabwriter.NewWriter(e.out, 0, 4, 2, ' ', 0)
	row := func(k, v string) { fmt.Fprintf(tw, "%s:\t%s\n", k, Sanitize(v)) }
	row("id", s.ID)
	row("kind", s.Kind)
	row("host", s.Host)
	row("transport", s.Transport)
	row("state", s.State)
	row("title", s.Title)
	row("created", s.CreatedAt)
	row("updated", s.UpdatedAt)
	if p := s.ProgramStatus; p != nil {
		row("status", p.State+" (reported by program, untrusted)")
		if p.Stale {
			row("status stale", "yes")
		}
		if p.App != "" {
			row("status app", p.App)
		}
		if p.Progress != nil {
			row("status progress", fmt.Sprintf("%d%%", *p.Progress))
		}
		if p.Title != "" {
			row("status title", p.Title)
		}
		if p.Message != "" {
			row("status message", p.Message)
		}
		row("status updated", p.UpdatedAt)
	}
	return tw.Flush()
}

var validStatuses = map[string]bool{"working": true, "idle": true, "done": true, "blocked": true, "error": true}

func (e *env) wait(args []string) error {
	var c common
	var state, status string
	timeout := 60 * time.Second
	fs := flag.NewFlagSet("session wait", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&state, "state", "", "")
	fs.StringVar(&status, "status", "", "")
	fs.DurationVar(&timeout, "timeout", timeout, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	if len(pos) != 1 {
		return errf(CodeUsage, "session wait requires exactly one session id")
	}
	if (state == "") == (status == "") {
		return errf(CodeUsage, "specify exactly one of --state or --status")
	}
	if status != "" && !validStatuses[status] {
		return errf(CodeUsage, "unknown --status %q", Sanitize(status))
	}
	if timeout < 0 {
		return errf(CodeUsage, "--timeout must not be negative")
	}
	if state == "exited" {
		state = "disconnected"
	}
	if err := e.connect(c); err != nil {
		return err
	}
	met := func(s Session) bool {
		if state != "" {
			return s.State == state
		}
		return s.ProgramStatus != nil && s.ProgramStatus.State == status && !s.ProgramStatus.Stale
	}
	s, err := e.waitFor(pos[0], timeout, met)
	if err != nil {
		return err
	}
	return e.printSession(s)
}

// waitFor subscribes to the event feed first, then (re)checks the session
// after the stream opens and whenever a relevant event or resync arrives, so
// no transition is missed. A rate-limited feed also triggers a session read
// on each subscription attempt. Checks are coalesced and rate limited.
func (e *env) waitFor(id string, timeout time.Duration, met func(Session) bool) (Session, error) {
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	if timeout > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, timeout)
		defer stop()
	}
	kick := make(chan struct{}, 1)
	poke := func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	}
	tailErr := make(chan error, 1)
	go func() {
		tailErr <- e.client.Tail(ctx, TailOptions{Types: []string{"session.", "program."}, Session: id}, Handler{
			Open:        poke,
			Event:       func(FeedEvent) { poke() },
			Resync:      func(FeedEvent) { poke() },
			RateLimited: poke,
		})
	}()
	last := "unknown"
	for {
		select {
		case <-ctx.Done():
			if e.ctx.Err() != nil {
				return Session{}, e.ctx.Err()
			}
			return Session{}, errf(CodeTimeout, "timed out after %s waiting for session %s (last state: %s)", timeout, id, last)
		case err := <-tailErr:
			if err != nil && ctx.Err() == nil {
				return Session{}, err
			}
		case <-kick:
			s, err := e.client.GetSession(ctx, id)
			if err != nil {
				if ctx.Err() != nil {
					continue
				}
				return Session{}, err
			}
			last = s.State
			if s.ProgramStatus != nil {
				last += "/" + s.ProgramStatus.State
			}
			if met(s) {
				return s, nil
			}
			select {
			case <-ctx.Done():
			case <-time.After(minCheckInterval):
			}
		}
	}
}

func (e *env) events(args []string) error {
	var c common
	var types string
	var session string
	var after uint64
	fs := flag.NewFlagSet("events", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&types, "types", "", "")
	fs.StringVar(&session, "session", "", "")
	fs.Uint64Var(&after, "after", 0, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	if len(pos) != 0 {
		return errf(CodeUsage, "events takes no positional arguments")
	}
	if err := e.connect(c); err != nil {
		return err
	}
	var typeList []string
	for _, t := range strings.Split(types, ",") {
		if t = strings.TrimSpace(t); t != "" {
			typeList = append(typeList, t)
		}
	}
	var werr error
	fail := func(err error) {
		if werr == nil {
			werr = err
		}
	}
	err = e.client.Tail(e.ctx, TailOptions{Types: typeList, Session: session, After: after}, Handler{
		Event: func(ev FeedEvent) {
			if err := e.printEvent(ev); err != nil {
				fail(err)
			}
		},
		Resync: func(ev FeedEvent) {
			if err := e.printEvent(ev); err != nil {
				fail(err)
				return
			}
			list, err := e.client.ListSessions(e.ctx)
			if err != nil {
				if e.ctx.Err() == nil {
					fail(err)
				}
				return
			}
			if session != "" {
				kept := list[:0]
				for _, s := range list {
					if s.ID == session {
						kept = append(kept, s)
					}
				}
				list = kept
			}
			if e.json {
				fail(e.emitJSON(map[string]any{"type": "stream.snapshot", "sessions": list}))
				return
			}
			fmt.Fprintf(e.out, "-- snapshot after resync (%d sessions)\n", len(list))
			fail(e.printSessions(list))
		},
	})
	if werr != nil {
		return werr
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

func (e *env) printEvent(ev FeedEvent) error {
	if e.json {
		return e.emitJSON(ev)
	}
	var detail []string
	for _, k := range sortedKeys(ev.Data) {
		detail = append(detail, fmt.Sprintf("%s=%v", k, ev.Data[k]))
	}
	_, err := fmt.Fprintf(e.out, "%s #%d %s %s %s\n", Sanitize(ev.Time), ev.Seq, Sanitize(ev.Type), Sanitize(ev.SessionID), Sanitize(strings.Join(detail, " ")))
	return err
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Sanitize makes untrusted text safe to print to a terminal: control
// characters (including ESC and C1), format characters (bidi overrides,
// zero-width), and line/paragraph separators are dropped; whitespace controls
// become spaces. Output is capped at 256 runes.
func Sanitize(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			r = ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), r == 0x2028, r == 0x2029, r == unicode.ReplacementChar:
			continue
		}
		if n++; n > 256 {
			b.WriteString("...")
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// send leaves a durable message in a session's coordination inbox. It never
// writes to the terminal. Reuse --request-id to retry safely.
func (e *env) send(args []string) error {
	var c common
	var text, kind, requestID string
	fs := flag.NewFlagSet("session send", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&text, "text", "", "")
	fs.StringVar(&kind, "kind", "message", "")
	fs.StringVar(&requestID, "request-id", "", "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	if len(pos) != 1 {
		return errf(CodeUsage, "session send requires exactly one session id")
	}
	if kind != "message" && kind != "handoff" {
		return errf(CodeUsage, "--kind must be message or handoff")
	}
	if text == "" {
		b, rerr := io.ReadAll(io.LimitReader(stdinReader, 8193))
		if rerr != nil {
			return errf(CodeError, "reading stdin: %v", rerr)
		}
		text = strings.TrimRight(string(b), "\n")
	}
	if strings.TrimSpace(text) == "" || len(text) > 8192 {
		return errf(CodeUsage, "message text must be 1-8192 bytes (use --text or stdin)")
	}
	if requestID == "" {
		raw := make([]byte, 16)
		if _, rerr := rand.Read(raw); rerr != nil {
			return errf(CodeError, "request id: %v", rerr)
		}
		requestID = "cli-" + hex.EncodeToString(raw)
	}
	if err := e.connect(c); err != nil {
		return err
	}
	res, err := e.client.SendMessage(e.ctx, pos[0], kind, requestID, text)
	if err != nil {
		return err
	}
	if e.json {
		return e.emitJSON(map[string]any{"status": res.Status, "record_id": res.Record, "state": res.State, "request_id": requestID})
	}
	_, err = fmt.Fprintf(e.out, "%s record=%s request-id=%s\n", Sanitize(res.Status), Sanitize(res.Record), requestID)
	if err == nil && res.Status != "admitted" {
		return errf(CodeNotFound, "message not delivered: %s", Sanitize(res.Status))
	}
	return err
}

func (e *env) create(args []string) error {
	var c common
	var o CreateOptions
	fs := flag.NewFlagSet("session create", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&o.TemplateID, "template", "", "")
	fs.StringVar(&o.HostID, "host", "", "")
	var local bool
	fs.BoolVar(&local, "local", false, "")
	fs.IntVar(&o.Cols, "cols", 0, "")
	fs.IntVar(&o.Rows, "rows", 0, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	chosen := 0
	for _, v := range []bool{o.TemplateID != "", o.HostID != "", local} {
		if v {
			chosen++
		}
	}
	if len(pos) != 0 || chosen != 1 {
		return errf(CodeUsage, "session create requires exactly one of --template, --host or --local")
	}
	if local {
		o.Transport = "local"
	}
	if o.Cols < 0 || o.Rows < 0 || o.Cols > 1000 || o.Rows > 1000 {
		return errf(CodeUsage, "--cols and --rows must be between 0 and 1000")
	}
	if err := e.connect(c); err != nil {
		return err
	}
	s, err := e.client.CreateSession(e.ctx, o)
	if err != nil {
		return err
	}
	if e.json {
		return e.emitJSON(s)
	}
	_, err = fmt.Fprintf(e.out, "%s\n", Sanitize(s.ID))
	return err
}

func (e *env) terminate(args []string) error {
	var c common
	fs := flag.NewFlagSet("session terminate", flag.ContinueOnError)
	c.register(fs)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	if len(pos) != 1 {
		return errf(CodeUsage, "session terminate requires exactly one session id")
	}
	if err := e.connect(c); err != nil {
		return err
	}
	if err := e.client.TerminateSession(e.ctx, pos[0]); err != nil {
		return err
	}
	if e.json {
		return e.emitJSON(map[string]any{"terminated": pos[0]})
	}
	_, err = fmt.Fprintf(e.out, "terminated %s\n", Sanitize(pos[0]))
	return err
}

// maxInput bounds one input command; the server accepts far more per message.
const maxInput = 64 << 10

// input types raw text into a session's terminal. Unlike send, this reaches the
// running program immediately, so it needs the same owner token as the browser.
func (e *env) input(args []string) error {
	var c common
	var text string
	var enter bool
	fs := flag.NewFlagSet("session input", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&text, "text", "", "")
	fs.BoolVar(&enter, "enter", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	e.json = c.json
	if len(pos) != 1 {
		return errf(CodeUsage, "session input requires exactly one session id")
	}
	if text == "" {
		b, rerr := io.ReadAll(io.LimitReader(stdinReader, maxInput+1))
		if rerr != nil {
			return errf(CodeError, "reading stdin: %v", rerr)
		}
		text = string(b)
	}
	if enter {
		text += "\r"
	}
	if text == "" || len(text) > maxInput {
		return errf(CodeUsage, "input must be 1-%d bytes (use --text or stdin)", maxInput)
	}
	if err := e.connect(c); err != nil {
		return err
	}
	if err := e.client.SendInput(e.ctx, pos[0], text, 750*time.Millisecond); err != nil {
		return err
	}
	if e.json {
		return e.emitJSON(map[string]any{"session_id": pos[0], "bytes": len(text)})
	}
	_, err = fmt.Fprintf(e.out, "sent %d bytes to %s\n", len(text), Sanitize(pos[0]))
	return err
}
