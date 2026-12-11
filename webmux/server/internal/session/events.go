package session

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// The event feed is a transient, owner-scoped observation stream built on the
// broker's existing lifecycle points. It is NOT a durable store: nothing here
// is persisted, terminal output never enters it, and a restart starts a new
// epoch. Ordering: within one epoch and one owner, Seq is strictly increasing
// and gap-free. Live delivery is at-most-once and best-effort. There is no
// exactly-once guarantee and no ordering across servers.
//
// Sequence numbers are per owner (not per server) so one account can never
// infer another account's activity from gaps in its own numbering.

const (
	EventRingSize        = 1024 // retained events per owner for resume
	EventQueueSize       = 256  // per-subscriber queue; overflow disconnects
	MaxEventSubsPerOwner = 8
	MaxEventSubsTotal    = 256
)

// ErrTooManySubscribers is returned when a subscriber cap is reached.
var ErrTooManySubscribers = errors.New("too many event subscribers")

// Resync reasons carried by a stream.resync event.
const (
	ResyncEpochChanged = "epoch_changed"
	ResyncTooOld       = "after_too_old"
	ResyncAhead        = "after_ahead"
	ResyncSlow         = "slow_consumer"
	ResyncClosed       = "closed"
)

// FeedEvent is the wire envelope.
type FeedEvent struct {
	Seq       uint64         `json:"seq"`
	Epoch     string         `json:"epoch"`
	Type      string         `json:"type"`
	Time      string         `json:"time"`
	SessionID string         `json:"session_id,omitempty"`
	Data      map[string]any `json:"data"`
}

// EventFilter selects events. A type matches by exact name or, when it ends in
// ".", by prefix ("session." matches every session event). An empty filter
// matches everything.
type EventFilter struct {
	Types   []string
	Session string
}

func (f EventFilter) match(e *FeedEvent) bool {
	if f.Session != "" && e.SessionID != f.Session {
		return false
	}
	if len(f.Types) == 0 {
		return true
	}
	for _, t := range f.Types {
		if e.Type == t || (strings.HasSuffix(t, ".") && strings.HasPrefix(e.Type, t)) {
			return true
		}
	}
	return false
}

type ownerStream struct {
	seq  uint64
	ring []FeedEvent // oldest first, at most ringSize
}

// EventSub is one live subscription. Read C until it closes, then Reason.
type EventSub struct {
	C      chan FeedEvent
	owner  string
	filter EventFilter
	hub    *eventHub
	once   sync.Once
	reason string
}

// Reason reports why C was closed ("" when the subscriber closed it itself).
func (s *EventSub) Reason() string {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	return s.reason
}

// Close unsubscribes. Safe to call repeatedly and concurrently.
func (s *EventSub) Close() { s.hub.drop(s, "") }

type eventHub struct {
	mu        sync.Mutex
	epoch     string
	ringSize  int
	queueSize int
	streams   map[string]*ownerStream
	subs      map[*EventSub]struct{}
	perOwner  map[string]int
	closed    bool
}

func newEventHub() *eventHub {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return &eventHub{epoch: hex.EncodeToString(raw), ringSize: EventRingSize, queueSize: EventQueueSize,
		streams: map[string]*ownerStream{}, subs: map[*EventSub]struct{}{}, perOwner: map[string]int{}}
}

// publish appends to the owner's ring and offers the event to subscribers
// without ever blocking: a full queue disconnects that subscriber.
func (h *eventHub) publish(owner, typ, sessionID string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	st := h.streams[owner]
	if st == nil {
		st = &ownerStream{}
		h.streams[owner] = st
	}
	st.seq++
	ev := FeedEvent{Seq: st.seq, Epoch: h.epoch, Type: typ, Time: time.Now().UTC().Format(time.RFC3339Nano), SessionID: sessionID, Data: data}
	if len(st.ring) >= h.ringSize {
		copy(st.ring, st.ring[1:])
		st.ring = st.ring[:len(st.ring)-1]
	}
	st.ring = append(st.ring, ev)
	for s := range h.subs {
		if s.owner != owner || !s.filter.match(&ev) {
			continue
		}
		select {
		case s.C <- ev:
		default:
			h.dropLocked(s, ResyncSlow)
		}
	}
}

func (h *eventHub) dropLocked(s *EventSub, reason string) {
	s.once.Do(func() {
		s.reason = reason
		delete(h.subs, s)
		if h.perOwner[s.owner]--; h.perOwner[s.owner] <= 0 {
			delete(h.perOwner, s.owner)
		}
		close(s.C)
	})
}

func (h *eventHub) drop(s *EventSub, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dropLocked(s, reason)
}

func (h *eventHub) closeAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		h.dropLocked(s, ResyncClosed)
	}
}

// CloseEventStreams closes live subscriptions and refuses new ones during shutdown.
func (b *Broker) CloseEventStreams() {
	b.events.closeAll()
}

// EventEpoch is the random per-process identifier clients use to detect restarts.
func (b *Broker) EventEpoch() string { return b.events.epoch }

// SubscribeEvents registers a subscriber and returns the backlog after `after`
// atomically, so no event is lost or duplicated between backlog and live.
// afterEpoch may be empty (unknown). When the position cannot be honoured,
// resync is non-empty and backlog is empty: the client must refetch
// GET /api/sessions and continue from head (the owner's latest seq at
// subscription time). after == 0 means "live only, no backlog".
func (b *Broker) SubscribeEvents(owner string, after uint64, afterEpoch string, filter EventFilter) (sub *EventSub, backlog []FeedEvent, resync string, head uint64, err error) {
	h := b.events
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, nil, "", 0, ErrClosed
	}
	if len(h.subs) >= MaxEventSubsTotal || h.perOwner[owner] >= MaxEventSubsPerOwner {
		return nil, nil, "", 0, ErrTooManySubscribers
	}
	st := h.streams[owner]
	if st != nil {
		head = st.seq
	}
	switch {
	case after > 0 && afterEpoch != "" && afterEpoch != h.epoch:
		resync = ResyncEpochChanged
	case after > head:
		resync = ResyncAhead
	case after > 0 && after < head:
		if oldest := st.ring[0].Seq; after+1 < oldest {
			resync = ResyncTooOld
		} else {
			for _, ev := range st.ring[after+1-oldest:] {
				if filter.match(&ev) {
					backlog = append(backlog, ev)
				}
			}
		}
	}
	sub = &EventSub{C: make(chan FeedEvent, h.queueSize), owner: owner, filter: filter, hub: h}
	h.subs[sub] = struct{}{}
	h.perOwner[owner]++
	return sub, backlog, resync, head, nil
}

// emitLocked records a lifecycle observation for the session's owner. Agent
// sessions are internal and excluded, matching Broker.List.
func (b *Broker) emitLocked(e *entry, typ string, data map[string]any) {
	if e.value.Agent() {
		return
	}
	b.events.publish(e.value.Owner, typ, e.value.ID, data)
}

// PublishOwnerEvent records a non-lifecycle observation (for example a
// coordination message receipt) on the owner's feed. Callers must not put
// message text, credentials or other secrets in data.
func (b *Broker) PublishOwnerEvent(owner, typ, sessionID string, data map[string]any) {
	b.events.publish(owner, typ, sessionID, data)
}
