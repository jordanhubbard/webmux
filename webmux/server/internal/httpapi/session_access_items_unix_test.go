//go:build unix

package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCommonItemsReceivesExactSentConversationWithoutReplaying(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	enableNativeCodexMessages(t, f, true)
	op := nativeCodexMessage(t, f, "send-original", "fixture task")
	receipt := nativeCodexReceipt(t, postNativeCodexMessage(f, op), 202, "admitted")
	path := "/session-access/v1/runtimes/codex/sessions/public-one/items"
	for i := 0; i < 2; i++ {
		w := request(f.handler, "GET", path, "", f.key)
		requireStatus(t, w, 200)
		var p commonTranscriptPage
		if json.Unmarshal(w.Body.Bytes(), &p) != nil || !validTranscriptPage(p) || p.Session.ID != "public-one" || len(p.Items) != 2 || p.Items[0].Text != "fixture reply" || p.Items[1].ClientMessageID != receipt["id"] || p.Items[0].TurnID != p.Items[1].TurnID {
			t.Fatal("reply not correlated", w.Body.String())
		}
		if strings.Contains(w.Body.String(), "NATIVE_SECRET") {
			t.Fatal("secret escaped")
		}
	}
	if nativeQueueAdds(f) != 1 {
		t.Fatal("receive replayed input")
	}
	for _, id := range []string{"native-private", "native-ephemeral"} {
		requireStatus(t, request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/"+id+"/items", "", f.key), 404)
	}
}
func TestCommonItemsCursorBindsSessionAndNativeIdentity(t *testing.T) {
	f := newNativeCodexHTTPFixture(t)
	f.itemsOverride.Store(map[string]any{"data": []any{}, "nextCursor": "native:older"})
	path := "/session-access/v1/runtimes/codex/sessions/public-one/items"
	first := request(f.handler, "GET", path, "", f.key)
	requireStatus(t, first, 200)
	var p commonTranscriptPage
	json.Unmarshal(first.Body.Bytes(), &p)
	if p.NextCursor == nil || *p.NextCursor == "native:older" {
		t.Fatal("native cursor exported")
	}
	token := url.QueryEscape(*p.NextCursor)
	f.itemsOverride.Store(map[string]any{"data": []any{}, "nextCursor": nil})
	requireStatus(t, request(f.handler, "GET", path+"?cursor="+token, "", f.key), 200)
	requireStatus(t, request(f.handler, "GET", path+"?cursor="+token+"x", "", f.key), 409)
	f.createdAt.Store(99)
	requireStatus(t, request(f.handler, "GET", path+"?cursor="+token, "", f.key), 409)
	for _, query := range []string{"?other=x", "?cursor=x&cursor=y", "?cursor="} {
		requireStatus(t, request(f.handler, "GET", path+query, "", f.key), 400)
	}
}
func TestCommonItemsWithholdsOnAuthorityOrPrivacyChangeDuringRead(t *testing.T) {
	for _, kind := range []string{"grant", "privacy", "creation"} {
		t.Run(kind, func(t *testing.T) {
			f := newNativeCodexHTTPFixture(t)
			f.itemsHook.Store(func() {
				switch kind {
				case "grant":
					d, _ := f.s.serverDirectory()
					d.Grants = nil
					federationConfig(t, f.s, d)
				case "privacy":
					os.WriteFile(f.producer, []byte(`{}`), 0600)
				case "creation":
					f.createdAt.Store(100)
				}
			})
			w := request(f.handler, "GET", "/session-access/v1/runtimes/codex/sessions/public-one/items", "", f.key)
			if w.Code == 200 || strings.Contains(w.Body.String(), "fixture reply") {
				t.Fatal("revoked/changed private output published")
			}
		})
	}
}

func TestCommonItemsExplicitPeerAndHeldAuthorityChange(t *testing.T) {
	for _, kind := range []string{"normal", "foreign-host", "revoked-source", "changed-peer"} {
		t.Run(kind, func(t *testing.T) {
			target := newNativeCodexHTTPFixture(t)
			var source *Server
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/items") {
					target.handler.ServeHTTP(w, r)
					return
				}
				rr := httptest.NewRecorder()
				target.handler.ServeHTTP(rr, r)
				if kind == "revoked-source" {
					d, _ := source.serverDirectory()
					d.Grants = nil
					federationConfig(t, source, d)
				}
				if kind == "changed-peer" {
					d, _ := source.serverDirectory()
					d.Servers[0].CredentialEpoch = "changed"
					federationConfig(t, source, d)
				}
				var page commonTranscriptPage
				json.Unmarshal(rr.Body.Bytes(), &page)
				if kind == "foreign-host" {
					page.Runtime.HostID = "foreign-host"
				}
				writeJSON(w, rr.Code, page)
			}))
			t.Cleanup(remote.Close)
			var h http.Handler
			source, h = fixture(t, "local")
			federationAccounts(t, source)
			key := commonTerminalGrant(t, source)
			td, _ := target.s.serverDirectory()
			runtime, err := target.s.commonTerminalRuntime("owner", td.Grants[0])
			if err != nil {
				t.Fatal(err)
			}
			d, _ := source.serverDirectory()
			d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
			d.Servers = []serverPeer{{ID: "remote", Name: "peer", URL: remote.URL, AllowHTTP: true, Credential: target.key, SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "codex")}}
			federationConfig(t, source, d)
			rev := peerSelection(t, h, key, "remote")
			w := commonPeerReadRequest(h, key, "/session-access/v1/peers/remote/runtimes/codex/sessions/public-one/items", rev)
			if kind == "normal" {
				requireStatus(t, w, 200)
				var p commonTranscriptPage
				json.Unmarshal(w.Body.Bytes(), &p)
				if len(p.Items) != 2 || p.Session.Selection.HostID != runtime.HostID {
					t.Fatal("peer dropped exact reply")
				}
			} else if w.Code == 200 || strings.Contains(w.Body.String(), "fixture reply") {
				t.Fatal("stale or foreign reply published")
			}
		})
	}
}
func TestCommonItemsCursorDoesNotCrossSessionGrantPrivacyOrExpiry(t *testing.T) {
	for _, kind := range []string{"session", "grant", "privacy", "expiry"} {
		t.Run(kind, func(t *testing.T) {
			f := newNativeCodexHTTPFixture(t)
			f.itemsOverride.Store(map[string]any{"data": []any{}, "nextCursor": "native:older"})
			path := "/session-access/v1/runtimes/codex/sessions/public-one/items"
			first := request(f.handler, "GET", path, "", f.key)
			requireStatus(t, first, 200)
			var page commonTranscriptPage
			json.Unmarshal(first.Body.Bytes(), &page)
			token := *page.NextCursor
			key := f.key
			switch kind {
			case "session":
				path = "/session-access/v1/runtimes/codex/sessions/public-two/items"
			case "grant":
				d, _ := f.s.serverDirectory()
				g := d.Grants[0]
				g.ID = "other-read-grant"
				g.Credential = strings.Repeat("b", 48)
				g.TokenEnv = ""
				d.Grants = append(d.Grants, g)
				key = g.Credential
				federationConfig(t, f.s, d)
			case "privacy":
				f.writeProducer(t, []string{"native-legacy", "another-hidden-session"})
			case "expiry":
				d, _ := f.s.serverDirectory()
				g := d.Grants[0]
				r := httptest.NewRequest("GET", path, nil)
				r.Header.Set("Authorization", "Bearer "+f.key)
				r = r.WithContext(context.WithValue(r.Context(), federationContextKey{}, g))
				v, e := f.s.commonCodexRuntime(r, "owner", g)
				if e != nil {
					t.Fatal(e)
				}
				aead, e := f.s.codexCursorCipher(v, g)
				if e != nil {
					t.Fatal(e)
				}
				raw, _ := base64.RawURLEncoding.DecodeString(token)
				opened, e := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte("cooperating-items/v1"))
				if e != nil {
					t.Fatal(e)
				}
				var cursor transcriptCursor
				json.Unmarshal(opened, &cursor)
				cursor.Expires = time.Now().Add(-time.Second).UnixMilli()
				plain, _ := json.Marshal(cursor)
				nonce := make([]byte, aead.NonceSize())
				rand.Read(nonce)
				token = base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, plain, []byte("cooperating-items/v1")))
			}
			requireStatus(t, request(f.handler, "GET", path+"?cursor="+url.QueryEscape(token), "", key), 409)
		})
	}
}

func TestCommonItemsPreservesRuntimeDiscoveryRateLimit(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		writeError(w, 429, "busy")
	}))
	t.Cleanup(remote.Close)
	source, h := fixture(t, "local")
	federationAccounts(t, source)
	key := commonTerminalGrant(t, source)
	d, _ := source.serverDirectory()
	runtime, err := source.commonTerminalRuntime("owner", d.Grants[0])
	if err != nil {
		t.Fatal(err)
	}
	d.Grants[0].Runtimes = fixtureSessionSet(t, "webmux", "codex")
	d.Servers = []serverPeer{{ID: "remote", Name: "rate-limited fixture", URL: remote.URL, AllowHTTP: true, Credential: strings.Repeat("r", 48), SessionOwner: "owner", SessionPrincipal: runtime.Owner, SessionRuntimes: fixtureSessionSet(t, "codex")}}
	federationConfig(t, source, d)
	rev := peerSelection(t, h, key, "remote")
	w := commonPeerReadRequest(h, key, "/session-access/v1/peers/remote/runtimes/codex/sessions/exact/items", rev)
	requireStatus(t, w, 429)
	if w.Header().Get("Retry-After") != "7" {
		t.Fatal("receiver limit was hidden")
	}
}
