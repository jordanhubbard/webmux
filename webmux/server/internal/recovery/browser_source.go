package recovery

import (
	"context"
	"os"
	"sync"

	"github.com/jordanhubbard/webmux/server/internal/terminalbridge"
)

// cliBrowserSource holds the recovery key only in the terminal's live wrapper.
// Its helper receives a browser-only TLS capability, never that recovery key.
// This source is independent of logging and agent-coordinator enrollment.
type cliBrowserSource struct {
	mu            sync.Mutex
	alive, closed bool
	event         Event
	session, key  string
	relay         *terminalbridge.Source
}

func prepareCLIBrowserSource(event Event, helper string, ownerArgs []string) (*cliBrowserSource, []string) {
	if event.CLI != "codex" || event.Version != "codex-cli "+terminalbridge.CodexVersion || os.Getenv("WEBMUX_BROWSER_CONTROL") != "1" {
		return nil, nil
	}
	session, key := os.Getenv("WEBMUX_RECOVERY_SESSION"), os.Getenv("WEBMUX_RECOVERY_KEY")
	state, err := updateHostState(session, key, false, nil)
	if err != nil || !state.BrowserControl {
		return nil, nil
	}
	source := &cliBrowserSource{event: event, session: session, key: key}
	source.relay, err = terminalbridge.NewSource(source.request)
	if err != nil {
		return nil, nil
	}
	prefix := terminalbridge.LaunchPrefix(event.Version, helper, source.relay.File(), ownerArgs)
	if len(prefix) == 0 {
		source.close()
		return nil, nil
	}
	return source, prefix
}
func (s *cliBrowserSource) request(ctx context.Context, input terminalbridge.Request, execute bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A launch selector, shared daemon, CWD, model input or focused pane cannot
	// stand in for this exact viewer's private native-selection descriptor.
	if ctx.Err() != nil || s.closed || !s.alive || s.event.NativeEvidence != "native-selection" || s.event.SessionID != input.Thread || !ValidNativeID("codex", s.event.SessionID) {
		return terminalbridge.ErrUnavailable
	}
	if !execute {
		state, err := updateHostState(s.session, s.key, false, nil)
		if err != nil || !state.BrowserControl {
			return terminalbridge.ErrUnavailable
		}
		return nil
	}
	return QueueBrowserRequest(s.session, s.key, input.URL)
}
func (s *cliBrowserSource) activate() {
	if s != nil {
		s.mu.Lock()
		if !s.closed {
			s.alive = true
		}
		s.mu.Unlock()
	}
}
func (s *cliBrowserSource) update(event Event) {
	if s != nil {
		s.mu.Lock()
		if s.alive && !s.closed {
			s.event = event
		}
		s.mu.Unlock()
	}
}
func (s *cliBrowserSource) close() {
	if s != nil {
		s.mu.Lock()
		s.alive = false
		s.closed = true
		s.mu.Unlock()
		s.relay.Close()
	}
}
