package httpapi

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

// A terminal's existing reader owns its closing handshake too. Sending Close
// does not close TCP while unread client data can still discard the response.
// The reader discards subsequent application frames while awaiting peer Close.
type terminalSocketClose struct {
	connection *websocket.Conn
	started    chan struct{}
	once       sync.Once
}

func newTerminalSocketClose(connection *websocket.Conn) *terminalSocketClose {
	return &terminalSocketClose{connection: connection, started: make(chan struct{})}
}

func (c *terminalSocketClose) Active() bool {
	select {
	case <-c.started:
		return true
	default:
		return false
	}
}

func (c *terminalSocketClose) Begin(code int, reason string) {
	c.once.Do(func() {
		close(c.started)
		_ = writeSocketClose(c.connection, code, reason)
		// net.Conn deadlines can be set concurrently with the sole WebSocket
		// reader. Bound the peer response without starting a second reader or
		// extending the terminal client's original deadline.
		_ = c.connection.UnderlyingConn().SetReadDeadline(time.Now().Add(time.Second))
	})
}

// Reject runs before the terminal reader/writer start. It owns the reader until
// the peer responds or the same bounded close deadline expires.
func (c *terminalSocketClose) Reject(message string) {
	_ = c.connection.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = c.connection.WriteJSON(session.Event{"type": "error", "message": message})
	c.Begin(1008, message)
	for {
		if _, _, err := c.connection.ReadMessage(); err != nil {
			return
		}
	}
}
