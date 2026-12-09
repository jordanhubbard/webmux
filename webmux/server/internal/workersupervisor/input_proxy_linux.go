//go:build linux

package workersupervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
	"golang.org/x/sys/unix"
)

// nativeInputProxy is a lifetime-owned, content-free gate for official CLI
// clients. Controller RPC uses the real private native socket. External clients
// use this socket so a durable fence can drain acknowledged RPCs before pause.
// It never retries requests, interprets goals or fabricates native replies.
type nativeInputProxy struct {
	group     string
	mu        sync.Mutex
	socket    string
	fenced    bool
	uncertain bool
	changed   chan struct{}
	clients   map[*inputClient]bool
}
type inputClient struct {
	frontend, upstream *websocket.Conn
	server             map[string]bool // native requests; true after a client response awaits resolution
	pending            map[string]bool // true means potentially mutating, unknown RPC semantics
}

func newNativeInputProxy(socket string, group ...string) *nativeInputProxy {
	p := &nativeInputProxy{socket: socket, changed: make(chan struct{}), clients: map[*inputClient]bool{}}
	if len(group) > 0 {
		p.group = group[0]
	}
	return p
}
func (p *nativeInputProxy) notifyLocked() { close(p.changed); p.changed = make(chan struct{}) }

// Read-only requests can be abandoned without uncertainty about job mutation.
// Unknown methods are treated as mutating, including experimental/new methods.
func inputReadOnly(method string) bool {
	switch method {
	case "initialize", "thread/read", "thread/list", "thread/loaded/list", "thread/goal/get", "model/list", "config/read", "account/read", "account/rateLimits/read":
		return true
	default:
		return false
	}
}
func inputFrame(raw []byte) (string, string, error) {
	if !utf8.Valid(raw) {
		return "", "", ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return "", "", ErrInvalid
	}
	fields := map[string]json.RawMessage{}
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || len(fields) >= 16 {
			return "", "", ErrInvalid
		}
		if _, exists := fields[name]; exists {
			return "", "", ErrInvalid
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return "", "", ErrInvalid
		}
		fields[name] = value
	}
	if _, err = decoder.Token(); err != nil {
		return "", "", ErrInvalid
	}
	if _, err = decoder.Token(); err != io.EOF {
		return "", "", ErrInvalid
	}
	var frame struct {
		ID     json.RawMessage
		Method string
	}
	frame.ID = fields["id"]
	if method, exists := fields["method"]; exists && json.Unmarshal(method, &frame.Method) != nil {
		return "", "", ErrInvalid
	}
	id := ""
	if len(frame.ID) > 0 && string(frame.ID) != "null" {
		// Preserve JSON type: numeric 1 and string "1" are distinct IDs.
		var s string
		var n json.Number
		if json.Unmarshal(frame.ID, &s) != nil && json.Unmarshal(frame.ID, &n) != nil {
			return "", "", ErrInvalid
		}
		if len(frame.ID) > 256 {
			return "", "", ErrInvalid
		}
		id = string(frame.ID)
	}
	if frame.Method == "" {
		_, result := fields["result"]
		_, failure := fields["error"]
		if id == "" || result == failure {
			return "", "", ErrInvalid
		}
	}
	return id, frame.Method, nil
}
func (p *nativeInputProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Context().Value(peerKey{}) != true || r.Method != "GET" || (r.URL.Path != "/" && r.URL.Path != "/rpc") || r.URL.RawQuery != "" {
		http.Error(w, "unavailable", 403)
		return
	}
	c := &inputClient{pending: map[string]bool{}, server: map[string]bool{}}
	p.mu.Lock()
	if p.fenced || p.uncertain || len(p.clients) >= 16 {
		p.mu.Unlock()
		http.Error(w, "input fenced", 409)
		return
	}
	p.clients[c] = true
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		for _, mutating := range c.pending {
			if mutating {
				p.uncertain = true
			}
		}
		for _, submitted := range c.server {
			if submitted {
				p.uncertain = true
			}
		}
		delete(p.clients, c)
		p.notifyLocked()
		p.mu.Unlock()
		if c.frontend != nil {
			c.frontend.Close()
		}
		if c.upstream != nil {
			c.upstream.Close()
		}
	}()
	d := websocket.Dialer{HandshakeTimeout: 2 * time.Second, NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		// Official native listeners may publish a long-path symlink to their
		// short socket. Resolve and pin its owned private target before dialing.
		if privateDirectory(filepath.Dir(p.socket)) != nil {
			return nil, ErrRetained
		}
		link, e := os.Lstat(p.socket)
		if e != nil {
			return nil, e
		}
		stat, ok := link.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != uint32(os.Geteuid()) {
			return nil, ErrRetained
		}
		real, e := filepath.EvalSymlinks(p.socket)
		if e != nil || privateDirectory(filepath.Dir(real)) != nil {
			return nil, ErrRetained
		}
		info, e := os.Lstat(real)
		if e != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0022 != 0 {
			return nil, ErrRetained
		}
		conn, e := (&net.Dialer{}).DialContext(ctx, "unix", real)
		if e != nil {
			return nil, e
		}
		after, e := os.Lstat(real)
		if e != nil || !os.SameFile(info, after) || !sameUID(conn) || !p.nativePeer(conn) {
			conn.Close()
			return nil, ErrRetained
		}
		return conn, nil
	}}
	upstream, _, err := d.DialContext(r.Context(), "ws://localhost/rpc", nil)
	if err != nil {
		http.Error(w, "native unavailable", 503)
		return
	}
	p.mu.Lock()
	c.upstream = upstream
	denied := p.fenced || p.uncertain
	p.mu.Unlock()
	if denied {
		http.Error(w, "input fenced", 409)
		return
	}
	frontend, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	p.mu.Lock()
	c.frontend = frontend
	denied = p.fenced || p.uncertain
	p.mu.Unlock()
	if denied {
		return
	}
	frontend.SetReadLimit(8 << 20)
	upstream.SetReadLimit(32 << 20)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer frontend.Close()
		for {
			kind, raw, e := upstream.ReadMessage()
			if e != nil {
				return
			}
			id, method, e := inputFrame(raw)
			if e != nil {
				return
			}
			p.mu.Lock()
			invalid := false
			if id != "" && method == "" {
				delete(c.pending, id)
				p.notifyLocked()
			}
			if id != "" && method != "" {
				_, duplicate := c.server[id]
				if duplicate || len(c.server) >= 128 {
					invalid = true
				} else {
					c.server[id] = false
				}
			}
			if method == "serverRequest/resolved" {
				var resolved struct {
					Params struct {
						ID json.RawMessage `json:"requestId"`
					} `json:"params"`
				}
				if json.Unmarshal(raw, &resolved) != nil || len(resolved.Params.ID) == 0 {
					invalid = true
				} else {
					delete(c.server, string(resolved.Params.ID))
					p.notifyLocked()
				}
			}
			p.mu.Unlock()
			if invalid {
				return
			}

			_ = frontend.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if frontend.WriteMessage(kind, raw) != nil {
				return
			}
		}
	}()
	defer func() { upstream.Close(); frontend.Close(); <-finished }()
	for {
		kind, raw, e := frontend.ReadMessage()
		if e != nil {
			return
		}
		id, method, e := inputFrame(raw)
		if e != nil || method != "" && id == "" && method != "initialized" {
			return
		}
		p.mu.Lock()
		if p.fenced || p.uncertain {
			p.mu.Unlock()
			continue
		} // No new input after the fence.
		if method == "" && id != "" {
			submitted, exists := c.server[id]
			if !exists || submitted {
				p.mu.Unlock()
				return
			}
			c.server[id] = true
		}
		if method != "" && id != "" {
			if _, exists := c.pending[id]; exists || len(c.pending) >= 128 {
				p.mu.Unlock()
				return
			}
			c.pending[id] = !inputReadOnly(method)
		}
		_ = upstream.SetWriteDeadline(time.Now().Add(2 * time.Second))
		e = upstream.WriteMessage(kind, raw)
		p.mu.Unlock()
		if e != nil {
			return
		}
	}
}

// Fence is irreversible for this lifetime. Unknown write outcomes remain
// uncertain; a disconnect or missing client is never a positive drain receipt.
func (p *nativeInputProxy) Fence(ctx context.Context) error {
	for {
		p.mu.Lock()
		p.fenced = true
		if p.uncertain {
			p.mu.Unlock()
			return ErrRetained
		}
		pending := false
		var connections []*websocket.Conn
		for c := range p.clients {
			pending = pending || len(c.pending) > 0
			for _, submitted := range c.server {
				pending = pending || submitted
			}
			if c.frontend != nil {
				connections = append(connections, c.frontend)
			}
			if c.upstream != nil {
				connections = append(connections, c.upstream)
			}
		}
		changed := p.changed
		p.mu.Unlock()
		if !pending {
			for _, c := range connections {
				_ = c.Close()
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.Join(ErrRetained, ctx.Err())
		case <-changed:
		}
	}
}

func validInputSocket(socket string) bool {
	return filepath.IsAbs(socket) && filepath.Clean(socket) == socket && len(socket) <= 100 && privateDirectory(filepath.Dir(socket)) == nil
}
func nativeTarget(spec executiondomain.Spec) string {
	if len(spec.Command) != 4 || spec.Command[1] != "app-server" || spec.Command[2] != "--listen" {
		return ""
	}
	path := strings.TrimPrefix(spec.Command[3], "unix://")
	if path == spec.Command[3] || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return ""
	}
	return path
}

func (p *nativeInputProxy) Close() {
	p.mu.Lock()
	p.fenced = true
	var conns []*websocket.Conn
	for c := range p.clients {
		if c.frontend != nil {
			conns = append(conns, c.frontend)
		}
		if c.upstream != nil {
			conns = append(conns, c.upstream)
		}
	}
	p.notifyLocked()
	p.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (p *nativeInputProxy) nativePeer(conn net.Conn) bool {
	if p.group == "" {
		return true
	} // Protocol fixtures omit a process domain.
	local, ok := conn.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := local.SyscallConn()
	if err != nil {
		return false
	}
	pid := int32(0)
	if raw.Control(func(fd uintptr) {
		peer, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if e == nil && peer != nil {
			pid = peer.Pid
		}
	}) != nil || pid <= 1 {
		return false
	}
	group, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(group), "\n") {
		if line == "0::"+p.group {
			return true
		}
	}
	return false
}
