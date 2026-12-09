//go:build linux

package httpapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/storage"
)

type handoffCrashEndpoint struct {
	URL                    string
	Certificate, Key, Peer []byte
}

func TestHandoffCrashServerChild(t *testing.T) {
	if os.Getenv("WEBMUX_HANDOFF_CRASH_CHILD") != "1" || os.Getenv("WEBMUX_MANAGED_NATIVE_PROBE") != "owner-fixture" {
		t.Skip("private two-host abrupt-receiver fixture")
	}
	home, dir := os.Getenv("WEBMUX_MANAGED_CRASH_HOME"), twoHostDirectory(t)
	if !filepath.IsAbs(home) {
		t.Fatal("private fixture home required")
	}
	var endpoint handoffCrashEndpoint
	twoHostRead(t, context.Background(), "crash-endpoint.json", &endpoint)
	cert, err := x509.ParseCertificate(endpoint.Peer)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.ParsePKCS8PrivateKey(endpoint.Key)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	store, err := storage.Open(home, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(store, Options{Name: "fixture", PeerRoots: roots})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var injected atomic.Bool
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != coordinationMigrationPath || injected.Load() {
			s.Handler().ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, r)
		var view migrationPeerView
		if rec.Code == 200 && json.Unmarshal(rec.Body.Bytes(), &view) == nil && view.State == "prepared" && injected.CompareAndSwap(false, true) {
			twoHostWrite(t, "crash-injected.json", map[string]bool{"injected": true})
			// No Close, cleanup, native stop or successful response can run.
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			return
		}
		for k, vs := range rec.Header() {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(rec.Code)
		io.Copy(w, rec.Body)
	}))
	server.Listener.Close()
	target, err := url.Parse(endpoint.URL)
	if err != nil {
		t.Fatal(err)
	}
	server.Listener, err = net.Listen("tcp", target.Host)
	if err != nil {
		t.Fatal(err)
	}
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{endpoint.Certificate}, PrivateKey: key}}}
	server.StartTLS()
	defer server.Close()
	twoHostWrite(t, "crash-server-ready.json", map[string]bool{"ready": true})
	<-time.After(90 * time.Second)
	t.Fatal("receiver controller never killed", dir)
}

// Replace the exclusive controller process, keeping its pinned endpoint and TLS
// identity. There is no HTTP reverse proxy: node proofs bind to the actual TLS
// channel, and cannot be forwarded through a second TLS connection.
func twoHostCrashReceiver(t *testing.T, ctx context.Context, s *Server, original *httptest.Server, peer twoHostDescriptor, install func(*Server)) func() {
	t.Helper()
	key, err := x509.MarshalPKCS8PrivateKey(original.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	twoHostWrite(t, "crash-endpoint.json", handoffCrashEndpoint{URL: original.URL, Certificate: original.Certificate().Raw, Key: key, Peer: peer.Certificate})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	original.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.OpenFile(filepath.Join(twoHostDirectory(t), "crash-receiver.log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	cmd := exec.Command(executable, "-test.run=^TestHandoffCrashServerChild$", "-test.v", "-test.timeout=100s")
	cmd.Env = append(os.Environ(), "WEBMUX_HANDOFF_CRASH_CHILD=1", "WEBMUX_MANAGED_CRASH_HOME="+s.store.Home)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			cmd.Process.Kill()
			<-done
		}
	})
	var ready map[string]bool
	twoHostRead(t, ctx, "crash-server-ready.json", &ready)
	return func() {
		t.Helper()
		select {
		case err := <-done:
			stopped = true
			var injected map[string]bool
			twoHostRead(t, ctx, "crash-injected.json", &injected)
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL || !injected["injected"] {
				t.Fatal("receiver did not hit abrupt prepared crash", err)
			}
		case <-ctx.Done():
			t.Fatal("receiver crash deadline", ctx.Err())
		}
		fresh, err := New(s.store, Options{Name: "fixture", PeerRoots: s.peerRoots})
		if err != nil {
			t.Fatal(err)
		}
		install(fresh)
		target, err := url.Parse(original.URL)
		if err != nil {
			t.Fatal(err)
		}
		restarted := httptest.NewUnstartedServer(original.Config.Handler)
		restarted.Listener.Close()
		restarted.Listener, err = net.Listen("tcp", target.Host)
		if err != nil {
			t.Fatal(err)
		}
		restarted.TLS = original.TLS.Clone()
		restarted.StartTLS()
		t.Cleanup(restarted.Close)
		t.Log("SIGKILL terminated receiver after durable preparation without Close; retained controller reopened at original pinned TLS endpoint")
	}
}
