package usbforward

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// A listener can reject a concurrent Close and unblock Accept before its first
// Close has finished releasing the underlying socket. Keep that socket owned
// throughout this schedule so an unrelated ephemeral-port reuse cannot explain it.
type pendingCloseListener struct {
	net.Listener
	closing, repeated, finished, release chan struct{}
	firstClose, repeatedClose            sync.Once
}

func (l *pendingCloseListener) Accept() (net.Conn, error) {
	<-l.closing
	return nil, net.ErrClosed
}
func (l *pendingCloseListener) Close() error {
	first := false
	l.firstClose.Do(func() { first = true; close(l.closing) })
	if !first {
		l.repeatedClose.Do(func() { close(l.repeated) })
		return net.ErrClosed
	}
	defer close(l.finished)
	<-l.release
	return l.Listener.Close()
}

type closeOrderedPipe struct{ listenerClosing <-chan struct{} }

func (p closeOrderedPipe) Read([]byte) (int, error) {
	// Schedule receive completion after the cancellation closer enters Close.
	<-p.listenerClosing
	return 0, io.EOF
}
func (closeOrderedPipe) Write(p []byte) (int, error) { return len(p), nil }
func (closeOrderedPipe) Close() error                { return nil }

func TestRelayReturnWaitsForCancellationListenerClose(t *testing.T) {
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	listener := &pendingCloseListener{Listener: socket, closing: make(chan struct{}), repeated: make(chan struct{}), finished: make(chan struct{}), release: make(chan struct{})}
	var releasing sync.Once
	release := func() { releasing.Do(func() { close(listener.release) }) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	returned := make(chan struct{})
	var runErr error
	go func() {
		runErr = newRelay(ctx, &wire{ReadWriteCloser: closeOrderedPipe{listener.closing}}, "").run(listener)
		close(returned)
	}()
	defer func() {
		release()
		select {
		case <-returned:
		case <-time.After(3 * time.Second):
			t.Error("relay did not finish after its listener Close completed")
		}
	}()
	cancel()
	select {
	case <-listener.repeated:
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not reach its concurrent listener Close")
	}
	probe, err := net.DialTimeout("tcp4", socket.Addr().String(), 100*time.Millisecond)
	if err != nil {
		t.Fatal("controlled owned socket was released before its held Close", err)
	}
	probe.Close()
	select {
	case <-returned:
		t.Fatal("relay returned before cancellation listener Close completed")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("relay failed to stop after listener release")
	}
	if runErr != nil {
		t.Fatal(runErr)
	}
	select {
	case <-listener.finished:
	default:
		t.Fatal("relay returned without joining the listener closer")
	}
}
