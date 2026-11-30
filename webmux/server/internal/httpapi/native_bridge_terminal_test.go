package httpapi

import (
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNativeBridgeTerminalInputIsBoundedAndHasNoConfigurationOrTranscriptControls(t *testing.T) {
	for _, payload := range []string{
		`{"type":"input","data":"ls\r"}`,
		`{"type":"resize","cols":80,"rows":24}`,
		`{"type":"focus"}`,
	} {
		if !nativeTerminalInputAllowed([]byte(payload)) {
			t.Fatal("valid terminal frame rejected")
		}
	}
	for _, payload := range []string{
		`{"type":"transcript_toggle"}`,
		`{"type":"clipboard_reply","data":"secret"}`,
		`{"type":"input","data":"ok","url":"https://untrusted.invalid"}`,
		`{"type":"input","data":"ok"} {}`,
		`{"type":"resize","cols":501,"rows":24}`,
		`{"type":"focus","data":"command"}`,
		"{\"type\":\"input\",\"data\":\"" + strings.Repeat("x", 16385) + "\"}",
		"{\"type\":\"input\",\"data\":\"" + string([]byte{255}) + "\"}",
	} {
		if nativeTerminalInputAllowed([]byte(payload)) {
			t.Fatal("unsupported terminal frame admitted")
		}
	}
}

func TestNativeBridgeTerminalUsesOnlyPeerCredentialAndFencesRevocationBeforeInput(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	peerKey := strings.Repeat("fixture-peer-only-", 3)
	var inputs atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/federation/native-term/owned-terminal" || r.Header.Get("Authorization") != "Bearer "+peerKey || r.Header.Get("Cookie") != "" || r.URL.Query().Get("token") != "" {
			t.Error("native handshake leaked or changed authority")
		}
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			kind, payload, err := ws.ReadMessage()
			if err != nil {
				return
			}
			inputs.Add(1)
			if err = ws.WriteMessage(kind, payload); err != nil {
				return
			}
		}
	}))
	defer remote.Close()
	federationConfig(t, s, serverDirectory{Version: 1, Servers: []serverPeer{{ID: "remote", Name: "Remote", URL: remote.URL, Credential: peerKey, AllowHTTP: true}}})
	key := nativeBridgeGrantFixture(t, s, "owner")
	var revision string
	for _, v := range nativeDirectory(t, h, key) {
		if v.ID == "remote" {
			revision = v.TargetRevision
		}
	}
	controller := httptest.NewServer(h)
	defer controller.Close()
	headers := http.Header{"Authorization": {"Bearer " + key}, "X-WebMux-Target-Revision": {revision}, "X-WebMux-Session-Revision": {strings.Repeat("c", 64)}}
	ws, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(controller.URL, "http")+"/api/native-bridge/servers/remote/term/owned-terminal", headers)
	if err != nil {
		if response != nil {
			t.Fatal(response.Status, err)
		}
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err = ws.WriteJSON(map[string]any{"type": "input", "data": "owned first input"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = ws.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	d, _ := s.serverDirectory()
	for i, g := range d.Grants {
		if g.ID == "phone-bridge" {
			d.Grants[i].Credential = strings.Repeat("replacement-fixture-", 3)
		}
	}
	federationConfig(t, s, d)
	_ = ws.WriteJSON(map[string]any{"type": "input", "data": "must never forward"})
	_, _, err = ws.ReadMessage()
	if !websocket.IsCloseError(err, 1008) {
		t.Fatalf("revocation did not close with policy reason: %v", err)
	}
	if inputs.Load() != 1 {
		t.Fatal("revoked terminal input reached peer", inputs.Load())
	}
}

func TestNativeBridgeTerminalRejectsQueryCredentialsAndMissingFreshSelection(t *testing.T) {
	s, h := fixture(t, "local")
	federationAccounts(t, s)
	key := nativeBridgeGrantFixture(t, s, "owner")
	revision := nativeDirectory(t, h, key)[0].TargetRevision
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/local/term/owned?token=not-allowed", key, revision), 400)
	requireStatus(t, nativeBridgeRequest(h, "GET", "/api/native-bridge/servers/local/term/owned", key, ""), 428)
}
