package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestHTTPShutdownClosesIncompleteHeadersAndDrainsActiveRequest(t *testing.T) {
	for _, scheme := range []string{"http", "https"} {
		t.Run(scheme, func(t *testing.T) {
			entered := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			finish := func() { once.Do(func() { close(release) }) }
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(entered)
				<-release
				_, _ = io.WriteString(w, "drained")
			}))
			pending := pendingHTTPConnections{connections: make(map[net.Conn]struct{})}
			connected := make(chan struct{}, 2)
			server.Config.ConnState = func(conn net.Conn, state http.ConnState) {
				pending.observe(conn, state)
				if state == http.StateNew {
					connected <- struct{}{}
				}
			}
			server.Config.RegisterOnShutdown(pending.close)
			if scheme == "https" {
				server.StartTLS()
			} else {
				server.Start()
			}
			defer server.Close()
			defer finish()

			addr := server.Listener.Addr().String()
			dialer := &net.Dialer{Timeout: 3 * time.Second}
			var conn net.Conn
			var err error
			if scheme == "https" {
				config := server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
				conn, err = tls.DialWithDialer(dialer, "tcp", addr, config)
			} else {
				conn, err = dialer.Dial("tcp", addr)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if _, err := io.WriteString(conn, "GET /unfinished HTTP/1.1\r\nHost: "+addr+"\r\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-connected:
			case <-time.After(3 * time.Second):
				t.Fatal("incomplete connection was not accepted")
			}

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			response := make(chan error, 1)
			go func() {
				resp, err := server.Client().Do(request)
				if err == nil {
					defer resp.Body.Close()
					var body []byte
					body, err = io.ReadAll(resp.Body)
					if err == nil && (resp.StatusCode != http.StatusOK || string(body) != "drained") {
						err = errors.New("active request did not return its response")
					}
				}
				response <- err
			}()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("active request did not enter its handler")
			}

			shutdown := make(chan error, 1)
			go func() { shutdown <- server.Config.Shutdown(ctx) }()
			if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var data [1]byte
			if n, err := conn.Read(data[:]); n != 0 || err == nil {
				t.Fatalf("incomplete request returned data during shutdown: %d, %v", n, err)
			} else {
				var networkError net.Error
				if errors.As(err, &networkError) && networkError.Timeout() {
					t.Fatal("incomplete request connection stayed open")
				}
			}
			finish()
			if err := <-response; err != nil {
				t.Fatal(err)
			}
			if err := <-shutdown; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHTTPShutdownClosesConnectionAcceptedDuringShutdown(t *testing.T) {
	pending := pendingHTTPConnections{connections: make(map[net.Conn]struct{})}
	pending.close()
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if err := client.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	pending.observe(server, http.StateNew)
	if n, err := client.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("late connection read = %d, %v, want EOF", n, err)
	}
}
