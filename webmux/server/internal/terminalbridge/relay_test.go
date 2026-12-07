//go:build darwin || linux

package terminalbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const testThread = "11111111-2222-4333-a444-555555555555"

func browserInput() Request {
	return Request{ID: "browser-intent-1", Thread: testThread, URL: "https://login.example/authorize?state=private-state"}
}

func TestOneBrowserIntentReconcilesWithoutAnotherQueue(t *testing.T) {
	var writes atomic.Int32
	var revoked atomic.Bool
	source, err := NewSource(func(_ context.Context, r Request, execute bool) error {
		if revoked.Load() || r.Thread != testThread {
			return ErrUnavailable
		}
		if execute {
			writes.Add(1)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	input := browserInput()
	first, err := Open(context.Background(), source.File(), input)
	if err != nil || first.Outcome != "queued" || first.Replayed || writes.Load() != 1 {
		t.Fatal(first, err, writes.Load())
	}
	second, err := Open(context.Background(), source.File(), input)
	if err != nil || second.Outcome != "queued" || !second.Replayed || writes.Load() != 1 {
		t.Fatal("replay queued another browser", second, err)
	}
	changed := input
	changed.URL = "https://another.example/"
	if _, err = Open(context.Background(), source.File(), changed); err == nil || writes.Load() != 1 {
		t.Fatal("changed intent accepted", err)
	}
	revoked.Store(true)
	if _, err = Open(context.Background(), source.File(), input); err == nil || writes.Load() != 1 {
		t.Fatal("revoked cached receipt disclosed", err)
	}
}
func TestAmbiguousPublicationIsNeverRetried(t *testing.T) {
	var attempts atomic.Int32
	source, err := NewSource(func(_ context.Context, _ Request, execute bool) error {
		if execute {
			attempts.Add(1)
			return errors.New("publication barrier failed after visibility")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	for i := 0; i < 2; i++ {
		receipt, e := Open(context.Background(), source.File(), browserInput())
		if e != nil || receipt.Outcome != "uncertain" || receipt.Replayed != (i == 1) {
			t.Fatal(receipt, e)
		}
	}
	if attempts.Load() != 1 {
		t.Fatal("uncertain browser queue replayed", attempts.Load())
	}
}
func TestPortReuseReceivesNoBrowserURLOrCredential(t *testing.T) {
	source, err := NewSource(func(context.Context, Request, bool) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	endpoint := strings.TrimSuffix(strings.TrimPrefix(source.access.Endpoint, "https://"), "/browser-open")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(root, "old-access.json")
	raw, err := os.ReadFile(source.File())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(copied, raw, 0600); err != nil {
		t.Fatal(err)
	}
	source.Close()
	listener, err := net.Listen("tcp4", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	var received atomic.Int32
	replacement := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Add(1) }))
	replacement.Listener.Close()
	replacement.Listener = listener
	replacement.Config.ErrorLog = log.New(io.Discard, "", 0)
	replacement.StartTLS()
	defer replacement.Close()
	if _, err = Open(context.Background(), copied, browserInput()); err == nil {
		t.Fatal("reused port's different key trusted")
	}
	if received.Load() != 0 {
		t.Fatal("different TLS key received a browser request")
	}
	if _, err = os.Stat(source.File()); !os.IsNotExist(err) {
		t.Fatal("revoked credential remains", err)
	}
}
func TestBrowserAccessAndPayloadRefuseAmbiguity(t *testing.T) {
	source, err := NewSource(func(context.Context, Request, bool) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err = os.Chmod(source.File(), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(context.Background(), source.File(), browserInput()); err == nil {
		t.Fatal("public browser credential accepted")
	}
	if err = os.Chmod(source.File(), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(source.File())
	if err != nil {
		t.Fatal(err)
	}
	var a access
	if json.Unmarshal(raw, &a) != nil {
		t.Fatal("fixture access")
	}
	a.Endpoint = strings.Replace(a.Endpoint, "127.0.0.1", "example.invalid", 1)
	data, _ := json.Marshal(a)
	if err = os.WriteFile(source.File(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(context.Background(), source.File(), browserInput()); err == nil {
		t.Fatal("nonloopback endpoint accepted")
	}
	for _, raw := range []string{`{"request_id":"request-1","thread_id":"` + testThread + `","url":"https://ok/","url":"https://different/"}`, `{"request_id":"request-1","thread_id":"` + testThread + `","URL":"https://ok/"}`, `{"request_id":"request-1","thread_id":"` + testThread + `","url":"https://ok/"} {}`, `{"request_id":"request-1","thread_id":"` + testThread + `","url":null}`} {
		var request Request
		if decodeStrings([]byte(raw), &request, "request_id", "thread_id", "url") == nil {
			t.Fatal("ambiguous request accepted")
		}
	}
}
func TestLaunchPreservesOwnerRestrictionsAndAddsOnlyPrivateContext(t *testing.T) {
	source, err := NewSource(func(context.Context, Request, bool) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	args := []string{"--model", "owner-model", "--sandbox", "read-only", "--ask-for-approval", "never", "owner prompt"}
	original := append([]string(nil), args...)
	prefix := LaunchPrefix("codex-cli 0.174.0", "/private/helper", source.File(), args)
	if len(prefix) != 8 || !reflect.DeepEqual(args, original) {
		t.Fatal("owner options changed", prefix)
	}
	if !strings.Contains(strings.Join(prefix, " "), FileEnv) || strings.Contains(strings.Join(prefix, " "), source.access.Token) || strings.Contains(strings.Join(prefix, " "), source.access.Certificate) {
		t.Fatal("capability escaped private file")
	}
	for _, args := range [][]string{{"--profile", "owner"}, {"-powner"}, {"--remote=unix:///owner"}, {"-c", "mcp_servers.owner.enabled=false"}, {"-cmcp_servers.owner.enabled=false"}, {"--config=features.owner=false"}, {"--disable", "owner"}} {
		if got := LaunchPrefix("codex-cli 0.174.0", "/private/helper", source.File(), args); len(got) != 0 {
			t.Fatal("restricted owner intent expanded", args)
		}
	}
	if got := LaunchPrefix("codex-cli future", "/private/helper", source.File(), nil); len(got) != 0 {
		t.Fatal("unknown runtime expanded")
	}
}
