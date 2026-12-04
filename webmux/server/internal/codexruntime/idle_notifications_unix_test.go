//go:build unix

package codexruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestNegotiatedIdleNotificationBoundary(t *testing.T) {
	for _, ignoreOptOut := range []bool{false, true} {
		name := "supported-opt-out"
		if ignoreOptOut {
			name = "uncooperative-peer-still-refused"
		}
		t.Run(name, func(t *testing.T) { idleNotificationFixture(t, ignoreOptOut) })
	}
}

func idleNotificationFixture(t *testing.T, ignoreOptOut bool) {
	t.Helper()
	// Darwin's default TMPDIR can exhaust the Unix socket pathname limit.
	root, err := os.MkdirTemp("/tmp", "wm952-")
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
	idle, sent := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var socket *websocket.Conn
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer c.Close()
		mu.Lock()
		socket = c
		mu.Unlock()
		lists := 0
		suppressStatus := false
		for {
			var request struct {
				ID     uint64 `json:"id"`
				Method string `json:"method"`
				Params struct {
					Capabilities struct {
						OptOut []string `json:"optOutNotificationMethods"`
					} `json:"capabilities"`
				} `json:"params"`
			}
			if c.ReadJSON(&request) != nil {
				return
			}
			switch request.Method {
			case "initialize":
				if !reflect.DeepEqual(request.Params.Capabilities.OptOut, metadataNotificationOptOut) {
					t.Error("metadata client did not declare the complete exact-name notification opt-out")
				}
				for _, method := range request.Params.Capabilities.OptOut {
					if method == "thread/status/changed" {
						suppressStatus = true
					}
				}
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
					for n := 0; n < maxNotifications+1 && (!suppressStatus || ignoreOptOut); n++ {
						if c.WriteJSON(map[string]any{"method": "thread/status/changed", "params": map[string]any{}}) != nil {
							return
						}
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
	c, err := Dial(ctx, path)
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
	_, err = c.List(ctx, "")
	if ignoreOptOut {
		if !errors.Is(err, ErrProtocol) || !errors.Is(c.current(), ErrUnavailable) {
			t.Fatalf("uncooperative notification flood must close the original connection: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatalf("negotiated idle notifications poisoned the next read: %v", err)
	}
	if err = c.current(); err != nil {
		t.Fatal(err)
	}
}
