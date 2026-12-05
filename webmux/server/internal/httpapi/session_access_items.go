package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type codexTranscriptPage struct {
	Items        []protocol.TranscriptItem
	NextCursor   *string
	ScannedItems int
	OmittedItems int
}
type codexTranscriptCatalog interface {
	Items(context.Context, string, codexNativeThread, string, func() error) (codexTranscriptPage, error)
}
type commonTranscriptPage struct {
	Contract     string                    `json:"contract"`
	Runtime      commonRuntime             `json:"runtime"`
	Session      commonSession             `json:"session"`
	Items        []protocol.TranscriptItem `json:"items"`
	NextCursor   *string                   `json:"next_cursor"`
	ScannedItems int                       `json:"scanned_items"`
	OmittedItems int                       `json:"omitted_items"`
	ObservedAtMS int64                     `json:"observed_at_ms"`
}
type transcriptCursor struct {
	Native  string `json:"n"`
	Target  string `json:"t"`
	Expires int64  `json:"e"`
}

func itemsQuery(r *http.Request) (string, bool) {
	q := r.URL.Query()
	for k, v := range q {
		if k != "cursor" || len(v) != 1 || v[0] == "" || len(v[0]) > 2048 || strings.ContainsAny(v[0], "\r\n\x00") {
			return "", false
		}
	}
	return q.Get("cursor"), len(r.URL.RawQuery) <= 4096
}
func transcriptTarget(t codexNativeThread) string {
	return codexDigest([]any{t.ID, t.CreatedAt, t.Cwd})
}
func (s *Server) commonCodexItems(w http.ResponseWriter, r *http.Request, owner string) {
	token, ok := itemsQuery(r)
	if !ok || r.PathValue("runtime") != codexRuntimeID || !protocol.ValidOpaqueID(r.PathValue("id")) {
		writeError(w, 400, "invalid_items_query")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	v, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		writeError(w, 503, "codex_runtime_unavailable")
		return
	}
	c, ok := v.catalog.(codexTranscriptCatalog)
	if !ok || !containsCapability(v.runtime.Capabilities, "session.items") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	assert := s.codexAssertion(r, owner, g, v)
	thread, revision, err := v.catalog.Read(ctx, owner, r.PathValue("id"), assert)
	if err != nil || revision != v.revision {
		writeError(w, 404, "session_not_found_or_unavailable")
		return
	}
	aead, err := s.codexCursorCipher(v, g)
	if err != nil {
		writeError(w, 503, "items_unavailable")
		return
	}
	binding := transcriptTarget(thread)
	nativeCursor := ""
	if token != "" {
		raw, e := base64.RawURLEncoding.DecodeString(token)
		var cursor transcriptCursor
		if e == nil && len(raw) >= aead.NonceSize()+aead.Overhead() {
			raw, e = aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte("cooperating-items/v1"))
		} else {
			e = errCodexUnavailable
		}
		if e != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Target != binding || cursor.Native == "" || len(cursor.Native) > 512 || cursor.Expires <= time.Now().UnixMilli() {
			writeError(w, 409, "items_cursor_changed_or_expired")
			return
		}
		nativeCursor = cursor.Native
	}
	page, err := c.Items(ctx, owner, thread, nativeCursor, assert)
	if err != nil {
		writeError(w, 503, "items_unavailable")
		return
	}
	row, err := s.commonCodexRow(thread, v, g, revision)
	if err != nil || assert() != nil {
		writeError(w, 403, "session_authority_changed")
		return
	}
	row.NativeStatus = thread.ObservedStatus
	var next *string
	if page.NextCursor != nil {
		nonce := make([]byte, aead.NonceSize())
		if _, err = rand.Read(nonce); err != nil {
			writeError(w, 503, "items_unavailable")
			return
		}
		raw, _ := json.Marshal(transcriptCursor{*page.NextCursor, binding, time.Now().Add(5 * time.Minute).UnixMilli()})
		value := base64.RawURLEncoding.EncodeToString(aead.Seal(nonce, nonce, raw, []byte("cooperating-items/v1")))
		next = &value
	}
	response := commonTranscriptPage{protocol.Contract, v.runtime, row, page.Items, next, page.ScannedItems, page.OmittedItems, time.Now().UnixMilli()}
	if !validTranscriptPage(response) || assert() != nil {
		writeError(w, 503, "items_unavailable")
		return
	}
	writeJSON(w, 200, response)
}
func validTranscriptPage(p commonTranscriptPage) bool {
	if p.Contract != protocol.Contract || !validCommonRuntime(p.Runtime) || p.Items == nil || len(p.Items) > 20 || p.ScannedItems < 0 || p.ScannedItems > 20 || p.OmittedItems < 0 || p.OmittedItems+len(p.Items) != p.ScannedItems || p.ObservedAtMS < 1 || p.NextCursor != nil && (len(*p.NextCursor) == 0 || len(*p.NextCursor) > 2048) {
		return false
	}
	seen := map[string]bool{}
	for _, v := range p.Items {
		if !v.Valid() || seen[v.ID] {
			return false
		}
		seen[v.ID] = true
	}
	return true
}
func (s *Server) commonPeerItems(w http.ResponseWriter, r *http.Request, owner string) {
	cursor, ok := itemsQuery(r)
	if !ok || !protocol.ValidOpaqueID(r.PathValue("id")) {
		writeError(w, 400, "invalid_items_query")
		return
	}
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonCodexItems(w, r, owner)
		return
	}
	runtime, err := s.commonPeerRuntime(r, peer)
	if writeReviewRateLimit(w, err) {
		return
	}
	if err != nil {
		writeError(w, 502, "peer_api_unavailable")
		return
	}
	if !containsCapability(runtime.Capabilities, "session.items") {
		writeError(w, 501, "operation_unsupported")
		return
	}
	code, raw, err := s.commonPeerRequest(r.Context(), peer, "GET", runtimeBasePath(runtime.RuntimeID)+"/sessions/"+url.PathEscape(r.PathValue("id"))+"/items", cursor, nil)
	if writeReviewRateLimit(w, err) {
		return
	}
	if err != nil || code != 200 {
		if code == 401 || code == 403 || code == 404 || code == 409 {
			writeError(w, code, "peer_read_rejected")
		} else {
			writeError(w, 502, "peer_api_unavailable")
		}
		return
	}
	var page commonTranscriptPage
	if json.Unmarshal(raw, &page) != nil || !validTranscriptPage(page) || page.Session.ID != r.PathValue("id") || !sameCommonRuntimeIdentity(page.Runtime, runtime) || !commonPeerRow(&page.Session, runtime, peer.grant) {
		writeError(w, 502, "peer_contract_unavailable")
		return
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 403, "peer_authority_changed")
		return
	}
	page.Runtime.Capabilities = commonPeerCapabilities(page.Runtime.Capabilities, peer.grant)
	writeJSON(w, 200, page)
}
func sameCommonRuntimeIdentity(a, b commonRuntime) bool {
	return a.AuthorityID == b.AuthorityID && a.HostID == b.HostID && a.RuntimeID == b.RuntimeID && a.RuntimeIncarnation == b.RuntimeIncarnation && a.Owner == b.Owner
}
