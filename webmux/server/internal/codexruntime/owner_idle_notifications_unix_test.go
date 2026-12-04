//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestIdleNotificationsDoNotPoisonNextMetadataRead(t *testing.T) {
	root, err := os.MkdirTemp("", "wm-idle-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "daemon.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	idle, sent, drained := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var socket *websocket.Conn
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer c.Close()
		c.SetPongHandler(func(value string) error {
			if value == "idle-drained" {
				close(drained)
			}
			return nil
		})
		mu.Lock()
		socket = c
		mu.Unlock()
		lists := 0
		for {
			var request struct {
				ID     uint64 `json:"id"`
				Method string `json:"method"`
			}
			if c.ReadJSON(&request) != nil {
				return
			}
			switch request.Method {
			case "initialize":
				if c.WriteJSON(map[string]any{"id": request.ID, "result": map[string]any{"userAgent": "fixture"}}) != nil {
					return
				}
			case "initialized":
			case "thread/list":
				lists++
				var thread any
				if json.Unmarshal([]byte(threadJSON), &thread) != nil {
					return
				}
				if c.WriteJSON(map[string]any{"id": request.ID, "result": map[string]any{"data": []any{thread}, "nextCursor": nil}}) != nil {
					return
				}
				if lists == 1 {
					select {
					case <-idle:
					case <-ctx.Done():
						return
					}
					c.SetWriteDeadline(time.Now().Add(time.Second))
					for n := 0; n < maxNotifications+1; n++ {
						if c.WriteJSON(map[string]any{"method": "thread/status/changed", "params": map[string]any{}}) != nil {
							return
						}
					}
					if c.WriteControl(websocket.PingMessage, []byte("idle-drained"), time.Now().Add(time.Second)) != nil {
						return
					}
					close(sent)
				}
			default:
				t.Errorf("unexpected RPC %q", request.Method)
				return
			}
		}
	})}
	go server.Serve(listener)
	defer func() {
		server.Close()
		mu.Lock()
		defer mu.Unlock()
		if socket != nil {
			socket.Close()
		}
	}()
	c, err := DialForOwnerReviews(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.List(ctx, ""); err != nil {
		t.Fatal(err)
	}
	close(idle)
	select {
	case <-sent:
	case <-ctx.Done():
		t.Fatal("idle notifications were not published")
	}
	// The ordered control frame proves the preceding idle notifications were
	// consumed before the next request, independent of goroutine scheduling.
	select {
	case <-drained:
	case <-ctx.Done():
		t.Fatal("idle transport did not drain notifications and answer ping")
	}
	if _, err = c.List(ctx, ""); err != nil {
		t.Fatalf("ordinary idle notifications poisoned the next read: %v", err)
	}
	if err = c.current(); err != nil {
		t.Fatal(err)
	}
}

func TestIdleInvalidFramesInvalidateWithoutAnotherRequest(t *testing.T) {
	for name, raw := range map[string]string{
		"malformed":         "{",
		"invalid-unicode":   string([]byte{0xff}),
		"duplicate-key":     `{"method":"thread/changed","method":"thread/changed"}`,
		"server-request":    `{"method":"item/tool/call","id":99,"params":{}}`,
		"unsolicited-reply": `{"id":2,"result":{"data":[],"nextCursor":null}}`,
		"wrong-id":          `{"id":999,"result":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := daemon(t, func(string, map[string]json.RawMessage) string {
				return `{"id":2,"result":{"data":[` + threadJSON + `],"nextCursor":null}}`
			})
			release := make(chan struct{})
			var sent atomic.Bool
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			f.mu.Lock()
			f.afterReply = func(c *websocket.Conn, method string) {
				if method != "thread/list" || !sent.CompareAndSwap(false, true) {
					return
				}
				select {
				case <-release:
				case <-ctx.Done():
					return
				}
				c.SetWriteDeadline(time.Now().Add(time.Second))
				c.WriteMessage(websocket.TextMessage, []byte(raw))
			}
			f.mu.Unlock()
			c := dialOwnerReview(t, f)
			if _, err := c.List(ctx, ""); err != nil {
				t.Fatal(err)
			}
			close(release)
			select {
			case <-c.readerDone:
			case <-ctx.Done():
				t.Fatal("idle reader did not retire on invalid frame")
			}
			if c.current() == nil {
				t.Fatal("invalid idle frame left native identity usable")
			}
			if got := f.methods(); len(got) != 3 {
				t.Fatalf("unexpected native RPCs: %v", got)
			}
		})
	}
}

func TestCloseSettlesPendingMetadataAndJoinsReader(t *testing.T) {
	entered := make(chan struct{})
	var once sync.Once
	f := daemon(t, func(string, map[string]json.RawMessage) string { once.Do(func() { close(entered) }); return "" })
	c := dialOwnerReview(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.List(ctx, ""); done <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("request never entered")
	}
	c.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("closed request returned metadata")
		}
	case <-ctx.Done():
		t.Fatal("close did not settle pending request")
	}
	select {
	case <-c.readerDone:
	case <-ctx.Done():
		t.Fatal("close did not retire reader")
	}
}

func TestConcurrentMetadataUsesOneBoundedPendingReply(t *testing.T) {
	f := daemon(t, func(string, map[string]json.RawMessage) string {
		return `{"id":2,"result":{"data":[` + threadJSON + `],"nextCursor":null}}`
	})
	c := dialOwnerReview(t, f)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	results := make(chan error, 8)
	for n := 0; n < 8; n++ {
		go func() {
			page, err := c.List(ctx, "")
			if err == nil && (len(page.Data) != 1 || page.Data[0].ID != "thread-1") {
				err = ErrProtocol
			}
			results <- err
		}()
	}
	for n := 0; n < 8; n++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if got := f.methods(); len(got) != 10 {
		t.Fatalf("unexpected native RPCs: %v", got)
	}
}
