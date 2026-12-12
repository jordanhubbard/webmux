package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

// eventKeepalive is a var so tests can shorten it.
var eventKeepalive = 20 * time.Second

const eventWriteTimeout = 10 * time.Second

// CloseEventStreams ends the owner event feeds so they cannot hold the HTTP
// drain open while the server waits for ordinary requests to finish.
func (s *Server) CloseEventStreams() {
	s.sessions.CloseEventStreams()
}

// parseEventPosition reads the resume position from ?after (and ?epoch) or the
// Last-Event-ID header, whose value is "<epoch>:<seq>" as sent in `id:` lines
// (a bare "<seq>" is also accepted).
func parseEventPosition(r *http.Request) (after uint64, epoch string, err error) {
	raw := r.URL.Query().Get("after")
	epoch = r.URL.Query().Get("epoch")
	if raw == "" {
		if last := r.Header.Get("Last-Event-ID"); last != "" {
			if i := strings.LastIndexByte(last, ':'); i >= 0 {
				epoch, last = last[:i], last[i+1:]
			}
			raw = last
		}
	}
	if raw == "" {
		return 0, epoch, nil
	}
	after, err = strconv.ParseUint(raw, 10, 64)
	return after, epoch, err
}

// streamEvents serves GET /api/events as Server-Sent Events for the
// authenticated owner only. See docs/ARCHITECTURE.md "Event feed".
func (s *Server) streamEvents(w http.ResponseWriter, r *http.Request, owner string) {
	after, afterEpoch, err := parseEventPosition(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Invalid after or Last-Event-ID")
		return
	}
	var filter session.EventFilter
	filter.Session = r.URL.Query().Get("session")
	for _, t := range strings.Split(r.URL.Query().Get("types"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			filter.Types = append(filter.Types, t)
		}
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "Streaming unsupported")
		return
	}
	sub, backlog, resync, head, err := s.sessions.SubscribeEvents(owner, after, afterEpoch, filter)
	switch {
	case errors.Is(err, session.ErrTooManySubscribers):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusTooManyRequests, "Too many event streams")
		return
	case err != nil:
		writeError(w, http.StatusServiceUnavailable, "Event feed unavailable")
		return
	}
	defer sub.Close()
	epoch := s.sessions.EventEpoch()
	rc := http.NewResponseController(w)
	write := func(format string, args ...any) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(eventWriteTimeout))
		if _, err := fmt.Fprintf(w, format, args...); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	send := func(ev session.FeedEvent) bool {
		data, _ := json.Marshal(ev)
		return write("id: %s:%d\nevent: %s\ndata: %s\n\n", ev.Epoch, ev.Seq, ev.Type, data)
	}
	resyncEvent := func(reason string, seq uint64) session.FeedEvent {
		return session.FeedEvent{Seq: seq, Epoch: epoch, Type: "stream.resync", Time: time.Now().UTC().Format(time.RFC3339Nano), Data: map[string]any{"reason": reason}}
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if !write(": webmux events\n\n") {
		return
	}
	if resync != "" && !send(resyncEvent(resync, head)) {
		return
	}
	for _, ev := range backlog {
		if !send(ev) {
			return
		}
	}
	tick := time.NewTicker(eventKeepalive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if !write(": keepalive\n\n") {
				return
			}
		case ev, open := <-sub.C:
			if !open {
				if reason := sub.Reason(); reason != "" {
					send(resyncEvent(reason, 0))
				}
				return
			}
			if !send(ev) {
				return
			}
		}
	}
}
