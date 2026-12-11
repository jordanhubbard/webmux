package httpapi

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

const nodeDiscoveryUnavailable = "Network discovery unavailable; manually configured peers remain available"
const nodeDiscoveryStarting = "Starting network discovery. Manual connections are available."

type nodeDiscoverySnapshot struct {
	policy  discovery.NodePolicy
	browser *discovery.NodeBrowser
	message string
}

type nodeDiscoveryRuntime struct {
	mu        sync.Mutex
	snapshot  nodeDiscoverySnapshot
	cancel    context.CancelFunc
	started   chan struct{}
	peersDone chan struct{}
	stopped   bool
}

// StartNodeDiscovery uses the actual bound address and ports. The returned
// channel closes when discovery is ready or its startup attempt has ended.
// Serving requests and restoring sessions can proceed while the OS authorizes
// the discovery transport.
func (s *Server) StartNodeDiscovery(host string, httpPort, httpsPort int, listenAddress string) <-chan struct{} {
	port := httpPort
	if httpsPort > 0 {
		port = httpsPort
	}
	return s.startNodeDiscovery(discovery.NodeOptions{
		ListenAddress: listenAddress, Host: host, HTTPPort: httpPort, Port: port, TLS: httpsPort > 0,
	}, discovery.StartNodes)
}

func (s *Server) startNodeDiscovery(options discovery.NodeOptions, start func(context.Context, discovery.NodeOptions) (*discovery.NodeBrowser, error)) <-chan struct{} {
	state := &s.nodeDiscovery
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.started != nil {
		return state.started
	}
	started := make(chan struct{})
	state.started = started
	if state.stopped {
		close(started)
		return started
	}
	p, err := discovery.LoadNodePolicy(s.store)
	state.snapshot.policy = p
	if err != nil {
		state.snapshot.message = nodeDiscoveryUnavailable
		s.logger.Warn("WebMux node discovery unavailable", "error", err)
		close(started)
		return started
	}
	options.ID, options.Browse, options.Advertise, options.Interfaces = p.ID, p.Browse, p.Advertise, p.Interfaces
	ctx, cancel := context.WithCancel(context.Background())
	state.cancel = cancel
	state.snapshot.message = nodeDiscoveryStarting
	go func() {
		if ctx.Err() != nil {
			close(started)
			return
		}
		browser, err := start(ctx, options)
		state.mu.Lock()
		if state.started != started || state.stopped {
			state.mu.Unlock()
			if browser != nil {
				_ = browser.Close()
			}
			close(started)
			return
		}
		state.snapshot.browser = browser
		state.snapshot.message = ""
		if err != nil {
			state.snapshot.message = nodeDiscoveryUnavailable
		}
		var peersDone chan struct{}
		if err == nil && p.Browse && browser != nil {
			peersDone = make(chan struct{})
			state.peersDone = peersDone
		}
		state.mu.Unlock()
		close(started)
		if err != nil {
			s.logger.Warn("WebMux node discovery unavailable", "error", err)
		}
		if peersDone != nil {
			defer close(peersDone)
			s.maintainNodePeers(ctx, browser)
		}
	}()
	return started
}

func (s *Server) nodeDirectorySnapshot() nodeDiscoverySnapshot {
	state := &s.nodeDiscovery
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.snapshot
}

func (s *Server) stopNodeDiscovery(shuttingDown bool) error {
	state := &s.nodeDiscovery
	state.mu.Lock()
	state.stopped = state.stopped || shuttingDown
	if state.cancel != nil {
		state.cancel()
	}
	browser, peersDone := state.snapshot.browser, state.peersDone
	state.snapshot.browser, state.snapshot.message = nil, ""
	state.started, state.cancel, state.peersDone = nil, nil, nil
	state.mu.Unlock()
	// Startup may still be in an OS registration call. Its worker closes any
	// browser that arrives after shutdown without delaying controller teardown.
	if peersDone != nil {
		<-peersDone
	}
	if browser != nil {
		return browser.Close()
	}
	return nil
}

func (s *Server) getDiscoveredNodes(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	candidates := []discovery.Candidate{}
	snapshot := s.nodeDirectorySnapshot()
	started, discoveryError := snapshot.browser != nil, snapshot.message
	if started && snapshot.browser.Err() != nil {
		started = false
		discoveryError = nodeDiscoveryUnavailable
	}
	if started {
		candidates = snapshot.browser.Snapshot(time.Now())
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"contract": "webmux-node-discovery/v1", "policy": snapshot.policy, "started": started, "error": discoveryError, "candidates": candidates})
}
