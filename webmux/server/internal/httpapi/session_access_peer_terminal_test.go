package httpapi

import (
	"encoding/json"
	"github.com/gorilla/websocket"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func commonPeerTerminalFixture(t *testing.T, input bool) (*commonPeerFixture, string, protocol.Selection, string) {
	t.Helper()
	f := newCommonPeerFixture(t)
	d, _ := f.target.s.serverDirectory()
	d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "session.message", "terminal.observe", "terminal.input")
	federationConfig(t, f.target.s, d)
	if !input {
		d, _ = f.source.serverDirectory()
		d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read", "terminal.observe")
		federationConfig(t, f.source, d)
	}
	nativeSessionFixture(t, f.target.s, 1)
	revision := peerSelection(t, f.handler, f.key, "remote")
	page := commonPeerReadRequest(f.handler, f.key, "/session-access/v1/peers/remote/runtimes/webmux/sessions", revision)
	requireStatus(t, page, 200)
	var body struct{ Sessions []commonSession }
	if json.Unmarshal(page.Body.Bytes(), &body) != nil || len(body.Sessions) != 1 {
		t.Fatal("native terminal missing")
	}
	row := body.Sessions[0]
	if !containsCapability(row.Capabilities, "terminal.observe") || containsCapability(row.Capabilities, "terminal.input") != input {
		t.Fatal("peer terminal capabilities lost caller scope intersection")
	}
	return f, revision, row.Selection, "/session-access/v1/peers/remote/runtimes/webmux/sessions/" + row.ID + "/terminal"
}
func dialCommonPeerTerminal(t *testing.T, server *httptest.Server, path, key, revision string, selected protocol.Selection) *websocket.Conn {
	t.Helper()
	raw, _ := json.Marshal(selected)
	conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+path, http.Header{
		"Authorization": {"Bearer " + key}, "X-Peer-Selection": {revision}, "X-Session-Selection": {string(raw)}})
	if err != nil {
		if response != nil {
			t.Fatal(response.Status, err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}
func requirePeerPolicyClose(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		_, _, err := conn.ReadMessage()
		if err != nil {
			if !websocket.IsCloseError(err, 1008) {
				t.Fatal("expected policy close", err)
			}
			return
		}
	}
}
func TestCommonPeerTerminalObserverCannotInjectInputOrControlFrames(t *testing.T) {
	for _, frame := range []string{`{"type":"focus"}`, `{"type":"input","data":"never execute"}`, `{"type":"resize","cols":80,"rows":24}`, `{"type":"configure","hostname":"foreign"}`} {
		t.Run(frame, func(t *testing.T) {
			f, revision, selected, path := commonPeerTerminalFixture(t, false)
			server := httptest.NewServer(f.handler)
			defer server.Close()
			conn := dialCommonPeerTerminal(t, server, path, f.key, revision, selected)
			if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
				t.Fatal(err)
			}
			requirePeerPolicyClose(t, conn)
		})
	}
}
func TestCommonPeerTerminalRechecksCallerAndPeerBeforeForwardingEachFrame(t *testing.T) {
	for _, change := range []string{"caller", "peer"} {
		t.Run(change, func(t *testing.T) {
			f, revision, selected, path := commonPeerTerminalFixture(t, true)
			server := httptest.NewServer(f.handler)
			defer server.Close()
			conn := dialCommonPeerTerminal(t, server, path, f.key, revision, selected)
			d, _ := f.source.serverDirectory()
			if change == "caller" {
				d.Grants[0].Scopes = fixtureSessionSet(t, "fleet.read", "session.read")
			} else {
				d.Servers[0].SessionPrincipal.SubjectID = "different-recipient"
			}
			federationConfig(t, f.source, d)
			_ = conn.WriteJSON(map[string]any{"type": "input", "data": "never execute"})
			requirePeerPolicyClose(t, conn)
		})
	}
}
func TestCommonPeerTerminalRejectsStaleOrForeignSelectionAndUnboundedOptions(t *testing.T) {
	f, revision, selected, path := commonPeerTerminalFixture(t, true)
	attach := func(value protocol.Selection, extra string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(value)
		r := httptest.NewRequest("GET", path+extra, nil)
		r.Header.Set("Authorization", "Bearer "+f.key)
		r.Header.Set("X-Peer-Selection", revision)
		r.Header.Set("X-Session-Selection", string(raw))
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w
	}
	bad := selected
	bad.HostID = "foreign-host"
	requireStatus(t, attach(bad, ""), 409)
	bad = selected
	bad.SessionID = "foreign-session"
	requireStatus(t, attach(bad, ""), 409)
	bad = selected
	bad.ExpiresAtMS = time.Now().Add(-time.Second).UnixMilli()
	requireStatus(t, attach(bad, ""), 409)
	bad = selected
	bad.Revision = "different-native-revision"
	// Native receiving broker, not the controller's cached catalog, rejects this revision.
	requireStatus(t, attach(bad, ""), 409)
	requireStatus(t, attach(selected, "?token=forbidden"), 400)
	d, _ := f.source.serverDirectory()
	for i := 0; i < 4; i++ {
		release, ok := f.source.reserveNativeTerminalStream(d.Grants[0].ID)
		if !ok {
			t.Fatal("fixture quota unavailable")
		}
		defer release()
	}
	requireStatus(t, attach(selected, ""), 503)
}

func TestCommonPeerTerminalForwardsOnlyEnrolledCredentialSelectionAndAllowedInput(t *testing.T) {
	f, _, selected, path := commonPeerTerminalFixture(t, true)
	got := make(chan string, 1)
	wire := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/terminal") {
			f.target.handler.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+f.peerKey || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "snapshot_profile=vt" {
			t.Error("terminal forwarded caller authority or wrong rendering options")
			writeError(w, 401, "fixture")
			return
		}
		value, err := protocol.DecodeSelection([]byte(r.Header.Get("X-Session-Selection")))
		if err != nil || value != selected {
			t.Error("terminal target selection changed")
			writeError(w, 409, "fixture")
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		kind, data, err := conn.ReadMessage()
		if err == nil && kind == websocket.TextMessage {
			got <- string(data)
		}
	}))
	defer wire.Close()
	d, _ := f.source.serverDirectory()
	d.Servers[0].URL = wire.URL
	federationConfig(t, f.source, d)
	revision := peerSelection(t, f.handler, f.key, "remote")
	server := httptest.NewServer(f.handler)
	defer server.Close()
	conn := dialCommonPeerTerminal(t, server, path+"?snapshot_profile=vt", f.key, revision, selected)
	input := `{"type":"input","data":"owned fixture bytes"}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(input)); err != nil {
		t.Fatal(err)
	}
	select {
	case data := <-got:
		if data != input {
			t.Fatal("terminal input bytes changed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("allowed terminal input did not reach enrolled peer")
	}
}
