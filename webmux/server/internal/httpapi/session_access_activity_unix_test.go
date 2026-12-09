//go:build unix

package httpapi

import (
	"context"
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func activityFixture(t *testing.T) *nativeCodexHTTPFixture {
	t.Helper()
	f := newNativeCodexHTTPFixture(t)
	f.profile.AllowMessages = true
	if err := f.s.store.WriteConfig("codex-runtime.yaml", f.profile); err != nil {
		t.Fatal(err)
	}
	f.activityLoaded.Store([]string{"public-one", "native-private", "native-legacy", "native-ephemeral"})
	return f
}
func readActivity(t *testing.T, f *nativeCodexHTTPFixture, cursor string) commonActivityPage {
	t.Helper()
	path := "/session-access/v1/runtimes/codex/activity"
	if cursor != "" {
		path += "?cursor=" + cursor
	}
	r := request(f.handler, "GET", path, "", f.key)
	requireStatus(t, r, 200)
	var p commonActivityPage
	if json.Unmarshal(r.Body.Bytes(), &p) != nil || !validActivityPage(p) {
		t.Fatal("invalid activity projection", r.Body.String())
	}
	return p
}
func TestAuthorizedActivityLoadedAndGoalSnapshotExcludesPrivateContexts(t *testing.T) {
	f := activityFixture(t)
	f.activityFlags.Store([]string{"waitingOnUserInput"})
	p := readActivity(t, f, "")
	if len(p.Sessions) != 1 || p.Sessions[0].ID != "public-one" || p.Sessions[0].NativeStatus != "active" || !p.Sessions[0].GoalKnown || p.Sessions[0].Goal.Status != "active" || len(p.Sessions[0].Flags) != 1 || !p.Reset {
		t.Fatal("lost native observation/privacy", p)
	}
	for _, m := range f.methods() {
		switch m {
		case "initialize", "initialized", "thread/loaded/list", "thread/read", "thread/goal/get":
		default:
			t.Fatal("activity mutated native or scanned history", m)
		}
	}
}
func TestAuthorizedActivityBlockedGoalPublishesWithoutManualStatusQuery(t *testing.T) {
	f := activityFixture(t)
	p := readActivity(t, f, "")
	sampled := make(chan struct{}, 1)
	var calls atomic.Int64
	f.taskHook.Store(func() {
		if calls.Add(1) == 1 {
			sampled <- struct{}{}
		}
	})
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity?cursor="+p.Cursor, "", f.key)
	}()
	select {
	case <-sampled:
	case <-time.After(2 * time.Second):
		t.Fatal("subscription did not sample")
	}
	f.activityGoalStatus.Store("blocked")
	f.activityNotifications <- map[string]any{"method": "thread/goal/updated", "params": map[string]any{"threadId": "public-one", "goal": map[string]any{"status": "blocked"}}}
	select {
	case r := <-result:
		requireStatus(t, r, 200)
		var next commonActivityPage
		if json.Unmarshal(r.Body.Bytes(), &next) != nil || len(next.Sessions) != 1 || next.Sessions[0].Goal.Status != "blocked" {
			t.Fatal("block not observed", r.Body.String())
		}
		if len(next.Events) == 0 || next.Events[len(next.Events)-1].Type != "native.activity.changed" {
			t.Fatal("no change publication", next)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("native hint did not publish goal block")
	}
	// No separate /sessions/id status request was made after the subscription.
}
func TestAuthorizedActivityEmptyLoadedIsKnownAndInvalidCursorRejected(t *testing.T) {
	f := activityFixture(t)
	f.activityLoaded.Store([]string{})
	p := readActivity(t, f, "")
	if len(p.Sessions) != 0 || p.Coverage.State != "complete" {
		t.Fatal("empty loaded state became unknown", p)
	}
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity?cursor=invalid", "", f.key), 400)
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity", "", ""), 401)
}

func TestAuthorizedActivityUnknownLoadedStateIsPartial(t *testing.T) {
	f := activityFixture(t)
	f.statusType.Store("unknown")
	p := readActivity(t, f, "")
	if len(p.Sessions) != 1 || p.Sessions[0].NativeStatus != "unknown" || p.Coverage.State != "partial" || p.Sessions[0].GoalKnown {
		t.Fatal("unknown was silently idle or complete", p)
	}
}
func TestAuthorizedActivityReservationChangeDuringSampleWithholdsRows(t *testing.T) {
	f := activityFixture(t)
	var once atomic.Bool
	f.taskHook.Store(func() {
		if once.CompareAndSwap(false, true) {
			f.writeProducer(t, []string{"native-legacy", "public-one"})
		}
	})
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity", "", f.key), 503)
	p := readActivity(t, f, "")
	if len(p.Sessions) != 0 {
		t.Fatal("private reservation identity escaped", p)
	}
}
func TestAuthorizedActivityEndpointLossDuringSampleIsUnavailable(t *testing.T) {
	f := activityFixture(t)
	var once atomic.Bool
	f.taskHook.Store(func() {
		if once.CompareAndSwap(false, true) {
			if err := os.Remove(f.profile.SocketPath); err != nil {
				t.Error(err)
			}
		}
	})
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity", "", f.key), 503)
}
func TestAuthorizedActivityCursorResyncAndUnsafeSequence(t *testing.T) {
	f := activityFixture(t)
	p := readActivity(t, f, "")
	pos, _ := activityPosition(p.Cursor)
	ahead := readActivity(t, f, activityCursor(pos.Epoch, pos.Seq+100))
	if !ahead.Reset {
		t.Fatal("ahead cursor was accepted without resync")
	}
	wrong := readActivity(t, f, activityCursor("0000000000000000", 1))
	if !wrong.Reset {
		t.Fatal("wrong epoch not reset")
	}
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity?cursor="+activityCursor(pos.Epoch, 1<<63), "", f.key), 400)
}

func TestAuthorizedActivityPeerForwardingAndDisconnectedHost(t *testing.T) {
	target := activityFixture(t)
	peerKey := strings.Repeat("activity-peer-fixture-", 3)
	grants, _ := target.s.serverDirectory()
	grants.Grants[0].Credential = peerKey
	federationConfig(t, target.s, grants)
	var corrupt atomic.Bool
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+peerKey || r.Header.Get("Cookie") != "" {
			t.Error("wrong peer authority")
			writeError(w, 401, "fixture")
			return
		}
		if corrupt.Load() && strings.Contains(r.URL.Path, "/activity") {
			rec := httptest.NewRecorder()
			target.handler.ServeHTTP(rec, r)
			var p commonActivityPage
			json.Unmarshal(rec.Body.Bytes(), &p)
			p.Events = []commonActivityEvent{{Seq: 2, Epoch: "wrong-epoch", Type: "native.activity.changed"}}
			writeJSON(w, 200, p)
			return
		}
		target.handler.ServeHTTP(w, r)
	}))
	t.Cleanup(receiver.Close)
	source, handler := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	runtime, err := target.s.commonTerminalRuntime("owner", grants.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	directory, _ := source.serverDirectory()
	directory.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
	directory.Grants[0].Runtimes = fixtureSessionSet(t, "codex")
	directory.Servers = []serverPeer{{ID: "remote", Name: "Remote activity fixture", URL: receiver.URL, AllowHTTP: true, Credential: peerKey, SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "codex")}}
	federationConfig(t, source, directory)
	revision := peerSelection(t, handler, key, "remote")
	path := "/session-access/v1/peers/remote/runtimes/codex/activity"
	first := commonPeerReadRequest(handler, key, path, revision)
	requireStatus(t, first, 200)
	var page commonActivityPage
	json.Unmarshal(first.Body.Bytes(), &page)
	if page.Contract != protocol.Contract || len(page.Sessions) != 1 || page.Runtime.HostID == "" {
		t.Fatal("peer projection lost host or loaded membership")
	}
	target.activityGoalStatus.Store("blocked")
	blocked := commonPeerReadRequest(handler, key, path, revision)
	requireStatus(t, blocked, 200)
	json.Unmarshal(blocked.Body.Bytes(), &page)
	if page.Sessions[0].Goal.Status != "blocked" {
		t.Fatal("remote goal not observed")
	}
	corrupt.Store(true)
	requireStatus(t, commonPeerReadRequest(handler, key, path, revision), 502)
	corrupt.Store(false)
	receiver.Close()
	requireStatus(t, commonPeerReadRequest(handler, key, path, revision), 502)
	// Host loss is an unavailable observation, never an empty page or goal block.
}

// Real cursor requests hold their handlers open. Four host watches must leave
// the same credential able to discover peers, read status and submit steering.
func TestActivityLongPollsDoNotStarveNativeStatusOrMessages(t *testing.T) {
	f := activityFixture(t)
	enableNativeCodexMessages(t, f, true)
	op := nativeCodexMessage(t, f, "control-with-activity-watches", "Continue the original task with its required validation.")
	page := readActivity(t, f, "")
	peer := peerSelection(t, f.handler, f.key, "local")
	server := httptest.NewServer(f.handler)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sampled := make(chan struct{}, 16)
	f.taskHook.Store(func() {
		select {
		case sampled <- struct{}{}:
		default:
		}
	})
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		path := "/session-access/v1/runtimes/codex/activity?cursor=" + page.Cursor
		if i%2 == 1 {
			path = "/session-access/v1/peers/local/runtimes/codex/activity?cursor=" + page.Cursor
		}
		go func(path string) {
			req, err := http.NewRequestWithContext(ctx, "GET", server.URL+path, nil)
			if err != nil {
				done <- err
				return
			}
			req.Header.Set("Authorization", "Bearer "+f.key)
			req.Header.Set("X-Peer-Selection", peer)
			response, err := server.Client().Do(req)
			if err == nil {
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
			}
			done <- err
		}(path)
	}
	for i := 0; i < 4; i++ {
		select {
		case <-sampled:
		case err := <-done:
			t.Fatalf("Activity request ended before observation: %v", err)
		case <-time.After(3 * time.Second):
			t.Fatal("Activity requests did not reach native sampling")
		}
	}
	for _, path := range []string{"/session-access/v1", "/session-access/v1/peers", "/session-access/v1/runtimes/codex/sessions/public-one", "/session-access/v1/runtimes/codex/activity"} {
		requireStatus(t, request(f.handler, "GET", path, "", f.key), 200)
	}
	nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	if nativeQueueAdds(f) != 1 {
		t.Fatal("Steering was not admitted exactly once")
	}
	requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity?cursor="+page.Cursor, "", f.key), 503)
	cancel()
	for i := 0; i < 4; i++ {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("Canceled activity request remained open")
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		response := request(f.handler, "GET", "/session-access/v1/runtimes/codex/activity", "", f.key)
		if response.Code == 200 {
			break
		}
		if response.Code != 503 || time.Now().After(deadline) {
			t.Fatal("Activity capacity was not released", response.Code)
		}
		time.Sleep(time.Millisecond)
	}
}
