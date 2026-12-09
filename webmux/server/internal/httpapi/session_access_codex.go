package httpapi

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"go.yaml.in/yaml/v3"
)

const codexRuntimeID = "codex"

var errCodexNotEnrolled = errors.New("codex_runtime_not_enrolled")
var errCodexUnavailable = errors.New("codex_runtime_unavailable")
var errCodexInventoryChanged = errors.New("codex_inventory_changed")

type codexReservationProfile struct {
	Path          string `yaml:"path"`
	ApplicationID string `yaml:"application_id"`
	Contract      string `yaml:"contract,omitempty"`
}
type codexRuntimeProfile struct {
	// Version 2 prevents older servers from loading shared history while ignoring
	// persistent per-execution ownership. Version 2 requires this explicit field;
	// old strict readers also reject a version-only downgrade that retains it.
	// Ordinary version-1 profiles omit it and keep their baseline behavior.
	ManagedExecutions bool                      `yaml:"managed_executions,omitempty"`
	WorkInbox         string                    `yaml:"work_inbox,omitempty" json:"WorkInbox,omitempty"`
	AllowCreate       bool                      `yaml:"allow_create" json:"AllowCreate,omitempty"`
	AllowMessages     bool                      `yaml:"allow_messages"`
	Version           int                       `yaml:"version"`
	WebMuxOwner       string                    `yaml:"webmux_owner"`
	NativeUID         *uint32                   `yaml:"native_uid"`
	SocketPath        string                    `yaml:"socket_path"`
	Reservations      []codexReservationProfile `yaml:"reservations"`
}
type codexNativeThread struct {
	ID             string
	Name           string
	Cwd            string
	CreatedAt      int64
	ObservedStatus string
}
type codexNativePage struct {
	Threads             []codexNativeThread
	NextCursor          *string
	ReservationRevision string
	ObservedAtMS        int64
}
type codexQueueEvidence struct {
	ClientMessageID string
	TextSHA256      string
}
type codexNativeInventory struct {
	Partial             bool
	Pages               [][]codexNativeThread
	Membership          string
	ReservationRevision string
	ObservedAtMS        int64
}
type codexCatalog interface {
	Inventory(context.Context, string, func() error) (codexNativeInventory, error)
	Queue(context.Context, string, codexNativeThread, string, string, func() error) error
	Evidence(context.Context, string, string, string, func() error) ([]codexQueueEvidence, *string, error)
	Current() error
	Check(string, func() error) (string, error)
	List(context.Context, string, string, func() error) (codexNativePage, error)
	Read(context.Context, string, string, func() error) (codexNativeThread, string, error)
	Close() error
}
type commonCodexState struct {
	owner          string
	mu             sync.Mutex
	key            string
	generation     string
	catalog        codexCatalog
	closed         bool
	activityDigest string
	activityGate   chan struct{}
}
type commonCodexView struct {
	catalog    codexCatalog
	key        string
	generation string
	revision   string
	runtime    commonRuntime
}

func (s *Server) codexRuntimeProfile(owner string) (codexRuntimeProfile, string, error) {
	var p codexRuntimeProfile
	file, err := os.Open(s.store.ConfigPath("codex-runtime.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return p, "", errCodexNotEnrolled
	}
	if err != nil {
		return p, "", errCodexUnavailable
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 32*1024+1))
	if err != nil || len(raw) > 32*1024 {
		return p, "", errCodexUnavailable
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	err = decoder.Decode(&p)
	if err == nil {
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			err = errCodexUnavailable
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return p, "", errCodexNotEnrolled
	}
	if err != nil || (p.Version < 1 || p.Version > 3) || (p.Version >= 2) != p.ManagedExecutions || p.NativeUID == nil || !safeCodexOwner(p.WebMuxOwner) ||
		!filepath.IsAbs(p.SocketPath) || filepath.Clean(p.SocketPath) != p.SocketPath || len(p.Reservations) < 1 || len(p.Reservations) > 8 {
		return p, "", errCodexUnavailable
	}
	if p.AllowCreate {
		home, e := filepath.EvalSymlinks(s.store.Home)
		if e != nil {
			return p, "", errCodexUnavailable
		}
		if !filepath.IsAbs(p.WorkInbox) || filepath.Clean(p.WorkInbox) != p.WorkInbox || p.WorkInbox == home || strings.HasPrefix(p.WorkInbox, home+string(os.PathSeparator)) {
			return p, "", errCodexUnavailable
		}
	}
	if p.Version < 3 && s.sessionCoord.service != nil {
		rows, e := s.sessionCoord.service.DestinationRoutingFences(p.WebMuxOwner)
		if e != nil || len(rows) != 0 {
			return p, "", errCodexUnavailable
		}
	}
	if p.Version == 1 && s.sessionCoord.service != nil {
		claims, e := s.sessionCoord.service.ManagedExecutions(p.WebMuxOwner)
		if e != nil || len(claims) != 0 {
			return p, "", errCodexUnavailable
		}
	}
	if p.WebMuxOwner != owner {
		return p, "", errCodexNotEnrolled
	}
	seen := map[string]bool{}
	paths := map[string]bool{}
	for _, r := range p.Reservations {
		if !protocol.ValidOpaqueID(r.ApplicationID) || !filepath.IsAbs(r.Path) || filepath.Clean(r.Path) != r.Path ||
			seen[r.ApplicationID] || paths[r.Path] || (r.Contract != "" && !protocol.IsReservationsContract(r.Contract)) {
			return p, "", errCodexUnavailable
		}
		seen[r.ApplicationID] = true
		paths[r.Path] = true
	}
	key, err := s.nativeSessionHash("cooperating-codex-profile/v1", p)
	return p, key, err
}
func safeCodexOwner(owner string) bool {
	return strings.TrimSpace(owner) == owner && owner != "" && len(owner) <= 256 && !strings.ContainsAny(owner, "\x00\r\n")
}
func (s *Server) closeCommonCodex() {
	s.commonCodex.mu.Lock()
	defer s.commonCodex.mu.Unlock()
	s.commonCodex.closed = true
	if s.commonCodex.catalog != nil {
		s.commonCodex.catalog.Close()
		s.commonCodex.catalog = nil
	}
}
func (s *Server) codexCatalogFor(ctx context.Context, p codexRuntimeProfile, key string) (codexCatalog, string, error) {
	state := &s.commonCodex
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.closed {
		return nil, "", errCodexUnavailable
	}
	var recovered codexCatalog
	if current, ok := state.catalog.(*managedCodexCatalog); ok && current.fallback && state.key == key && time.Now().After(current.probeAfter) {
		current.probeAfter = time.Now().Add(30 * time.Second)
		probe, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		candidate, err := openCodexCatalog(probe, p)
		cancel()
		if err == nil {
			current.Close()
			state.catalog = nil
			recovered = candidate
		}
	}
	if state.catalog != nil && (state.key != key || state.catalog.Current() != nil) {
		state.catalog.Close()
		state.catalog = nil
		state.key = ""
		state.generation = ""
	}
	if state.catalog == nil {
		catalog := recovered
		fallback := false
		if catalog == nil {
			claims, readErr := s.sessionCoord.service.ManagedExecutions(p.WebMuxOwner)
			if readErr != nil {
				return nil, "", errCodexUnavailable
			}
			dialContext := ctx
			cancel := func() {}
			if len(claims) > 0 {
				// A hung shared daemon must not consume the request budget needed
				// to recover independent managed workers.
				dialContext, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
			}
			var err error
			catalog, err = openCodexCatalog(dialContext, p)
			cancel()
			if err != nil {
				if len(claims) == 0 {
					return nil, "", errCodexUnavailable
				}
				catalog = unavailableCodexCatalog{}
				fallback = true
			}
		}
		nonce := make([]byte, 16)
		if _, err := rand.Read(nonce); err != nil {
			catalog.Close()
			return nil, "", errCodexUnavailable
		}
		if complete, ok := catalog.(completeCodexCatalog); ok {
			catalog = &managedCodexCatalog{base: complete, server: s, profile: key, fallback: fallback, probeAfter: time.Now().Add(30 * time.Second)}
		}
		state.catalog = catalog
		state.owner = p.WebMuxOwner
		state.key = key
		state.generation = hex.EncodeToString(nonce)
	}
	return state.catalog, state.generation, nil
}
func (s *Server) codexAssertion(r *http.Request, owner string, g serverGrant, v commonCodexView) func() error {
	return func() error {
		if r.Context().Err() != nil || !s.sessionAccessCurrent(r, g) {
			return errCodexUnavailable
		}
		_, key, err := s.codexRuntimeProfile(owner)
		if err != nil || key != v.key {
			return errCodexUnavailable
		}
		state := &s.commonCodex
		state.mu.Lock()
		current := !state.closed && state.key == v.key && state.generation == v.generation && state.catalog == v.catalog
		state.mu.Unlock()
		if !current {
			return errCodexUnavailable
		}
		return nil
	}
}
func (s *Server) commonCodexRuntime(r *http.Request, owner string, g serverGrant) (commonCodexView, error) {
	p, key, err := s.codexRuntimeProfile(owner)
	if err != nil {
		state := &s.commonCodex
		state.mu.Lock()
		if state.owner == owner && state.catalog != nil {
			state.catalog.Close()
			state.catalog = nil
			state.key = ""
			state.generation = ""
			state.owner = ""
		}
		state.mu.Unlock()
		return commonCodexView{}, err
	}
	catalog, generation, err := s.codexCatalogFor(r.Context(), p, key)
	if err != nil {
		return commonCodexView{}, err
	}
	v := commonCodexView{catalog: catalog, key: key, generation: generation}
	if managed, ok := catalog.(*managedCodexCatalog); ok {
		managed.restore(r.Context(), owner, s.codexAssertion(r, owner, g, v), s.restoreManagedCodex, r.PathValue("id"))
	}
	revision, err := catalog.Check(owner, s.codexAssertion(r, owner, g, v))
	if err != nil {
		return commonCodexView{}, errCodexUnavailable
	}
	v.revision = revision
	base, err := s.commonTerminalRuntime(owner, g)
	if err != nil {
		return commonCodexView{}, errCodexUnavailable
	}
	incarnation, err := s.nativeSessionHash("cooperating-codex-runtime/v1", key, generation)
	if err != nil {
		return commonCodexView{}, err
	}
	caps := []string{}
	if g.Scopes.has("session.read") {
		caps = []string{"session.list", "session.status"}
		if _, ok := catalog.(codexActivityCatalog); ok {
			caps = append(caps, "session.activity")
		}
		if _, ok := catalog.(codexTaskCatalog); ok && s.coordinatorEnabled() {
			caps = append(caps, "session.task")
		}
		if _, ok := catalog.(codexTranscriptCatalog); ok {
			caps = append(caps, "session.items")
		}
	}
	if _, ok := catalog.(codexCreateCatalog); ok && p.AllowCreate && g.Scopes.has("session.create") {
		caps = append(caps, "session.create")
	}
	if p.AllowMessages && g.Scopes.has("session.message") {
		caps = append(caps, "session.message")
	}
	if _, ok := catalog.(codexReviewCatalog); ok && p.AllowMessages {
		if g.Scopes.has("session.read") {
			caps = append(caps, "session.reviews")
		}
		if g.Scopes.has("session.respond") {
			caps = append(caps, "session.respond")
		}
	}
	principal := base.Owner
	v.runtime = commonRuntime{AuthorityID: base.AuthorityID, HostID: base.HostID, Owner: principal, AuthenticatedPrincipal: &principal,
		RuntimeID: codexRuntimeID, RuntimeIncarnation: incarnation, Kind: "codex.thread", DisplayName: base.DisplayName, Capabilities: caps}
	return v, nil
}
func (s *Server) commonCodexRow(thread codexNativeThread, v commonCodexView, g serverGrant, revision string) (commonSession, error) {
	if !protocol.ValidOpaqueID(thread.ID) || thread.CreatedAt < 0 || thread.CreatedAt > protocol.MaxSafeInteger {
		return commonSession{}, errCodexUnavailable
	}
	epoch, err := s.nativeSessionHash("cooperating-codex-authority/v1", g, serverCredential(g.TokenEnv, g.Credential), v.key, revision)
	if err != nil {
		return commonSession{}, err
	}
	incarnation, err := s.nativeSessionHash("cooperating-codex-thread/v1", v.runtime.Owner, thread.ID, thread.CreatedAt)
	if err != nil {
		return commonSession{}, err
	}
	rev, err := s.nativeSessionHash("cooperating-codex-selection/v1", epoch, v.generation, thread.ID, thread.CreatedAt, thread.Cwd, thread.Name)
	if err != nil {
		return commonSession{}, err
	}
	selected := protocol.Selection{Contract: protocol.Contract, AuthorityID: v.runtime.AuthorityID, AuthorityEpoch: epoch,
		HostID: v.runtime.HostID, RuntimeID: codexRuntimeID, RuntimeIncarnation: v.runtime.RuntimeIncarnation, Owner: v.runtime.Owner,
		SessionID: thread.ID, SessionIncarnation: incarnation, Revision: rev, ExpiresAtMS: time.Now().Add(30 * time.Second).UnixMilli()}
	if selected.Validate() != nil {
		return commonSession{}, errCodexUnavailable
	}
	return commonSession{ID: thread.ID, Kind: "codex", DisplayName: thread.Name, Selection: selected, Capabilities: v.runtime.Capabilities,
		NativeStatus: "unknown", Reachability: "unknown"}, nil
}
func (s *Server) codexCursorCipher(v commonCodexView, g serverGrant) (cipher.AEAD, error) {
	key, err := s.nativeSessionHash("cooperating-codex-cursor-key/v1", g, serverCredential(g.TokenEnv, g.Credential), v.key, v.generation, v.revision)
	if err != nil {
		return nil, err
	}
	raw, err := hex.DecodeString(key)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

type codexPageCursor struct {
	Index      int    `json:"i"`
	Membership string `json:"m"`
	Expires    int64  `json:"e"`
}

func (s *Server) sealCodexCursor(v commonCodexView, g serverGrant, index int, membership string) (string, error) {
	if index < 1 || len(membership) != 64 {
		return "", errCodexUnavailable
	}
	aead, err := s.codexCursorCipher(v, g)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(codexPageCursor{index, membership, time.Now().Add(30 * time.Second).UnixMilli()})
	sealed := aead.Seal(nonce, nonce, raw, []byte("cooperating-codex-snapshot-cursor/v1"))
	token := base64.RawURLEncoding.EncodeToString(sealed)
	if len(token) > 512 {
		return "", errCodexUnavailable
	}
	return token, nil
}
func (s *Server) openCodexCursor(v commonCodexView, g serverGrant, token string) (codexPageCursor, error) {
	if token == "" {
		return codexPageCursor{}, nil
	}
	if len(token) > 512 {
		return codexPageCursor{}, errCodexUnavailable
	}
	aead, err := s.codexCursorCipher(v, g)
	if err != nil {
		return codexPageCursor{}, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) < aead.NonceSize()+aead.Overhead() {
		return codexPageCursor{}, errCodexUnavailable
	}
	raw, err = aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte("cooperating-codex-snapshot-cursor/v1"))
	if err != nil {
		return codexPageCursor{}, errCodexUnavailable
	}
	var cursor codexPageCursor
	if json.Unmarshal(raw, &cursor) != nil || cursor.Index < 1 || cursor.Index > 4096 || len(cursor.Membership) != 64 ||
		cursor.Expires <= time.Now().UnixMilli() || cursor.Expires > time.Now().Add(30*time.Second).UnixMilli() {
		return codexPageCursor{}, errCodexUnavailable
	}
	return cursor, nil
}
func (s *Server) commonCodexRead(w http.ResponseWriter, r *http.Request, owner string, status bool) {
	cursor, ok := nativeSessionQuery(r)
	if !ok || status && (r.URL.RawQuery != "" || !protocol.ValidOpaqueID(r.PathValue("id"))) {
		writeError(w, 400, "invalid_session_query")
		return
	}
	timeout := 5 * time.Second
	if !status {
		timeout = commonCatalogReadTimeout
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	v, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		writeError(w, 503, "codex_runtime_unavailable")
		return
	}
	assert := s.codexAssertion(r, owner, g, v)
	if status {
		thread, revision, err := v.catalog.Read(ctx, owner, r.PathValue("id"), assert)
		if err != nil {
			writeError(w, 404, "session_not_found_or_unavailable")
			return
		}
		row, err := s.commonCodexRow(thread, v, g, revision)
		if err != nil || assert() != nil {
			writeError(w, 409, "selection_changed_or_unavailable")
			return
		}
		// Only this fresh, owner/private-filtered metadata read is status
		// evidence. Catalog snapshots and terminal connections are not.
		switch thread.ObservedStatus {
		case "active", "idle", "notLoaded", "systemError":
			row.NativeStatus = thread.ObservedStatus
		}
		writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "session": row, "observed_at_ms": time.Now().UnixMilli()})
		return
	}
	position, err := s.openCodexCursor(v, g, cursor)
	if err != nil {
		writeError(w, 409, "cursor_changed_or_unavailable")
		return
	}
	snapshot, err := v.catalog.Inventory(ctx, owner, assert)
	if errors.Is(err, errCodexInventoryChanged) {
		writeError(w, 409, "selection_changed")
		return
	}
	if err != nil {
		writeError(w, 503, "codex_inventory_unavailable")
		return
	}
	if snapshot.Partial && !acceptsCatalogCoverage(r) {
		writeError(w, 503, "catalog_coverage_unavailable")
		return
	}
	if snapshot.ReservationRevision != v.revision || position.Index >= len(snapshot.Pages) ||
		position.Membership != "" && position.Membership != snapshot.Membership {
		writeError(w, 409, "selection_changed")
		return
	}
	rows := []commonSession{}
	for _, thread := range snapshot.Pages[position.Index] {
		row, err := s.commonCodexRow(thread, v, g, snapshot.ReservationRevision)
		if err != nil {
			writeError(w, 503, "codex_identity_unavailable")
			return
		}
		rows = append(rows, row)
	}
	var next any
	if position.Index+1 < len(snapshot.Pages) {
		next, err = s.sealCodexCursor(v, g, position.Index+1, snapshot.Membership)
		if err != nil {
			writeError(w, 503, "codex_continuation_unavailable")
			return
		}
	}
	if assert() != nil {
		writeError(w, 403, "session_authority_changed")
		return
	}
	coverage := catalogCoverage{State: "complete"}
	if snapshot.Partial {
		coverage = catalogCoverage{State: "partial", Reason: "identity_unavailable"}
	}
	writeJSON(w, 200, map[string]any{"contract": protocol.Contract, "sessions": rows, "next_cursor": next, "observed_at_ms": snapshot.ObservedAtMS, "coverage": coverage})
}
