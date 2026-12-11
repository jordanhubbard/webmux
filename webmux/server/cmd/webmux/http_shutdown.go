package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
)

// net/http gives new connections five seconds or more to send their first
// request during Shutdown. There is no handler to drain on those connections.
type pendingHTTPConnections struct {
	mu          sync.Mutex
	connections map[net.Conn]struct{}
}

func (p *pendingHTTPConnections) observe(conn net.Conn, state http.ConnState) {
	p.mu.Lock()
	if state != http.StateNew {
		delete(p.connections, conn)
	} else if p.connections != nil {
		p.connections[conn] = struct{}{}
	}
	closing := state == http.StateNew && p.connections == nil
	p.mu.Unlock()
	if closing {
		_ = conn.Close()
	}
}

func (p *pendingHTTPConnections) close() {
	p.mu.Lock()
	connections := p.connections
	p.connections = nil
	p.mu.Unlock()
	for conn := range connections {
		_ = conn.Close()
	}
}

// Shut down all listeners within the same grace period. An active request on
// one listener must not postpone closing another listener to new requests.
func shutdownHTTPServers(ctx context.Context, servers []*http.Server) error {
	failures := make([]error, len(servers))
	var draining sync.WaitGroup
	for i, server := range servers {
		draining.Go(func() {
			if err := server.Shutdown(ctx); err != nil {
				_ = server.Close()
				failures[i] = err
			}
		})
	}
	draining.Wait()
	return errors.Join(failures...)
}
