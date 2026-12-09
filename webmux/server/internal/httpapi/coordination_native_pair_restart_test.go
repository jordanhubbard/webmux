package httpapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

func captureNativePairHandoff(next http.Handler, directory, secret string) http.Handler {
	var saved sync.Once
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == coordinationMessagesPath && r.Method == http.MethodPost &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret)) == 1 {
			data, err := io.ReadAll(io.LimitReader(r.Body, coordinationMessageExchangeLimit+1))
			_ = r.Body.Close()
			if err != nil || len(data) > coordinationMessageExchangeLimit {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(data))
			var input coordinationMessageExchange
			if json.Unmarshal(data, &input) == nil && input.Operation == "admit" && input.Envelope.Kind == "handoff" {
				saved.Do(func() {
					_ = os.WriteFile(filepath.Join(directory, "handoff-wire.json"), data, 0600)
				})
			}
		}
		next.ServeHTTP(w, r)
	})
}

func nativePairCompletedReceipt(t *testing.T, handler http.Handler, directory, secret string) plane.RemoteReceipt {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, "handoff-wire.json"))
	if err != nil {
		t.Fatal(err)
	}
	var input coordinationMessageExchange
	if err := json.Unmarshal(data, &input); err != nil {
		t.Fatal(err)
	}
	input.Operation = "status"
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+coordinationMessagesPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = nodeScopeHeaders(serverPeer{Identity: nodeIdentity{NodeID: input.Envelope.To.Node, Owner: input.Envelope.To.Owner}}, secret)
	req.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var receipt plane.RemoteReceipt
	if response.StatusCode != http.StatusOK || json.NewDecoder(response.Body).Decode(&receipt) != nil ||
		!receipt.Valid(input.Envelope) || receipt.State != "completed" {
		t.Fatalf("completed handoff receipt unavailable after authenticated read (HTTP %d, state %q)", response.StatusCode, receipt.State)
	}
	return receipt
}

func verifyNativePairHandoffRestart(t *testing.T, s *Server, directory, secret string) {
	t.Helper()
	receipt := nativePairCompletedReceipt(t, s.Handler(), directory, secret)
	nativePairWrite(t, filepath.Join(directory, "handoff-before-restart.json"), receipt)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestCoordinationNativePairRestartReadback$", "-test.v")
	child.Env = append(os.Environ(),
		"WEBMUX_PAIR_READBACK_STORE="+s.store.Home,
		"WEBMUX_PAIR_READBACK_DEFAULTS="+t.TempDir())
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("native handoff readback process failed: %v\n%s", err, output)
	}
}

func TestCoordinationNativePairRestartReadback(t *testing.T) {
	home, defaults := os.Getenv("WEBMUX_PAIR_READBACK_STORE"), os.Getenv("WEBMUX_PAIR_READBACK_DEFAULTS")
	if home == "" && defaults == "" {
		t.Skip("child process for explicit native handoff qualification")
	}
	directory := os.Getenv("WEBMUX_NATIVE_PAIR_DIR")
	if !filepath.IsAbs(home) || !filepath.IsAbs(defaults) || !filepath.IsAbs(directory) || os.Getenv("WEBMUX_NATIVE_PAIR_ROLE") != "verifier" {
		t.Fatal("expected private native pair paths and verifier role")
	}
	store, err := storage.Open(home, defaults)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(store, Options{Name: "native-pair-readback"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	data, err := os.ReadFile(filepath.Join(directory, "handoff-before-restart.json"))
	if err != nil {
		t.Fatal(err)
	}
	var previous plane.RemoteReceipt
	if err := json.Unmarshal(data, &previous); err != nil {
		t.Fatal(err)
	}
	got := nativePairCompletedReceipt(t, s.Handler(), directory, nodeNetworkSecret(t, directory))
	if !reflect.DeepEqual(got, previous) {
		t.Fatal("receiver restart changed the original handoff receipt")
	}
	nativePairWrite(t, filepath.Join(directory, "handoff-after-restart.json"), got)
}
