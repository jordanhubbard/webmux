package session

import (
	"errors"
	"sync"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/screenstate"
)

// Event uses the existing browser WebSocket message field names. Events become
// immutable before entering a viewer queue.
type Event map[string]any

// Viewer is a bounded subscription. The broker never waits for network writes.
// On overflow the client reconnects and receives fresh state and scrollback.
type Viewer struct {
	renderer string
	ID       string
	mu       sync.Mutex
	queue    [128]Event
	head     int
	count    int
	ready    chan struct{}
	done     chan struct{}
	code     int
	reason   string
}

// Notify queues an event for this viewer only.
func (v *Viewer) Notify(event Event) { v.send(event) }

func (v *Viewer) Ready() <-chan struct{} { return v.ready }
func (v *Viewer) Done() <-chan struct{}  { return v.done }

// Take removes one event after Ready signals. A single consumer owns this queue.
func (v *Viewer) Take() Event {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.count == 0 {
		return nil
	}
	event := v.queue[v.head]
	v.queue[v.head] = nil
	v.head = (v.head + 1) % len(v.queue)
	v.count--
	if v.count > 0 {
		v.ready <- struct{}{}
	}
	return event
}

// CloseReason is safe to read after Done closes.
func (v *Viewer) CloseReason() (int, string) { <-v.done; return v.code, v.reason }
func (v *Viewer) finish(code int, reason string) {
	select {
	case <-v.done:
		return
	default:
		v.code, v.reason = code, reason
		close(v.done)
	}
}
func (v *Viewer) send(event Event) {
	v.mu.Lock()
	defer v.mu.Unlock()
	select {
	case <-v.done:
		return
	default:
	}
	// PTY reads have arbitrary chunk boundaries. Combine only adjacent output
	// for the same session, preserving all bytes and control-event ordering.
	// Never wait to form a batch; an idle consumer is notified immediately.
	if event["type"] == "output" && v.count > 0 {
		last := (v.head + v.count - 1) % len(v.queue)
		previous := v.queue[last]
		if previous["type"] == "output" && previous["session_id"] == event["session_id"] {
			before, okBefore := previous["data"].(string)
			after, okAfter := event["data"].(string)
			if okBefore && okAfter && len(before)+len(after) <= 64*1024 {
				v.queue[last] = Event{"type": "output", "session_id": event["session_id"], "data": before + after}
				return
			}
		}
	}
	if v.count == len(v.queue) {
		v.finish(1013, "Viewer is too slow")
		return
	}
	v.queue[(v.head+v.count)%len(v.queue)] = event
	v.count++
	if v.count == 1 {
		v.ready <- struct{}{}
	}
}

var ErrRendererUnsupported = errors.New("Reload WebMux to restore this terminal; the existing job is still running")

func (b *Broker) Join(owner, id string) (*Viewer, error) { return b.JoinWithProfile(owner, id, "") }

// JoinWithProfile checks capabilities under the same lock as replay and live output.
func (b *Broker) JoinWithProfile(owner, id, renderer string) (*Viewer, error) {
	return b.joinWithProfile(owner, id, renderer, nil)
}
func (b *Broker) JoinWithProfileAtGeneration(owner, id, renderer string, generation uint64) (*Viewer, error) {
	return b.joinWithProfile(owner, id, renderer, &generation)
}
func (b *Broker) joinWithProfile(owner, id, renderer string, expected *uint64) (*Viewer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return nil, err
	}
	if expected != nil && e.generation != *expected {
		return nil, ErrRecoveryConflict
	}
	if e.value.Agent() {
		if _, err := b.agents.Access(e.value.AgentID); err != nil {
			return nil, err
		}
	}
	if !screenstate.RendererSupports(renderer, e.requiredRenderer) {
		return nil, ErrRendererUnsupported
	}
	viewerID, err := uuid()
	if err != nil {
		return nil, err
	}
	v := &Viewer{renderer: renderer, ID: viewerID, ready: make(chan struct{}, 1), done: make(chan struct{})}
	if e.viewers == nil {
		e.viewers = map[string]*Viewer{}
	}
	e.viewers[v.ID] = v
	if e.focus == "" {
		e.focus = v.ID
	}
	b.broadcastLocked(e, b.presenceLocked(e, "viewer_join", v.ID))
	b.emitLocked(e, "viewer.joined", map[string]any{"viewer_id": v.ID, "viewer_count": len(e.viewers)})
	status := Event{"type": "status", "session_id": id, "state": e.value.State, "viewer_id": v.ID, "transcript_enabled": e.run != nil && e.run.log.active(), "minimized": e.value.Minimized}
	if e.run != nil && !e.run.restarting.Load() {
		status["input_target"] = inputTarget(e.run.inputNonce, e.run.inputEpoch.Load())
	}
	e.snapshotMetadata(status)
	v.send(status)
	if e.scrollback != "" {
		v.send(Event{"type": "output", "session_id": id, "data": e.replayScreen.prefix() + e.scrollback})
	}
	if e.browserRequest != nil && time.Now().Before(e.browserExpires) {
		v.send(e.browserRequest)
	}
	return v, nil
}
func (b *Broker) Leave(owner, id, viewerID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return
	}
	v := e.viewers[viewerID]
	if v == nil {
		return
	}
	delete(e.viewers, viewerID)
	v.finish(1000, "Viewer left")
	// Match the UI contract: focus is released, not silently transferred. The
	// next focus request (or newly joining viewer) chooses the next owner.
	if e.focus == viewerID {
		e.focus = ""
		if e.run != nil {
			e.run.clipboardRead = nil
		}
	}
	b.broadcastLocked(e, b.presenceLocked(e, "viewer_leave", viewerID))
	b.emitLocked(e, "viewer.left", map[string]any{"viewer_id": viewerID, "viewer_count": len(e.viewers)})
}
func (b *Broker) Focus(owner, id, viewerID string) error { return b.focus(owner, id, viewerID, nil) }
func (b *Broker) FocusAtGeneration(owner, id, viewerID string, generation uint64) error {
	return b.focus(owner, id, viewerID, &generation)
}
func (b *Broker) focus(owner, id, viewerID string, expected *uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return err
	}
	if expected != nil && e.generation != *expected {
		return ErrRecoveryConflict
	}
	v := e.viewers[viewerID]
	if v == nil {
		return ErrNotFound
	}
	select {
	case <-v.done:
		return ErrClosed
	default:
	}
	if e.focus != viewerID && e.run != nil {
		e.run.clipboardRead = nil
	}
	e.focus = viewerID
	b.broadcastLocked(e, b.presenceLocked(e, "focus", ""))
	return nil
}
func (b *Broker) presenceLocked(e *entry, kind, viewerID string) Event {
	event := Event{"type": kind, "session_id": e.value.ID, "viewer_count": len(e.viewers)}
	if viewerID != "" {
		event["viewer_id"] = viewerID
	}
	if e.focus != "" {
		event["focus_owner"] = e.focus
	}
	return event
}
func (b *Broker) broadcastLocked(e *entry, event Event) {
	for _, v := range e.viewers {
		v.send(event)
	}
}
func (b *Broker) closeViewersLocked(e *entry, code int, reason string) {
	for _, v := range e.viewers {
		v.finish(code, reason)
	}
	e.viewers = nil
	e.focus = ""
}

// Acknowledged launch requests are never replayed from scrollback or snapshots.
func (b *Broker) AcknowledgeBrowser(owner, id, requestID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, err := b.ownedLocked(owner, id)
	if err != nil {
		return err
	}
	if err == nil && e.browserRequest != nil && e.browserRequest["request_id"] == requestID {
		if e.browserControlID == requestID {
			previous := e.value.LastBrowserAck
			e.value.LastBrowserAck = requestID
			if err := b.persistLocked(); err != nil {
				e.value.LastBrowserAck = previous
				return err
			}
		}
		e.browserRequest = nil
	}
	return nil
}

func (e *entry) snapshotMetadata(event Event) {
	event["cols"], event["rows"] = e.value.Cols, e.value.Rows
	if e.requiredRenderer != "" {
		event["snapshot_profile"] = e.requiredRenderer
		event["snapshot_token"] = e.rendererToken
	}
}

// Called before starting the new reader. Incompatible viewers receive no part
// of the required snapshot; detaching them never closes the owned process.
func (b *Broker) setSnapshotProfileLocked(e *entry, renderer, token string) {
	e.requiredRenderer, e.rendererToken = renderer, token
	for id, v := range e.viewers {
		if !screenstate.RendererSupports(v.renderer, renderer) {
			v.finish(1008, ErrRendererUnsupported.Error())
			delete(e.viewers, id)
			if e.focus == id {
				e.focus = ""
			}
		}
	}
}
