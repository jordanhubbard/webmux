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

func TestHTTPShutdownStopsAllListenersBeforeDraining(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer first.Close()
	defer finish()
	second := httptest.NewTLSServer(http.NotFoundHandler())
	defer second.Close()

	firstClosing := make(chan struct{})
	secondClosing := make(chan struct{})
	first.Config.RegisterOnShutdown(func() { close(firstClosing) })
	second.Config.RegisterOnShutdown(func() { close(secondClosing) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// StartTLS opens the socket before its Serve goroutine registers it.
	// Confirm HTTPS is serving before waiting for its shutdown callback.
	tlsRequest, err := http.NewRequestWithContext(ctx, http.MethodGet, second.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	tlsResponse, err := second.Client().Do(tlsRequest)
	if err != nil {
		t.Fatal(err)
	}
	_ = tlsResponse.Body.Close()
	second.Client().CloseIdleConnections()
	if tlsResponse.StatusCode != http.StatusNotFound {
		t.Fatalf("unexpected HTTPS readiness response: %d", tlsResponse.StatusCode)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, first.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response := make(chan error, 1)
	go func() {
		resp, err := first.Client().Do(req)
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				err = errors.New("active request did not complete")
			}
		}
		response <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("request did not enter the first listener")
	}
	shutdown := make(chan error, 1)
	go func() { shutdown <- shutdownHTTPServers(ctx, []*http.Server{first.Config, second.Config}) }()
	select {
	case <-firstClosing:
	case <-ctx.Done():
		t.Fatal("shutdown did not reach the first listener")
	}
	select {
	case <-secondClosing:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTPS kept accepting while HTTP was draining")
	}

	address := second.Listener.Addr().String()
	dialer := net.Dialer{Timeout: time.Second}
	if conn, err := dialer.DialContext(ctx, "tcp", address); err == nil {
		conn.Close()
		t.Fatal("HTTPS accepted a new connection during shutdown")
	}
	finish()
	if err := <-response; err != nil {
		t.Fatal(err)
	}
	if err := <-shutdown; err != nil {
		t.Fatal(err)
	}
}

func TestHTTPShutdownClosesStalledRequestAtDeadline(t *testing.T) {
	entered := make(chan struct{})
	drained := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		_, _ = io.Copy(io.Discard, r.Body)
		close(drained)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 5\r\n\r\na"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("request did not enter its handler")
	}
	shutdownCtx, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if err := shutdownHTTPServers(shutdownCtx, []*http.Server{server.Config}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}
	select {
	case <-drained:
	case <-ctx.Done():
		t.Fatal("stalled body remained blocked after shutdown")
	}
}
