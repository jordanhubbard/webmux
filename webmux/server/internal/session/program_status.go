package session

import (
	"time"

	"tuios.dev/progstatus"
)

// Program status (OSC 7501, Rex Program Status Protocol) is untrusted,
// terminal-emitted, live-only display data. It is never persisted, never used
// for authorization, and never evidence of task completion. Parsing and every
// discard rule live in tuios.dev/progstatus; this file only finds sequences in
// the output stream without ever altering that stream.

const (
	// ProgramStatusStaleAfter is how long a reported working/blocked state is
	// shown as current before the view marks itself stale.
	ProgramStatusStaleAfter = 15 * time.Minute
	programStatusRate       = 20 // applied updates per second per session
	programStatusPrefix     = "7501;"
)

// ProgramStatusView is the root (highest-urgency) record of a session's
// reported status. Source is always "reported": the terminal said so.
type ProgramStatusView struct {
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

// clone copies the view and recomputes Stale against at.
func (v *ProgramStatusView) clone(at time.Time) *ProgramStatusView {
	if v == nil {
		return nil
	}
	c := *v
	if v.Progress != nil {
		p := *v.Progress
		c.Progress = &p
	}
	c.Stale = false
	if v.State == string(progstatus.Working) || v.State == string(progstatus.Blocked) {
		if t, err := time.Parse(time.RFC3339Nano, v.UpdatedAt); err == nil && at.Sub(t) > ProgramStatusStaleAfter {
			c.Stale = true
		}
	}
	return &c
}

func (v *ProgramStatusView) event(id string) Event {
	e := Event{"type": "program_status", "session_id": id, "state": v.State, "source": v.Source, "updated_at": v.UpdatedAt, "stale": v.Stale, "records": v.Records}
	if v.Kind != "" {
		e["kind"] = v.Kind
	}
	if v.Progress != nil {
		e["progress"] = *v.Progress
	}
	if v.App != "" {
		e["app"] = v.App
	}
	if v.Title != "" {
		e["title"] = v.Title
	}
	if v.Message != "" {
		e["message"] = v.Message
	}
	return e
}

const (
	psNormal = iota
	psEsc
	psPrefix
	psBody
	psBodyEsc
)

// programStatusTracker is a bounded, chunk-boundary-safe OSC 7501 observer.
// It holds at most progstatus.MaxSequence bytes of a partial sequence.
type programStatusTracker struct {
	store  progstatus.Store
	state  int
	match  int
	body   []byte
	tokens float64
	last   time.Time
	now    func() time.Time
	shown  bool
}

// Feed observes data (which the caller forwards unchanged) and returns the
// resulting view when it changed. cleared reports the status went away.
func (t *programStatusTracker) Feed(data string) (view *ProgramStatusView, cleared bool) {
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch t.state {
		case psNormal:
			if c == 0x1b {
				t.state = psEsc
			}
		case psEsc:
			switch c {
			case ']':
				t.state, t.match = psPrefix, 0
			case 0x1b:
			default:
				t.state = psNormal
			}
		case psPrefix:
			switch {
			case c == programStatusPrefix[t.match]:
				if t.match++; t.match == len(programStatusPrefix) {
					t.state, t.body = psBody, t.body[:0]
				}
			case c == 0x1b:
				t.state = psEsc
			default:
				t.state = psNormal
			}
		case psBody, psBodyEsc:
			terminated, bel := false, false
			switch {
			case t.state == psBodyEsc && c == '\\':
				terminated = true
			case t.state == psBodyEsc:
				t.state = psNormal
				if c == 0x1b {
					t.state = psEsc
				}
				continue
			case c == 0x07:
				terminated, bel = true, true
			case c == 0x1b:
				t.state = psBodyEsc
				continue
			case c == 0x18 || c == 0x1a: // CAN/SUB abort the sequence
				t.state = psNormal
				continue
			}
			if terminated {
				t.state = psNormal
				if v, cl := t.apply(t.body, bel); v != nil || cl {
					view, cleared = v, cl
				}
				continue
			}
			if len(t.body) >= progstatus.MaxSequence {
				t.state, t.body = psNormal, t.body[:0] // drop and resync
				continue
			}
			t.body = append(t.body, c)
		}
	}
	return view, cleared
}

func (t *programStatusTracker) allow(now time.Time) bool {
	if t.last.IsZero() {
		t.tokens = programStatusRate
	} else {
		t.tokens = min(programStatusRate, t.tokens+now.Sub(t.last).Seconds()*programStatusRate)
	}
	t.last = now
	if t.tokens < 1 {
		return false
	}
	t.tokens--
	return true
}

func (t *programStatusTracker) apply(body []byte, bel bool) (*ProgramStatusView, bool) {
	if progstatus.IsQuery(body) {
		return nil, false // feature query: WebMux never answers
	}
	report, ok := progstatus.Parse(body, progstatus.SequenceLen(len(programStatusPrefix)+len(body), bel))
	if !ok {
		return nil, false
	}
	clock := t.now
	if clock == nil {
		clock = time.Now
	}
	now := clock()
	if !t.allow(now) {
		return nil, false
	}
	t.store.Apply(report, now.UnixNano())
	return t.summary()
}

func (t *programStatusTracker) summary() (*ProgramStatusView, bool) {
	records := t.store.Records()
	root, ok := progstatus.Summary(records)
	if !ok {
		was := t.shown
		t.shown = false
		return nil, was
	}
	t.shown = true
	v := &ProgramStatusView{State: string(root.State), Kind: string(root.Kind), App: root.EffectiveApp, Title: root.Title, Message: root.Msg, Source: "reported", UpdatedAt: time.Unix(0, root.At).UTC().Format(time.RFC3339Nano), Records: len(records)}
	if root.Progress != progstatus.NoProgress {
		p := root.Progress
		v.Progress = &p
	}
	return v, false
}

// programStatusLocked applies output-derived changes to the session record and
// notifies viewers. The raw output has already been (and stays) unmodified.
func (b *Broker) programStatusLocked(e *entry, r *run, data string) {
	view, cleared := r.programStatus.Feed(data)
	switch {
	case view != nil:
		e.value.ProgramStatus = view
		b.broadcastLocked(e, view.event(e.value.ID))
		b.emitLocked(e, "program.status_changed", view.feedData())
	case cleared:
		e.value.ProgramStatus = nil
		b.broadcastLocked(e, Event{"type": "program_status", "session_id": e.value.ID, "cleared": true})
		b.emitLocked(e, "program.status_changed", map[string]any{"cleared": true})
	}
}

// resetProgramStatusLocked is used when a process starts or ends: a status
// reported by an earlier process must not outlive it. Each run owns a fresh
// tracker, so only the session's visible copy needs clearing.
func (b *Broker) resetProgramStatusLocked(e *entry) {
	if e.value.ProgramStatus != nil {
		e.value.ProgramStatus = nil
		b.broadcastLocked(e, Event{"type": "program_status", "session_id": e.value.ID, "cleared": true})
		b.emitLocked(e, "program.status_changed", map[string]any{"cleared": true})
	}
}

// feedData is the event-feed projection of a status. It deliberately omits
// title and message (and never carries terminal output); clients that need
// them refetch GET /api/sessions.
func (v *ProgramStatusView) feedData() map[string]any {
	d := map[string]any{"cleared": false, "state": v.State, "source": v.Source, "updated_at": v.UpdatedAt, "stale": v.Stale, "records": v.Records}
	if v.Kind != "" {
		d["kind"] = v.Kind
	}
	if v.Progress != nil {
		d["progress"] = *v.Progress
	}
	if v.App != "" {
		d["app"] = v.App
	}
	return d
}
