//go:build linux

package workersupervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func inputProxyFixture(t *testing.T) (*nativeInputProxy, *websocket.Conn, <-chan []byte, chan<- []byte) {
	t.Helper()
	dir, err := os.MkdirTemp("", "wm-input-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "native.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(socket, 0600); err != nil {
		t.Fatal(err)
	}
	received := make(chan []byte, 8)
	replies := make(chan []byte, 8)
	stop := make(chan struct{})
	native := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rpc" {
			http.NotFound(w, r)
			return
		}
		conn, e := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer conn.Close()
		done := make(chan struct{})
		defer close(done)
		go func() {
			defer conn.Close()
			for {
				select {
				case reply := <-replies:
					if conn.WriteMessage(websocket.TextMessage, reply) != nil {
						return
					}
				case <-stop:
					return
				case <-done:
					return
				}
			}
		}()
		for {
			_, raw, e := conn.ReadMessage()
			if e != nil {
				return
			}
			select {
			case received <- raw:
			case <-stop:
				return
			}
		}

	})}
	go native.Serve(listener)
	p := newNativeInputProxy(socket)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), peerKey{}, true)))
	}))
	t.Cleanup(func() { p.Close(); close(stop); server.Close(); native.Close(); listener.Close() })
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return p, conn, received, replies
}
func inputReceive(t *testing.T, received <-chan []byte) []byte {
	t.Helper()
	select {
	case raw := <-received:
		return raw
	case <-time.After(time.Second):
		t.Fatal("native request missing")
		return nil
	}
}
func waitInputFenced(t *testing.T, p *nativeInputProxy) {
	t.Helper()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		p.mu.Lock()
		fenced := p.fenced
		p.mu.Unlock()
		if fenced {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("input fence not installed")
		case <-tick.C:
		}
	}
}
func TestNativeInputProxyDrainsBeforeFenceAndNeverForwardsLaterInput(t *testing.T) {
	p, conn, received, replies := inputProxyFixture(t)
	if err := conn.WriteJSON(map[string]any{"id": 1, "method": "initialize"}); err != nil {
		t.Fatal(err)
	}
	inputReceive(t, received)
	replies <- []byte(`{"id":1,"result":{}}`)
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(map[string]any{"id": 2, "method": "thread/goal/set", "params": map[string]any{"objective": "original"}}); err != nil {
		t.Fatal(err)
	}
	inputReceive(t, received)
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() { done <- p.Fence(ctx) }()
	waitInputFenced(t, p)
	select {
	case err := <-done:
		t.Fatalf("fence preceded pending reply: %v", err)
	default:
	}
	_ = conn.WriteJSON(map[string]any{"id": 3, "method": "thread/goal/set"})
	replies <- []byte(`{"method":"thread/status/changed","params":{"status":"active"}}`)
	// A native notification is not an acknowledgement of the outstanding write.
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("notification acknowledged write: %v", err)
	default:
	}
	replies <- []byte(`{"id":2,"result":{}}`)

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("pending reply did not drain")
	}
	select {
	case raw := <-received:
		t.Fatalf("post-fence input forwarded: %s", raw)
	default:
	}
}
func TestNativeInputProxyDisconnectRetainsUnknownWrites(t *testing.T) {
	for _, method := range []string{"thread/goal/set", "thread/read"} {
		t.Run(method, func(t *testing.T) {
			p, conn, received, _ := inputProxyFixture(t)
			if err := conn.WriteJSON(map[string]any{"id": "one", "method": method}); err != nil {
				t.Fatal(err)
			}
			raw := inputReceive(t, received)
			var parsed map[string]any
			if json.Unmarshal(raw, &parsed) != nil {
				t.Fatal("invalid forward")
			}
			conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := p.Fence(ctx)
			if method == "thread/read" {
				if err != nil {
					t.Fatal("abandoned read created mutation uncertainty", err)
				}
			} else if !errors.Is(err, ErrRetained) {
				t.Fatal("lost write was called drained", err)
			}
		})
	}
}
func TestNativeInputProxyRequiresSameUIDTransport(t *testing.T) {
	p := newNativeInputProxy("/not-used")
	out := httptest.NewRecorder()
	p.ServeHTTP(out, httptest.NewRequest("GET", "/", nil))
	if out.Code != 403 || len(p.clients) != 0 {
		t.Fatal("unverified peer admitted", out.Code)
	}
}

func TestSupervisorInputFenceMustPersistAndDrainBeforeFreeze(t *testing.T) {
	for _, kind := range []string{"positive", "unknown-write", "persistence-loss"} {
		t.Run(kind, func(t *testing.T) {
			s, domain, in, _ := supervisorFixture(t)
			s.input = newNativeInputProxy("/unused")
			s.state.InputProxy = true
			if _, err := s.operation("freeze", request{Binding: in.Binding}); !errors.Is(err, ErrRetained) || domain.freezes != 0 {
				t.Fatal("freeze bypassed input fence", err)
			}
			if kind == "unknown-write" {
				s.input.uncertain = true
			}
			save := s.save
			if kind == "persistence-loss" {
				s.save = func(State) error { return errors.New("injected write failure") }
			}
			state, err := s.operation("fence-input", request{Binding: in.Binding})
			if kind != "positive" {
				if !errors.Is(err, ErrRetained) || domain.freezes != 0 {
					t.Fatal("uncertain input became a checkpoint boundary", state, err)
				}
				if s.state.InputDrained {
					t.Fatal("unknown/write loss marked drained")
				}
				if kind == "persistence-loss" {
					s.save = save
				}
				return
			}
			if err != nil || !state.InputFenced || !state.InputDrained || state.Binding == nil || *state.Binding != in.Binding {
				t.Fatal("missing durable input boundary", state, err)
			}
			other := in.Binding
			other.Fence++
			if _, err = s.operation("fence-input", request{Binding: other}); !errors.Is(err, ErrRetained) {
				t.Fatal("input fence rebound", err)
			}
			if _, err = s.operation("freeze", request{Binding: in.Binding}); err != nil || domain.freezes != 1 {
				t.Fatal("qualified freeze failed", err)
			}
		})
	}
}

func TestNativeInputFrameRefusesAmbiguousRequestAndAcknowledgement(t *testing.T) {
	for _, raw := range []string{
		`{"id":1,"id":2,"method":"thread/goal/set"}`,
		`{"id":1,"method":"thread/goal/set","metho\u0064":"thread/read"}`,
		`{"id":1}`, `{"id":1,"result":{},"error":{}}`,
		`{"id":{},"result":{}}`,
	} {
		if _, _, err := inputFrame([]byte(raw)); err == nil {
			t.Fatal("ambiguous frame admitted", raw)
		}
	}
	if _, _, err := inputFrame([]byte(`{"method":"thread/status/changed","params":{"status":"active"}}`)); err != nil {
		t.Fatal("native notification refused", err)
	}
}

func TestNativeInputProxyWaitsForApprovalResponseResolution(t *testing.T) {
	for _, resolved := range []bool{true, false} {
		t.Run(fmt.Sprint(resolved), func(t *testing.T) {
			p, conn, received, replies := inputProxyFixture(t)
			// The native request and client request ID namespaces are independent.
			replies <- []byte(`{"id":"review-one","method":"item/commandExecution/requestApproval","params":{}}`)
			if _, _, err := conn.ReadMessage(); err != nil {
				t.Fatal(err)
			}
			if err := conn.WriteJSON(map[string]any{"id": "review-one", "result": map[string]any{"decision": "accept"}}); err != nil {
				t.Fatal(err)
			}
			inputReceive(t, received)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- p.Fence(ctx) }()
			waitInputFenced(t, p)
			select {
			case err := <-done:
				t.Fatalf("approval submission treated as acknowledged: %v", err)
			default:
			}
			if resolved {
				replies <- []byte(`{"method":"serverRequest/resolved","params":{"requestId":"review-one"}}`)
			} else {
				conn.Close()
			}
			select {
			case err := <-done:
				if resolved && err != nil {
					t.Fatal(err)
				}
				if !resolved && !errors.Is(err, ErrRetained) {
					t.Fatal("lost approval response called drained", err)
				}
			case <-ctx.Done():
				t.Fatal("review resolution did not finish fence")
			}
		})
	}
}
