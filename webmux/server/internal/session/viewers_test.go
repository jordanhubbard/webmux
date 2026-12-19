package session

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func event(t *testing.T, v *Viewer, kind string) Event {
	t.Helper()
	select {
	case <-v.Ready():
		value := v.Take()
		if value["type"] != kind {
			t.Fatalf("event %v, wanted %s", value, kind)
		}
		return value
	case <-time.After(5 * time.Second):
		t.Fatalf("waiting for %s", kind)
		return nil
	}
}
func TestViewerPresenceFocusAndReplay(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "owner")
	(<-launched).output(t, "prior output\n")
	eventually(t, func() bool { text, _ := b.Scrollback("owner", s.ID); return text != "" })
	if _, err := b.Join("foreign", s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign viewer admitted")
	}
	first, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	joined := event(t, first, "viewer_join")
	if joined["focus_owner"] != first.ID || joined["viewer_count"] != 1 {
		t.Fatalf("first join: %v", joined)
	}
	status := event(t, first, "status")
	if status["viewer_id"] != first.ID || status["state"] != "connected" {
		t.Fatalf("status: %v", status)
	}
	if replay := event(t, first, "output"); replay["data"] != "prior output\n" {
		t.Fatalf("replay: %v", replay)
	}
	second, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if joined := event(t, first, "viewer_join"); joined["viewer_count"] != 2 || joined["focus_owner"] != first.ID {
		t.Fatalf("second join: %v", joined)
	}
	event(t, second, "viewer_join")
	event(t, second, "status")
	event(t, second, "output")
	if err := b.Focus("owner", s.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	for _, v := range []*Viewer{first, second} {
		if focused := event(t, v, "focus"); focused["focus_owner"] != second.ID {
			t.Fatalf("focus: %v", focused)
		}
	}
	b.Leave("owner", s.ID, second.ID)
	left := event(t, first, "viewer_leave")
	if _, ok := left["focus_owner"]; ok {
		t.Fatal("focus was silently transferred")
	}
	if left["viewer_count"] != 1 {
		t.Fatal("wrong viewer count")
	}
	if err := b.Delete("owner", s.ID); err != nil {
		t.Fatal(err)
	}
	code, reason := first.CloseReason()
	if code != 1000 || reason != "Session deleted" {
		t.Fatalf("delete close: %d %s", code, reason)
	}
}

func TestViewerCoalescesOnlyAdjacentOutput(t *testing.T) {
	v := &Viewer{ready: make(chan struct{}, 1), done: make(chan struct{})}
	first := Event{"type": "output", "session_id": "one", "data": "abc"}
	v.send(first)
	v.send(Event{"type": "output", "session_id": "one", "data": "😀"})
	v.send(Event{"type": "status", "state": "connected"})
	v.send(Event{"type": "output", "session_id": "one", "data": "def"})
	v.send(Event{"type": "output", "session_id": "two", "data": "ghi"})
	if first["data"] != "abc" {
		t.Fatal("changed an event shared with another viewer")
	}
	if got := event(t, v, "output")["data"]; got != "abc😀" {
		t.Fatalf("merged output: %v", got)
	}
	event(t, v, "status")
	if got := event(t, v, "output")["data"]; got != "def" {
		t.Fatalf("output crossed status boundary: %v", got)
	}
	if got := event(t, v, "output")["data"]; got != "ghi" {
		t.Fatalf("output crossed session boundary: %v", got)
	}
	select {
	case <-v.Ready():
		t.Fatal("empty queue signaled ready")
	default:
	}
	// Exercise wrapping and re-notification after draining the ring.
	for range 300 {
		v.send(first)
		event(t, v, "output")
	}
}

func TestViewerCoalescingLimitAndControlOverflow(t *testing.T) {
	v := &Viewer{ready: make(chan struct{}, 1), done: make(chan struct{})}
	chunk := strings.Repeat("x", 40*1024)
	for range 2 {
		v.send(Event{"type": "output", "session_id": "one", "data": chunk})
	}
	for range 2 {
		if got := event(t, v, "output")["data"]; got != chunk {
			t.Fatal("coalesced entry exceeded 64 KiB")
		}
	}
	for range 128 {
		v.send(Event{"type": "status"})
	}
	select {
	case <-v.Done():
		t.Fatal("closed before reaching queue capacity")
	default:
	}
	v.send(Event{"type": "status"})
	select {
	case <-v.Done():
	default:
		t.Fatal("control overflow did not close viewer")
	}
	if code, _ := v.CloseReason(); code != 1013 {
		t.Fatalf("control overflow close code: %d", code)
	}
}

func TestSlowViewerCannotBlockTerminal(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "owner")
	p := <-launched
	v, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	for range 280 {
		p.output(t, strings.Repeat("x", 32*1024))
	}
	select {
	case <-v.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("slow viewer was not bounded")
	}
	if code, _ := v.CloseReason(); code != 1013 {
		t.Fatalf("slow viewer close code %d", code)
	}
	if value, err := b.Get("owner", s.ID); err != nil || value.State != "connected" {
		t.Fatal("slow viewer stopped terminal")
	}
	b.Leave("owner", s.ID, v.ID)
	next, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	event(t, next, "viewer_join")
	event(t, next, "status")
	if replay := event(t, next, "output"); replay["data"] == "" {
		t.Fatal("reconnect lost scrollback")
	}
}

func TestJoinReplayAndLiveOutputHaveNoGapOrDuplication(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "owner")
	p := <-launched
	var expected strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&expected, "line:%03d\n", i)
	}
	for i := 0; i < 25; i++ {
		p.output(t, fmt.Sprintf("line:%03d\n", i))
	}
	v, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 25; i < 100; i++ {
		p.output(t, fmt.Sprintf("line:%03d\n", i))
	}
	var received strings.Builder
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for received.Len() < expected.Len() {
		select {
		case <-v.Ready():
			value := v.Take()
			if value["type"] == "output" {
				received.WriteString(value["data"].(string))
			}
		case <-timeout.C:
			t.Fatal("missing terminal output")
		}
	}
	if received.String() != expected.String() {
		t.Fatalf("replay/live boundary changed output: %q", received.String())
	}
}

func TestBlockedInputIsBoundedAndShutdownCancelsWriter(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "owner")
	p := <-launched
	p.input = make(chan string) // Simulate a PTY that has stopped reading input.
	busy := false
	for range 300 {
		err := b.Input("owner", s.ID, "input")
		if errors.Is(err, ErrInputBusy) {
			busy = true
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !busy {
		t.Fatal("input was not bounded")
	}
	if len(b.List("owner")) != 1 {
		t.Fatal("blocked input prevented session lookup")
	}
	done := make(chan error, 1)
	go func() { done <- b.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown left blocked input writer")
	}
}

func TestSharedViewersReceiveGeometryBeforeRedrawAndReplay(t *testing.T) {
	b, _, launched := fixture(t)
	s := create(t, b, "owner")
	p := <-launched
	p.output(t, "READY")
	eventually(t, func() bool { value, _ := b.Get("owner", s.ID); return value.State == "connected" })
	first, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	event(t, first, "viewer_join")
	status := event(t, first, "status")
	if status["cols"] != s.Cols || status["rows"] != s.Rows {
		t.Fatalf("join geometry: %#v", status)
	}
	event(t, first, "output")
	second, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	event(t, first, "viewer_join")
	event(t, second, "viewer_join")
	event(t, second, "status")
	event(t, second, "output")
	for _, size := range [][2]int{{100, 30}, {70, 18}} {
		if err := b.Resize("owner", s.ID, size[0], size[1]); err != nil {
			t.Fatal(err)
		}
		p.output(t, "\x1b[HREDRAW")
		for _, viewer := range []*Viewer{first, second} {
			resized := event(t, viewer, "resize")
			if resized["cols"] != size[0] || resized["rows"] != size[1] {
				t.Fatalf("geometry: %#v", resized)
			}
			event(t, viewer, "output")
		}
	}
	rejoined, err := b.Join("owner", s.ID)
	if err != nil {
		t.Fatal(err)
	}
	event(t, rejoined, "viewer_join")
	status = event(t, rejoined, "status")
	if status["cols"] != 70 || status["rows"] != 18 {
		t.Fatalf("rejoin geometry: %#v", status)
	}
	event(t, rejoined, "output")
}
