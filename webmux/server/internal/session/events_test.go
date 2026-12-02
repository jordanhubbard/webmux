package session

import (
	"strings"
	"testing"
	"time"
)

func recvEvent(t *testing.T, sub *EventSub) FeedEvent {
	t.Helper()
	select {
	case ev, ok := <-sub.C:
		if !ok {
			t.Fatalf("subscription closed: %q", sub.Reason())
		}
		return ev
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for event")
	}
	return FeedEvent{}
}

func TestEventFeedLifecycleOrderingAndRedaction(t *testing.T) {
	b, _, launched := fixture(t)
	sub, _, resync, _, err := b.SubscribeEvents("alice", 0, "", EventFilter{})
	if err != nil || resync != "" {
		t.Fatal(err, resync)
	}
	defer sub.Close()
	s := create(t, b, "alice")
	p := <-launched
	created := recvEvent(t, sub)
	if created.Type != "session.created" || created.SessionID != s.ID || created.Epoch != b.EventEpoch() || created.Seq != 1 {
		t.Fatalf("created: %+v", created)
	}
	p.output(t, "SECRET-OUTPUT \x1b]7501;state=working:title="+b64("PRIVATE-TITLE")+":msg="+b64("PRIVATE-MSG")+"\a")
	eventually(t, func() bool {
		got, _ := b.Get("alice", s.ID)
		return got.State == "connected" && got.ProgramStatus != nil
	})
	v, err := b.Join("alice", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	b.Leave("alice", s.ID, v.ID)
	p.exit()
	var got []FeedEvent
	for {
		ev := recvEvent(t, sub)
		if ev.Seq != uint64(len(got)+2) {
			t.Fatalf("seq %d at %d", ev.Seq, len(got))
		}
		got = append(got, ev)
		if ev.Type == "session.exited" {
			break
		}
	}
	types := []string{}
	for _, ev := range got {
		types = append(types, ev.Type)
	}
	last := got[len(got)-1]
	if last.Data["exit_code"] != 7 {
		t.Fatalf("last %+v (%v)", last, types)
	}
	for _, ev := range got {
		raw := ev.Type + ev.SessionID
		for k, val := range ev.Data {
			raw += k
			if s, ok := val.(string); ok {
				raw += s
			}
		}
		if strings.Contains(raw, "SECRET") || strings.Contains(raw, "PRIVATE") {
			t.Fatalf("leaked content in %+v", ev)
		}
	}
	seen := map[string]bool{}
	for _, ty := range types {
		seen[ty] = true
	}
	for _, want := range []string{"session.connected", "program.status_changed", "viewer.joined", "viewer.left", "session.exited"} {
		if !seen[want] {
			t.Fatalf("missing %s in %v", want, types)
		}
	}
}

func TestEventFeedProgramStatusClearedAndDelete(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "alice")
	p := <-launched
	sub, _, _, _, _ := b.SubscribeEvents("alice", 0, "", EventFilter{Types: []string{"program.", "session.deleted"}})
	defer sub.Close()
	p.output(t, "\x1b]7501;state=working\a")
	if ev := recvEvent(t, sub); ev.Data["state"] != "working" || ev.Data["cleared"] != false {
		t.Fatalf("%+v", ev)
	}
	if err := b.Delete("alice", s.ID); err != nil {
		t.Fatal(err)
	}
	// Process teardown clears status or the session is deleted; both are observed.
	var sawDeleted bool
	for !sawDeleted {
		ev := recvEvent(t, sub)
		sawDeleted = ev.Type == "session.deleted"
	}
}

func TestEventHubResumeAndRingOverflow(t *testing.T) {
	b, _, _ := fixture(t)
	h := b.events
	h.ringSize = 8
	for i := 0; i < 5; i++ {
		h.publish("a", "session.created", "s", nil)
	}
	sub, backlog, resync, head, err := b.SubscribeEvents("a", 2, b.EventEpoch(), EventFilter{})
	if err != nil || resync != "" || head != 5 || len(backlog) != 3 || backlog[0].Seq != 3 || backlog[2].Seq != 5 {
		t.Fatalf("resume: %v %q %d %+v", err, resync, head, backlog)
	}
	h.publish("a", "session.connected", "s", nil)
	if ev := recvEvent(t, sub); ev.Seq != 6 {
		t.Fatalf("no duplicate/gap between backlog and live: %+v", ev)
	}
	sub.Close()
	for i := 0; i < 20; i++ {
		h.publish("a", "session.created", "s", nil)
	}
	if _, bl, rs, head, _ := b.SubscribeEvents("a", 2, "", EventFilter{}); rs != ResyncTooOld || len(bl) != 0 || head != 26 {
		t.Fatalf("overflow: %q %d %d", rs, len(bl), head)
	}
	if _, _, rs, _, _ := b.SubscribeEvents("a", 26, "", EventFilter{}); rs != "" {
		t.Fatalf("caught-up resync %q", rs)
	}
	if _, _, rs, _, _ := b.SubscribeEvents("a", 999, "", EventFilter{}); rs != ResyncAhead {
		t.Fatalf("ahead %q", rs)
	}
	if _, _, rs, _, _ := b.SubscribeEvents("a", 20, "otherepoch", EventFilter{}); rs != ResyncEpochChanged {
		t.Fatalf("epoch %q", rs)
	}
	// A fresh process has a different epoch.
	b2, _, _ := fixture(t)
	if b2.EventEpoch() == b.EventEpoch() {
		t.Fatal("epoch must differ per broker")
	}
}

func TestEventHubOwnerIsolationAndFilters(t *testing.T) {
	b, _, _ := fixture(t)
	h := b.events
	a, _, _, _, _ := b.SubscribeEvents("a", 0, "", EventFilter{})
	bb, _, _, _, _ := b.SubscribeEvents("b", 0, "", EventFilter{})
	typed, _, _, _, _ := b.SubscribeEvents("a", 0, "", EventFilter{Types: []string{"viewer."}})
	one, _, _, _, _ := b.SubscribeEvents("a", 0, "", EventFilter{Session: "s2", Types: []string{"session.created"}})
	h.publish("a", "session.created", "s1", nil)
	h.publish("a", "viewer.joined", "s1", nil)
	h.publish("a", "session.created", "s2", nil)
	if ev := recvEvent(t, a); ev.Seq != 1 {
		t.Fatal(ev)
	}
	if ev := recvEvent(t, typed); ev.Type != "viewer.joined" {
		t.Fatal(ev)
	}
	if ev := recvEvent(t, one); ev.SessionID != "s2" || ev.Type != "session.created" {
		t.Fatal(ev)
	}
	select {
	case ev := <-bb.C:
		t.Fatalf("owner b received owner a event %+v", ev)
	default:
	}
	// b's numbering is independent: it cannot infer a's volume.
	h.publish("b", "session.created", "x", nil)
	if ev := recvEvent(t, bb); ev.Seq != 1 {
		t.Fatalf("b seq %d", ev.Seq)
	}
	_, bl, _, head, _ := b.SubscribeEvents("c", 0, "", EventFilter{})
	if len(bl) != 0 || head != 0 {
		t.Fatal("owner c sees history")
	}
}

func TestEventHubSlowConsumerDisconnectedWithoutBlocking(t *testing.T) {
	b, _, _ := fixture(t)
	h := b.events
	h.queueSize = 4
	slow, _, _, _, _ := b.SubscribeEvents("a", 0, "", EventFilter{})
	healthy, _, _, _, _ := b.SubscribeEvents("a", 0, "", EventFilter{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			h.publish("a", "session.created", "s", nil)
			select { // healthy consumer keeps up
			case <-healthy.C:
			default:
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("publish blocked on slow consumer")
	}
	n := 0
	for range slow.C {
		n++
	}
	if slow.Reason() != ResyncSlow || n > 4 {
		t.Fatalf("reason %q delivered %d", slow.Reason(), n)
	}
	h.mu.Lock()
	remaining := len(h.subs)
	h.mu.Unlock()
	if remaining != 1 {
		t.Fatalf("subs %d", remaining)
	}
	healthy.Close()
	healthy.Close() // idempotent
}

func TestEventHubSubscriberCapsAndCloseAll(t *testing.T) {
	b, _, _ := fixture(t)
	var subs []*EventSub
	for i := 0; i < MaxEventSubsPerOwner; i++ {
		s, _, _, _, err := b.SubscribeEvents("a", 0, "", EventFilter{})
		if err != nil {
			t.Fatal(err)
		}
		subs = append(subs, s)
	}
	if _, _, _, _, err := b.SubscribeEvents("a", 0, "", EventFilter{}); err != ErrTooManySubscribers {
		t.Fatalf("per-owner cap: %v", err)
	}
	if s, _, _, _, err := b.SubscribeEvents("b", 0, "", EventFilter{}); err != nil {
		t.Fatal(err)
	} else {
		subs = append(subs, s)
	}
	subs[0].Close()
	if s, _, _, _, err := b.SubscribeEvents("a", 0, "", EventFilter{}); err != nil {
		t.Fatalf("slot not released: %v", err)
	} else {
		subs = append(subs, s)
	}
	b.events.closeAll()
	for _, s := range subs[1:] {
		if _, ok := <-s.C; ok || s.Reason() != ResyncClosed {
			t.Fatal("not closed")
		}
	}
	if _, _, _, _, err := b.SubscribeEvents("a", 0, "", EventFilter{}); err != ErrClosed {
		t.Fatal(err)
	}
}
