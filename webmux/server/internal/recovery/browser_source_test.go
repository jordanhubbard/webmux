package recovery

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/terminalbridge"
)

const browserNativeA = "11111111-2222-4333-a444-555555555555"
const browserNativeB = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

func browserSourceFixture(t *testing.T, session, key, thread string) *cliBrowserSource {
	t.Helper()
	t.Setenv("WEBMUX_RECOVERY_SESSION", session)
	t.Setenv("WEBMUX_RECOVERY_KEY", key)
	t.Setenv("WEBMUX_BROWSER_CONTROL", "1")
	if err := InitializeHostState(session, key, false); err != nil {
		t.Fatal(err)
	}
	if _, err := updateHostState(session, key, false, func(state *HostState) error { state.BrowserControl = true; return nil }); err != nil {
		t.Fatal(err)
	}
	source, prefix := prepareCLIBrowserSource(Event{CLI: "codex", Version: "codex-cli " + terminalbridge.CodexVersion, SessionID: thread, NativeEvidence: "launch-selector"}, "/private/webmux", nil)
	if source == nil {
		if os.PathSeparator == '\\' {
			t.Skip("native browser context is not qualified on Windows")
		}
		t.Fatal("baseline browser source unavailable")
	}
	if len(prefix) == 0 {
		t.Fatal("baseline helper omitted")
	}
	t.Cleanup(source.close)
	return source
}
func TestBrowserSourceRequiresPrivateSelectionAndCorrectPane(t *testing.T) {
	hostFixture(t)
	sidA, sidB := "10000000-0000-4000-8000-000000000001", "10000000-0000-4000-8000-000000000002"
	keyA, keyB := strings.Repeat("a", 32), strings.Repeat("b", 32)
	a := browserSourceFixture(t, sidA, keyA, browserNativeA)
	b := browserSourceFixture(t, sidB, keyB, browserNativeB)
	a.activate()
	b.activate()
	request := terminalbridge.Request{ID: "oauth-first", Thread: browserNativeA, URL: "https://login.example/authorize?state=private-source-state"}
	if _, err := terminalbridge.Open(context.Background(), a.relay.File(), request); err == nil {
		t.Fatal("launch selector granted browser routing")
	}
	a.update(Event{CLI: "codex", Version: "codex-cli " + terminalbridge.CodexVersion, SessionID: browserNativeA, NativeEvidence: "native-selection"})
	b.update(Event{CLI: "codex", Version: "codex-cli " + terminalbridge.CodexVersion, SessionID: browserNativeB, NativeEvidence: "native-selection"})
	if _, err := terminalbridge.Open(context.Background(), b.relay.File(), request); err == nil {
		t.Fatal("foreign conversation reached a different pane")
	}
	receipt, err := terminalbridge.Open(context.Background(), a.relay.File(), request)
	if err != nil || receipt.Outcome != "queued" {
		t.Fatal(receipt, err)
	}
	stateA, err := updateHostState(sidA, keyA, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	stateB, err := updateHostState(sidB, keyB, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if stateA.Recording || stateA.BrowserRequest == nil || stateB.BrowserRequest != nil {
		t.Fatal("recording or foreign pane changed")
	}
	opened, err := OpenBrowserRequest(sidA, keyA, *stateA.BrowserRequest, time.Now())
	if err != nil || opened != request.URL {
		t.Fatal("wrong sealed browser route", err)
	}
	data, _ := json.Marshal(stateA)
	grant, _ := os.ReadFile(a.relay.File())
	if strings.Contains(string(data), request.URL) || strings.Contains(string(grant), keyA) || strings.Contains(string(grant), keyB) {
		t.Fatal("URL or recovery key escaped its private boundary")
	}
	a.update(Event{CLI: "codex", Version: "codex-cli " + terminalbridge.CodexVersion, SessionID: browserNativeB, NativeEvidence: "native-selection"})
	if _, err = terminalbridge.Open(context.Background(), a.relay.File(), request); err == nil {
		t.Fatal("cached receipt survived a native conversation switch")
	}
	a.update(Event{CLI: "codex", Version: "codex-cli " + terminalbridge.CodexVersion, SessionID: browserNativeA, NativeEvidence: "native-selection"})
	if _, err = updateHostState(sidA, keyA, false, func(state *HostState) error { state.BrowserControl = false; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = terminalbridge.Open(context.Background(), a.relay.File(), request); err == nil {
		t.Fatal("revoked browser control accepted a replay")
	}
	path := a.relay.File()
	a.close()
	a.activate()
	if _, err = terminalbridge.Open(context.Background(), path, request); err == nil {
		t.Fatal("closed source reactivated")
	}
}
