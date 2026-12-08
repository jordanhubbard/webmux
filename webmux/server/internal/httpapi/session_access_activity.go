package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"github.com/jordanhubbard/webmux/server/internal/session"
	protocol "github.com/jordanhubbard/webmux/server/internal/sessionprotocol"
	"net/http"
	"sort"
	"time"
)

type commonActivityGoal struct {
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}
type commonActivityObservation struct {
	ID           string              `json:"id"`
	NativeStatus string              `json:"native_status"`
	Flags        []string            `json:"flags"`
	GoalKnown    bool                `json:"goal_known"`
	Goal         *commonActivityGoal `json:"goal"`
}
type commonActivityRow struct {
	commonSession
	Flags     []string            `json:"flags"`
	GoalKnown bool                `json:"goal_known"`
	Goal      *commonActivityGoal `json:"goal"`
}
type commonActivityEvent struct {
	Seq   uint64 `json:"seq"`
	Epoch string `json:"epoch"`
	Type  string `json:"type"`
}
type commonActivityCoverage struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}
type commonActivityPage struct {
	Contract     string                 `json:"contract"`
	Runtime      commonRuntime          `json:"runtime"`
	Sessions     []commonActivityRow    `json:"sessions"`
	Events       []commonActivityEvent  `json:"events"`
	Coverage     commonActivityCoverage `json:"coverage"`
	Cursor       string                 `json:"cursor"`
	Reset        bool                   `json:"reset"`
	ObservedAtMS int64                  `json:"observed_at_ms"`
}
type codexActivityThread struct {
	Thread    codexNativeThread
	Flags     []string
	GoalKnown bool
	Goal      *commonActivityGoal
}
type codexActivitySnapshot struct {
	ReservationRevision string
	Rows                []codexActivityThread
	Partial             bool
	ObservedAtMS        int64
}
type codexActivityCatalog interface {
	Activity(context.Context, string, func() error) (codexActivitySnapshot, error)
	ActivityHints() <-chan struct{}
}
type commonActivityCursor struct {
	Epoch string `json:"e"`
	Seq   uint64 `json:"s"`
}

func activityPosition(token string) (commonActivityCursor, bool) {
	if token == "" {
		return commonActivityCursor{}, true
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	var p commonActivityCursor
	if err != nil || len(raw) > 256 || json.Unmarshal(raw, &p) != nil || len(p.Epoch) != 16 || p.Seq > uint64(protocol.MaxSafeInteger) {
		return p, false
	}
	return p, true
}
func activityCursor(epoch string, seq uint64) string {
	raw, _ := json.Marshal(commonActivityCursor{epoch, seq})
	return base64.RawURLEncoding.EncodeToString(raw)
}
func activityObservation(row commonActivityRow) commonActivityObservation {
	return commonActivityObservation{row.ID, row.NativeStatus, row.Flags, row.GoalKnown, row.Goal}
}
func validActivityObservation(o commonActivityObservation) bool {
	if !protocol.ValidOpaqueID(o.ID) || o.Flags == nil || len(o.Flags) > 2 {
		return false
	}
	switch o.NativeStatus {
	case "active", "idle", "notLoaded", "systemError", "unknown":
	default:
		return false
	}
	seen := map[string]bool{}
	for _, flag := range o.Flags {
		if seen[flag] || flag != "waitingOnApproval" && flag != "waitingOnUserInput" {
			return false
		}
		seen[flag] = true
	}
	if o.Goal != nil {
		if !o.GoalKnown || o.Goal.CreatedAt < 0 || o.Goal.CreatedAt > protocol.MaxSafeInteger {
			return false
		}
		switch o.Goal.Status {
		case "active", "paused", "blocked", "usageLimited", "budgetLimited", "complete":
		default:
			return false
		}
	}
	return true
}
func validActivityPage(p commonActivityPage) bool {
	if p.Contract != protocol.Contract || !validCommonRuntime(p.Runtime) || p.Runtime.RuntimeID != "codex" || p.Sessions == nil || len(p.Sessions) > 32 || p.Events == nil || len(p.Events) > 64 || p.ObservedAtMS < 1 || len(p.Cursor) > 512 {
		return false
	}
	if _, ok := activityPosition(p.Cursor); !ok {
		return false
	}
	if p.Coverage.State != "complete" && p.Coverage.State != "partial" {
		return false
	}
	if p.Coverage.State == "complete" && p.Coverage.Reason != "" || p.Coverage.State == "partial" && p.Coverage.Reason != "native_observation_unavailable" {
		return false
	}
	seen := map[string]bool{}
	for _, row := range p.Sessions {
		if seen[row.ID] || !validActivityObservation(activityObservation(row)) {
			return false
		}
		seen[row.ID] = true
	}
	cursor, ok := activityPosition(p.Cursor)
	if !ok {
		return false
	}
	var previous uint64
	for _, e := range p.Events {
		if e.Seq < 1 || e.Seq > uint64(protocol.MaxSafeInteger) || e.Seq <= previous || e.Seq > cursor.Seq || e.Epoch != cursor.Epoch || e.Type != "native.activity.changed" {
			return false
		}
		previous = e.Seq
	}
	return true
}

// Reuse the existing bounded owner event broker in a private stream namespace.
// Native activity cannot leak into ordinary account/terminal event subscriptions.
func activityOwner(owner string) string { return "\x00native-activity\x00" + owner }
func (s *Server) commonNativeActivity(w http.ResponseWriter, r *http.Request, owner string) {
	token, ok := nativeSessionQuery(r)
	position, valid := activityPosition(token)
	if !ok || !valid || r.PathValue("runtime") != "codex" {
		writeError(w, 400, "invalid_activity_query")
		return
	}
	parentContext := r.Context()
	deadline := time.NewTimer(18 * time.Second)
	defer deadline.Stop()
	ctx, cancel := context.WithTimeout(parentContext, 22*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	g := r.Context().Value(federationContextKey{}).(serverGrant)
	view, err := s.commonCodexRuntime(r, owner, g)
	if err != nil {
		writeError(w, 503, "codex_runtime_unavailable")
		return
	}
	sampler, ok := view.catalog.(codexActivityCatalog)
	if !ok {
		writeError(w, 501, "activity_unsupported")
		return
	}
	assert := s.codexAssertion(r, owner, g, view)
	sub, backlog, resync, head, err := s.sessions.SubscribeEvents(activityOwner(owner), position.Seq, position.Epoch, session.EventFilter{Types: []string{"native.activity."}})
	if err != nil {
		writeError(w, 429, "activity_capacity")
		return
	}
	defer sub.Close()
	page := commonActivityPage{Contract: protocol.Contract, Runtime: view.runtime, Sessions: []commonActivityRow{}, Events: []commonActivityEvent{}, Reset: token == "" || resync != ""}
	epoch := s.sessions.EventEpoch()
	accept := func(ev session.FeedEvent) {
		if ev.Seq > head {
			head = ev.Seq
		}
		if ev.Data["incarnation"] != view.runtime.RuntimeIncarnation {
			page.Reset = true
			return
		}
		// Replay is invalidation only. Never retain native identities, goal
		// state or private details beyond the fresh authorization snapshot.
		if len(page.Events) == 64 {
			page.Events = []commonActivityEvent{}
			page.Reset = true
		}
		page.Events = append(page.Events, commonActivityEvent{ev.Seq, ev.Epoch, "native.activity.changed"})
	}
	for _, ev := range backlog {
		accept(ev)
	}
	sampleRevision := ""
	sample := func() error {
		probe, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		s.commonCodex.mu.Lock()
		if s.commonCodex.activityGate == nil {
			s.commonCodex.activityGate = make(chan struct{}, 1)
		}
		gate := s.commonCodex.activityGate
		s.commonCodex.mu.Unlock()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-probe.Done():
			return probe.Err()
		}
		current, e := sampler.Activity(probe, owner, assert)
		if e != nil {
			return e
		}
		rows := []commonActivityRow{}
		observations := []commonActivityObservation{}
		for _, v := range current.Rows {
			row, e := s.commonCodexRow(v.Thread, view, g, current.ReservationRevision)
			if e != nil {
				return e
			}
			row.NativeStatus = v.Thread.ObservedStatus
			value := commonActivityRow{row, v.Flags, v.GoalKnown, v.Goal}
			rows = append(rows, value)
			observations = append(observations, activityObservation(value))
		}
		sort.Slice(observations, func(i, j int) bool { return observations[i].ID < observations[j].ID })
		raw, _ := json.Marshal([]any{view.runtime.RuntimeIncarnation, current.Partial, observations})
		digest := sha256.Sum256(raw)
		hash := hex.EncodeToString(digest[:])
		if assert() != nil {
			return errCodexUnavailable
		}
		s.commonCodex.mu.Lock()
		changed := s.commonCodex.activityDigest != hash
		if changed {
			s.commonCodex.activityDigest = hash
			// One content-free invalidation also covers empty membership and
			// coverage-only changes. Consumers act on the fresh snapshot only.
			s.sessions.PublishOwnerEvent(activityOwner(owner), "native.activity.changed", "", map[string]any{"incarnation": view.runtime.RuntimeIncarnation})
		}
		s.commonCodex.mu.Unlock()
		sampleRevision = current.ReservationRevision
		page.Sessions = rows
		page.ObservedAtMS = current.ObservedAtMS
		page.Coverage = commonActivityCoverage{State: "complete"}
		if current.Partial {
			page.Coverage = commonActivityCoverage{State: "partial", Reason: "native_observation_unavailable"}
		}
		return nil
	}
	// Subscribe before sampling a cursor request. A registry change between
	// sampling and subscription would otherwise wait for the periodic fallback.
	hints := sampler.ActivityHints()
	if token != "" {
		if managed, ok := sampler.(interface {
			SubscribeActivityHints(context.Context, string) <-chan struct{}
		}); ok {
			hints = managed.SubscribeActivityHints(ctx, owner)
		}
	}
	if err = sample(); err != nil {
		writeError(w, 503, "native_activity_unavailable")
		return
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	// Always return an initial snapshot. Later calls are a bounded subscription:
	// native hints/owner events wake it; periodic resync covers providers that omit hints.
	waiting := token != "" && len(page.Events) == 0 && !page.Reset

loop:
	for waiting {
		select {
		case ev, open := <-sub.C:
			if !open {
				page.Reset = true
				break loop
			}
			accept(ev)
			if len(page.Events) > 0 {
				if err = sample(); err != nil {
					writeError(w, 503, "native_activity_unavailable")
					return
				}
				break loop
			}
		case _, open := <-hints:
			if !open {
				hints = nil
				continue
			}
			if err = sample(); err != nil {
				writeError(w, 503, "native_activity_unavailable")
				return
			}
		case <-tick.C:
			if err = sample(); err != nil {
				writeError(w, 503, "native_activity_unavailable")
				return
			}
		case <-deadline.C:
			break loop
		case <-ctx.Done():
			if parentContext.Err() == nil {
				writeError(w, 503, "native_activity_deadline")
			}
			return
		}
	}
	for {
		select {
		case ev, open := <-sub.C:
			if !open {
				page.Reset = true
				goto done
			}
			accept(ev)
		default:
			goto done
		}
	}
done:
	// A cursor acknowledges only invalidations represented by this fresh sample.
	// Events arriving during it remain queued for the next subscription.
	if err = sample(); err != nil {
		writeError(w, 503, "native_activity_unavailable")
		return
	}
	page.Cursor = activityCursor(epoch, head)
	revision, checkErr := view.catalog.Check(owner, assert)
	if checkErr != nil || revision != sampleRevision || view.catalog.Current() != nil || assert() != nil || !validActivityPage(page) {
		writeError(w, 503, "native_activity_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, page)
}
func (s *Server) commonPeerActivity(w http.ResponseWriter, r *http.Request, owner string) {
	cursor, ok := nativeSessionQuery(r)
	if _, valid := activityPosition(cursor); !ok || !valid || r.PathValue("runtime") != "codex" {
		writeError(w, 400, "invalid_activity_query")
		return
	}
	peer := r.Context().Value(commonPeerSelectionKey{}).(commonPeerSelection)
	if peer.peer.ID == "local" {
		s.commonNativeActivity(w, r, owner)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	runtime, err := s.commonPeerRuntime(r, peer)
	if writeReviewRateLimit(w, err) {
		return
	}
	if err != nil {
		writeError(w, 502, "peer_api_unavailable")
		return
	}
	if !containsCapability(runtime.Capabilities, "session.activity") {
		writeError(w, 501, "activity_unsupported")
		return
	}
	code, raw, err := s.commonPeerRequest(ctx, peer, "GET", runtimeBasePath(runtime.RuntimeID)+"/activity", cursor, nil)
	if err != nil || code != 200 {
		if code == 401 || code == 403 || code == 404 || code == 409 || code == 429 || code == 501 {
			writeError(w, code, "peer_activity_rejected")
		} else {
			writeError(w, 502, "peer_activity_unavailable")
		}
		return
	}
	var page commonActivityPage
	if json.Unmarshal(raw, &page) != nil || !validActivityPage(page) || !sameCommonRuntimeIdentity(page.Runtime, runtime) {
		writeError(w, 502, "peer_contract_unavailable")
		return
	}
	for i := range page.Sessions {
		if !commonPeerRow(&page.Sessions[i].commonSession, runtime, peer.grant) {
			writeError(w, 502, "peer_contract_unavailable")
			return
		}
	}
	if !s.commonPeerCurrent(r) {
		writeError(w, 403, "peer_authority_changed")
		return
	}
	page.Runtime.Capabilities = commonPeerCapabilities(page.Runtime.Capabilities, peer.grant)
	writeJSON(w, 200, page)
}
