package main

import (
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
