package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/jordanhubbard/webmux/server/internal/workerbinding"
)

func TestPiWorkerSourceRequiresFreshNativeObservation(t *testing.T) {
	hostFixture(t)
	cwd := t.TempDir()
	id := "a2530ae1-5803-4d2b-83f3-bdbfa19e022b"
	file := filepath.Join(cwd, "session.jsonl")
	header, _ := json.Marshal(map[string]any{"type": "session", "version": 3, "id": id, "cwd": cwd})
	if err := os.WriteFile(file, append(header, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	status := PiStatus{Session: id, File: file, Directory: cwd, Generation: id, Run: id, Phase: "active"}
	var mu sync.Mutex
	available := true
	observer := &piObserver{read: func(int) (PiStatus, error) {
		mu.Lock()
		defer mu.Unlock()
		if !available {
			return PiStatus{}, errors.New("native observer disconnected")
		}
		return status, nil
	}}
	source, err := prepareCLIWorkSource(Event{CLI: "pi", Version: "0.84.2", NativeEvidence: "unavailable", Cwd: cwd})
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	source.setPiObserver(observer, os.Getpid())
	source.activate()
	snapshot, err := readCLIWorkSource(t.Context(), testHostSession, testHostKey, &source.info)
	if err != nil || snapshot.Pi == nil || snapshot.Pi.Phase != "active" || !VerifyWorkSourceSnapshot(snapshot, testHostKey) {
		t.Fatalf("fresh signed Pi observation unavailable: %+v %v", snapshot, err)
	}
	changed := snapshot
	copy := *snapshot.Pi
	copy.Phase = "idle"
	changed.Pi = &copy
	if VerifyWorkSourceSnapshot(changed, testHostKey) {
		t.Fatal("native run state escaped authenticated projection")
	}
	mu.Lock()
	available = false
	mu.Unlock()
	next, err := readCLIWorkSource(t.Context(), testHostSession, testHostKey, &source.info)
	if err != nil || next.Pi != nil || next.NativeEvidence != "unavailable" {
		t.Fatal("disconnected observer retained cached Pi authority", next, err)
	}
}

func sourceEvent(t *testing.T) Event {
	t.Helper()
	return Event{Kind: "cli", Instance: "one-shared-shell", CLI: "codex", Version: "codex-cli 0.171.0", SessionID: testHostSession, NativeEvidence: "native-selection", Cwd: t.TempDir(), Argv: []string{"codex", "a-private-prompt-that-must-not-be-exported"}}
}
func TestLiveWorkerSourceIsIndependentOfCaptureAndHasUniqueInvocations(t *testing.T) {
	hostFixture(t)
	paused := false
	if r := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "policy", Recording: &paused}); r.Error != "" {
		t.Fatal(r.Error)
	}
	event := sourceEvent(t)
	first, err := prepareCLIWorkSource(event)
	if err != nil {
		t.Fatal(err)
	}
	defer first.close()
	if _, err = readCLIWorkSource(context.Background(), testHostSession, testHostKey, &first.info); err == nil {
		t.Fatal("unstarted child appeared live")
	}
	first.activate()
	r := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "work-source", WorkerInstance: first.info.Instance})
	if r.Error != "" || r.WorkSource == nil || r.WorkSource.Instance != first.info.Instance || r.WorkSource.NativeSession != testHostSession {
		t.Fatal(r)
	}
	second, err := prepareCLIWorkSource(event)
	if err != nil {
		t.Fatal(err)
	}
	defer second.close()
	second.activate()
	if first.info.Instance == second.info.Instance {
		t.Fatal("two CLI invocations reused shell identity")
	}
	// Multiple live CLI invocations in one terminal retain distinct selectors.
	if _, err = readCLIWorkSource(context.Background(), testHostSession, testHostKey, &first.info); err != nil {
		t.Fatal(err)
	}
	first.close()
	current := hostSnapshot(t)
	if current.Recording || current.CLI != nil || len(current.WorkSources) != 1 || current.WorkSources[second.info.Instance] != second.info {
		t.Fatal("source observation changed capture or removed another invocation", current)
	}
	r = HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: testHostKey, Operation: "work-source", WorkerInstance: first.info.Instance})
	if r.Error == "" || r.WorkSource != nil {
		t.Fatal("closed invocation answered from cached state", r)
	}
	bad := HostRPC(context.Background(), RPCRequest{Protocol: 1, SessionID: testHostSession, Key: strings.Repeat("a", 32), Operation: "work-source", WorkerInstance: second.info.Instance})
	if bad.Error == "" || bad.WorkSource != nil {
		t.Fatal("another credential read a live source")
	}
	raw, _ := json.Marshal(r)
	if strings.Contains(string(raw), testHostKey) || strings.Contains(string(raw), "private-prompt") {
		t.Fatal("source exported credentials or prompt")
	}
}

func TestWorkerSourceChallengesDoNotSendTheCredentialOrFollowRedirects(t *testing.T) {
	seen := false
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = true
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), testHostKey) || r.Header.Get("Authorization") != "" {
			t.Error("credential crossed an unverified port")
		}
		var q workSourceChallenge
		if json.Unmarshal(body, &q) != nil || !sourceOpaque(q.Nonce) || q.MAC == "" {
			t.Error("missing authenticated nonce")
		}
		_, _ = io.WriteString(w, `{"instance":"`+q.Instance+`","nonce":"`+q.Nonce+`","mac":"forged"}`)
	}))
	defer endpoint.Close()
	info := WorkSourceInfo{Endpoint: endpoint.URL + "/work-source", Instance: strings.Repeat("a", 32)}
	if _, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &info); err == nil || !seen {
		t.Fatal("unverified endpoint supplied worker evidence", err)
	}
	destinationSeen := false
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { destinationSeen = true }))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, 302) }))
	defer redirect.Close()
	info.Endpoint = redirect.URL + "/work-source"
	if _, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &info); err == nil || destinationSeen {
		t.Fatal("worker source followed redirect", err)
	}
	for _, endpoint := range []string{"https://127.0.0.1:1/work-source", "http://example.test:1/work-source", "http://user@127.0.0.1:1/work-source", "http://127.0.0.1:1/other", "http://127.0.0.1:1/work-source?key=x"} {
		info.Endpoint = endpoint
		if _, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &info); err == nil {
			t.Fatal("invalid endpoint accepted", endpoint)
		}
	}
}

func TestWorkerSourceRequestAndResponseStayBoundToInvocation(t *testing.T) {
	hostFixture(t)
	event := sourceEvent(t)
	source, err := prepareCLIWorkSource(event)
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	source.activate()
	if _, err = readCLIWorkSource(context.Background(), testHostSession, strings.Repeat("a", 32), &source.info); err == nil {
		t.Fatal("wrong source credential accepted")
	}
	wrong := source.info
	wrong.Instance = strings.Repeat("f", 32)
	if _, err = readCLIWorkSource(context.Background(), testHostSession, testHostKey, &wrong); err == nil {
		t.Fatal("another invocation reused endpoint")
	}
	first, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info)
	if err != nil {
		t.Fatal(err)
	}
	second, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info)
	if err != nil || first.Nonce == second.Nonce {
		t.Fatal("response nonce was reused", err)
	}
	raw, _ := json.Marshal(second)
	if strings.Contains(string(raw), testHostKey) || strings.Contains(string(raw), "private-prompt") {
		t.Fatal("source exported private invocation data")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = readCLIWorkSource(ctx, testHostSession, testHostKey, &source.info); err == nil {
		t.Fatal("cancelled source read became authority")
	}
	source.close()
	source.activate()
	if _, err = readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info); err == nil {
		t.Fatal("closed endpoint was revived")
	}
}

func TestWorkerSourceConcurrentUpdatesKeepSnapshotsCoherent(t *testing.T) {
	hostFixture(t)
	event := sourceEvent(t)
	source, err := prepareCLIWorkSource(event)
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	source.activate()
	var group sync.WaitGroup
	group.Add(1)
	go func() {
		defer group.Done()
		for range 30 {
			source.update(event)
		}
	}()
	for range 10 {
		if _, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info); err != nil {
			t.Fatal(err)
		}
	}
	group.Wait()
	// Plain directory strings cannot escape the source contract.
	invalid := event
	invalid.Cwd = filepath.Base(event.Cwd)
	source.update(invalid)
	if _, err = readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info); err == nil {
		t.Fatal("relative source directory accepted")
	}
}

func TestWorkerBindingPublicKeyIsAuthenticatedAndCredentialEndsWithInvocation(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native binding credential is not qualified on this platform")
	}
	hostFixture(t)
	event := sourceEvent(t)
	event.Version = "codex-cli 0.174.0"
	source, err := prepareCLIWorkSource(event)
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	source.activate()
	snapshot, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info)
	if err != nil || snapshot.MCPPublicKey == "" || !VerifyWorkSourceSnapshot(snapshot, testHostKey) {
		t.Fatal("missing authenticated public key", err)
	}
	changed := snapshot
	changed.MCPPublicKey = strings.Repeat("0", 64)
	if VerifyWorkSourceSnapshot(changed, testHostKey) {
		t.Fatal("binding public key could be substituted")
	}
	changed = snapshot
	changed.MCPServer = workerbinding.SharedServer
	if VerifyWorkSourceSnapshot(changed, testHostKey) {
		t.Fatal("binding server could be substituted")
	}
	source.setBindingServer(workerbinding.SharedServer)
	shared, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info)
	if err != nil || shared.MCPServer != workerbinding.SharedServer || !VerifyWorkSourceSnapshot(shared, testHostKey) {
		t.Fatal("shared server not authenticated", err)
	}
	path := source.bindingFile
	source.close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("exited invocation retained its signing credential", err)
	}
}

func TestExplicitMCPRestrictionDoesNotPublishAnUnavailableBinding(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("binding credentials unqualified")
	}
	hostFixture(t)
	event := sourceEvent(t)
	event.Version = "codex-cli 0.174.0"
	source, err := prepareCLIWorkSource(event)
	if err != nil {
		t.Fatal(err)
	}
	defer source.close()
	file := source.bindingFile
	source.setBindingServer(workerbinding.SharedServer)
	source.disableBinding()
	source.activate()
	frame, err := readCLIWorkSource(context.Background(), testHostSession, testHostKey, &source.info)
	if err != nil || frame.MCPPublicKey != "" || frame.MCPServer != "" || source.bindingFile != "" {
		t.Fatal("disabled registration kept a public key", err)
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("disabled MCP credential survived", err)
	}
}
