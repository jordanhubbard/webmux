package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/coordinationclient"
	"github.com/jordanhubbard/webmux/server/internal/session"
)

const coordinationSnapshotPath = "/api/federation/coordination/snapshot"
const coordinationPeerAge = 30 * time.Second
const coordinationPeerRequestTimeout = 5 * time.Second
const coordinationWorkHeader = "X-WebMux-Work-Offers"
const coordinationNativeContextHeader = "X-WebMux-Native-Project-Context"

type coordinationPeerWireTraceKey struct{}

const (
	peerTLSReady = 1 << iota
	peerIdentityVerified
	peerRequestWritten
	peerResponseStarted
	peerIdentityProofWritten
	peerIdentityHeadersRead
)

type coordinationPeerCache struct {
	policy *coordinationPeerScope // Invalidates preparation across global policy withdrawal.
	scopes map[string]*coordinationPeerScope
	sizes  map[string]int
	total  int
	mu     sync.RWMutex
	values map[string]plane.PeerView
	cursor int // Fair rotation; protected by mu.
}

// Pointer identity distinguishes continuous authorization from a later identical
// mapping. Keeping the key also makes these tokens nonzero-sized allocations.
type coordinationPeerScope struct {
	key         string
	serial      uint64
	lastCurrent time.Time // Start of the request that supplied the cached snapshot, protected by cache.mu.
}

var coordinationPeerScopeSerial atomic.Uint64

func newCoordinationPeerScope(key string) *coordinationPeerScope {
	return &coordinationPeerScope{key: key, serial: coordinationPeerScopeSerial.Add(1)}
}

type coordinationPeerProject struct{ owner, project string }

type coordinationPeerJob struct {
	key, project string
	peer         serverPeer
	token        string
	scope        *coordinationPeerScope
}

// withdraw discards both retained observations and authorization for requests
// already in flight or still preparing their jobs.
func (c *coordinationPeerCache) withdraw() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.policy = newCoordinationPeerScope("policy")
	clear(c.scopes)
	clear(c.values)
	clear(c.sizes)
	c.total, c.cursor = 0, 0
}

func coordinationPeerKey(peer serverPeer, token, project string) string {
	// Changing any authorization/endpoint input invalidates cached observations,
	// including a replaced token_env value. Keys never contain a credential.
	data, _ := json.Marshal(struct {
		Peer                serverPeer
		URL, Token, Project string
		CredentialEpoch     string
	}{peer, peer.URL, token, project, peer.CredentialEpoch})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func (s *Server) coordinationPeerJobs(inputs []plane.MemberInput, retained ...coordinationPeerProject) ([]coordinationPeerJob, error) {
	directory, err := s.serverDirectory()
	if err != nil {
		return nil, err
	}
	jobs := []coordinationPeerJob{}
	seen := map[string]bool{}
	projects := map[string]map[string]bool{}
	// A server-retained independent unit can request its owner's project view
	// without pretending that the original native task is a broker worker.
	for _, p := range retained {
		if !s.federationOwnerAllowed(p.owner) || !plane.ValidProjectSelector(p.project) {
			continue
		}
		if projects[p.owner] == nil {
			projects[p.owner] = map[string]bool{}
		}
		projects[p.owner][p.project] = true
	}
	for _, input := range inputs {
		if input.Active && input.Project != nil {
			if projects[input.Ref.Owner] == nil {
				projects[input.Ref.Owner] = map[string]bool{}
			}
			projects[input.Ref.Owner][input.Project.ID] = true
		}
	}
	loaded := map[string]bool{}
	for _, peer := range directory.Servers {
		if peer.CoordinationOwner == "" || !s.federationOwnerAllowed(peer.CoordinationOwner) || !validNodePin(peer.Identity) {
			continue
		}

		owner := peer.CoordinationOwner
		if !loaded[owner] {
			for _, project := range s.nativePeerProjects(owner) {
				if projects[owner] == nil {
					projects[owner] = map[string]bool{}
				}
				projects[owner][project] = true
			}
			if s.coordinatorEnabled() && s.sessionCoord.service != nil {
				if node, e := s.coordinationNode(); e == nil {
					if units, e := s.sessionCoord.service.PendingOwnerWork(node, owner); e == nil {
						for _, a := range units {
							if a.State != "proposed" || a.PeerOrigin != nil {
								continue
							}
							if projects[owner] == nil {
								projects[owner] = map[string]bool{}
							}
							projects[owner][a.Project] = true
						}
					}
				}
			}
			loaded[owner] = true
		}
		for project := range projects[owner] {
			token := serverCredential(peer.TokenEnv, peer.Credential)
			key := coordinationPeerKey(peer, token, project)
			if !seen[key] {
				jobs = append(jobs, coordinationPeerJob{key: key, project: project, peer: peer, token: token})
				seen[key] = true
			}
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].key < jobs[j].key })
	return jobs, nil
}
func (s *Server) exportCoordinationSnapshot(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.requireCoordinator(w) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	if !ok || !grant.Coordination {
		writeError(w, 403, "This incoming grant does not permit coordination project summaries")
		return
	}
	if r.TLS == nil {
		writeError(w, 403, "Coordination project summaries require end-to-end HTTPS")
		return
	}
	var selector struct {
		Project string `json:"project_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if !decodeJSON(w, r, &selector) {
		return
	}
	if !plane.ValidProjectSelector(selector.Project) {
		writeError(w, 400, "A verified project selector is required")
		return
	}
	var started time.Time
	var inventory, bindings, projection, inputsElapsed, authorityElapsed time.Duration
	var brokerTiming session.CoordinationSnapshotTiming
	if trace := r.Header.Get(coordinationclient.RequestTraceHeader); coordinationclient.ValidRequestTrace(trace) && s.logger.Enabled(r.Context(), slog.LevelDebug) {
		started = time.Now()
		defer func() {
			s.logger.DebugContext(r.Context(), "coordination snapshot export", "trace", trace,
				"inventory_ns", inventory.Nanoseconds(), "bindings_ns", bindings.Nanoseconds(),
				"projection_ns", projection.Nanoseconds(), "broker_lock_wait_ns", brokerTiming.LockWait.Nanoseconds(),
				"broker_clone_ns", brokerTiming.Clone.Nanoseconds(), "input_projection_ns", inputsElapsed.Nanoseconds(),
				"authority_ns", authorityElapsed.Nanoseconds(), "total_ns", time.Since(started).Nanoseconds(),
				"canceled", r.Context().Err() != nil)
		}()
	}
	snapshots, err := s.coordinationSnapshots()
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	own := []session.Session{}
	for _, snapshot := range snapshots {
		if snapshot.Owner == owner {
			own = append(own, snapshot)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	if !started.IsZero() {
		inventory = time.Since(started)
	}
	s.refreshCoordinationBindings(ctx, own)
	if !started.IsZero() {
		bindings = time.Since(started) - inventory
	}
	node, err := s.coordinationNode()
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	var view plane.View
	var work *plane.PeerWorkSnapshot
	var workAt time.Time
	project := func(all []session.Session) error {
		var inputStarted, authorityStarted time.Time
		if !started.IsZero() {
			inputStarted = time.Now()
		}
		inputs := s.coordinationInputs(node, all)
		if !started.IsZero() {
			authorityStarted = time.Now()
			inputsElapsed = authorityStarted.Sub(inputStarted)
		}
		var e error
		view, e = s.sessionCoord.service.OwnerView(node, owner, inputs)
		if e == nil && view.Enabled && grant.CoordinationWork && r.Header.Get(coordinationWorkHeader) == "v1" {
			var offers plane.PeerWorkSnapshot
			offers, workAt, e = s.sessionCoord.service.PeerWorkOffers(node, owner, selector.Project, inputs)
			work = &offers
		}
		if !started.IsZero() {
			authorityElapsed = time.Since(authorityStarted)
		}
		return e
	}
	if started.IsZero() {
		err = s.sessions.WithCoordinationSnapshot(project)
	} else {
		brokerTiming, err = s.sessions.WithCoordinationSnapshotTiming(project)
		projection = time.Since(started) - inventory - bindings
	}
	if err != nil {
		s.coordinationError(w, err)
		return
	}
	// No network/peer aggregation occurs here: cyclic node connections cannot
	// recurse, and grants never transitively share another node's data.
	snapshot := plane.Snapshot(view, node, owner, selector.Project)
	if view.Enabled && r.Header.Get(coordinationNativeContextHeader) == "v1" {
		snapshot.Native = s.nativeProjectContext(ctx, owner, selector.Project)
	}
	if view.Enabled && s.migrationReceiverConfigured(node, owner, selector.Project, grant) {
		snapshot.MigrationReceiver = true
		snapshot.SourceNode = grant.SourceNode
		snapshot.SourceOwner = grant.SourceOwner
	}
	if view.Enabled && (snapshot.MigrationReceiver || len(snapshot.Members) > 0 || snapshot.Native != nil && len(snapshot.Native.Tasks) > 0) {
		snapshot.Hardware = s.hardwareObservation()
	}
	if view.Enabled && grant.CoordinationMessages {
		snapshot.Messaging = true
		snapshot.OverlapNotices = true
		snapshot.SourceNode = grant.SourceNode
		snapshot.SourceOwner = grant.SourceOwner
	}
	if view.Enabled && grant.CoordinationReservations {
		snapshot.Reservations = true
		snapshot.SourceNode = grant.SourceNode
		snapshot.SourceOwner = grant.SourceOwner
	}
	if work != nil {
		snapshot.Work = work
		snapshot.AuthorityTime = workAt
		snapshot.SourceNode, snapshot.SourceOwner = grant.SourceNode, grant.SourceOwner
	}
	writeJSON(w, 200, snapshot)
}
func (s *Server) fetchCoordinationSnapshot(ctx context.Context, job coordinationPeerJob) (snapshot plane.ProjectSnapshot, outcome string) {
	if !validSavedCredential(job.token) {
		return snapshot, "unauthorized"
	}
	target, err := url.Parse(job.peer.URL)
	if err != nil || target.Scheme != "https" {
		return snapshot, "unavailable"
	}
	target.Path = coordinationSnapshotPath
	target.RawPath = ""
	target.RawQuery = ""
	data, _ := json.Marshal(map[string]string{"project_id": job.project})
	request, err := http.NewRequestWithContext(ctx, "POST", target.String(), bytes.NewReader(data))
	if err != nil {
		return snapshot, "unavailable"
	}
	request.Header = nodeScopeHeaders(job.peer, job.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(coordinationNativeContextHeader, "v1")
	if job.peer.CoordinationWork {
		request.Header.Set(coordinationWorkHeader, "v1")
	}
	if s.logger.Enabled(ctx, slog.LevelDebug) {
		var nonce [16]byte
		_, _ = rand.Read(nonce[:])
		trace := hex.EncodeToString(nonce[:])
		started := time.Now()
		var stages atomic.Uint32
		dialCtx := context.WithValue(ctx, coordinationPeerWireTraceKey{}, &stages)
		request = request.WithContext(httptrace.WithClientTrace(dialCtx, &httptrace.ClientTrace{
			GotConn: func(httptrace.GotConnInfo) { stages.Or(peerIdentityVerified) },
			WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					stages.Or(peerRequestWritten)
				}
			},
			GotFirstResponseByte: func() { stages.Or(peerResponseStarted) },
		}))
		request.Header.Set(coordinationclient.RequestTraceHeader, trace)
		defer func() {
			observed := stages.Load()
			s.logger.DebugContext(ctx, "coordination snapshot request", "trace", trace,
				"tls_ready", observed&peerTLSReady != 0, "identity_verified", observed&peerIdentityVerified != 0,
				"request_written", observed&peerRequestWritten != 0, "response_started", observed&peerResponseStarted != 0,
				"outcome", outcome, "members", len(snapshot.Members), "claims", len(snapshot.Claims),
				"elapsed_ns", time.Since(started).Nanoseconds(), "canceled", ctx.Err() != nil)
		}()
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	transport.DialTLSContext = s.nodePeerDialer(job.peer, job.token)
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("coordination redirect refused") }}
	response, err := client.Do(request)
	if err != nil {
		return snapshot, "unavailable"
	}
	defer response.Body.Close()
	if response.StatusCode == 401 || response.StatusCode == 403 {
		return snapshot, "unauthorized"
	}
	if response.StatusCode == 409 {
		return snapshot, "disabled"
	}
	if response.StatusCode != 200 {
		return snapshot, "unavailable"
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 || json.Unmarshal(body, &snapshot) != nil || !snapshot.Valid(job.peer.Identity.NodeID, job.peer.Identity.Owner, job.project) || snapshot.Work != nil && !job.peer.CoordinationWork || snapshot.MigrationReceiver && !job.peer.CoordinationHandoff {
		return plane.ProjectSnapshot{}, "invalid"
	}
	if snapshot.Work != nil || snapshot.MigrationReceiver {
		node, e := s.coordinationNode()
		if e != nil || snapshot.SourceNode != node || snapshot.SourceOwner != job.peer.CoordinationOwner {
			return plane.ProjectSnapshot{}, "invalid"
		}
	}
	if !snapshot.Enabled {
		return snapshot, "disabled"
	}
	return snapshot, "current"
}
func (s *Server) refreshCoordinationPeers(parent context.Context, inputs []plane.MemberInput) error {
	cache := &s.sessionCoord.peers
	cache.mu.RLock()
	policy := cache.policy
	cache.mu.RUnlock()
	node, err := s.coordinationNode()
	if err != nil {
		return err
	}
	enabled, err := s.sessionCoord.service.Enabled(node)
	if err != nil || !enabled {
		cache.withdraw()
		return err
	}
	jobs, err := s.coordinationPeerJobs(inputs)
	if err != nil {
		return err
	}
	cache.mu.Lock()
	if cache.policy != policy {
		cache.mu.Unlock()
		return nil
	}
	if cache.values == nil {
		cache.values = map[string]plane.PeerView{}
		cache.scopes = map[string]*coordinationPeerScope{}
		cache.sizes = map[string]int{}
	}
	keep := map[string]bool{}
	for i, job := range jobs {
		keep[job.key] = true
		if cache.scopes[job.key] == nil {
			cache.scopes[job.key] = newCoordinationPeerScope(job.key)
		}
		jobs[i].scope = cache.scopes[job.key]
	}
	// Invalidate requests even when their first response has not populated a
	// cached value yet. A later reactivation must obtain a fresh observation.
	for key := range cache.scopes {
		if !keep[key] {
			delete(cache.scopes, key)
		}
	}
	for key := range cache.values {
		if !keep[key] {
			cache.total -= cache.sizes[key]
			delete(cache.sizes, key)
			delete(cache.values, key)
		}
	}
	cache.mu.Unlock()
	if len(jobs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	// A bounded batch and rotating cursor keep unavailable nodes from starving
	// other projects. Neither work nor network runs under the broker/ledger lock.
	cache.mu.Lock()
	offset := cache.cursor % len(jobs)
	cache.mu.Unlock()
	queue := make(chan coordinationPeerJob, len(jobs))
	for i := 0; i < len(jobs); i++ {
		queue <- jobs[(offset+i)%len(jobs)]
	}
	close(queue)
	var workers sync.WaitGroup
	var attempted atomic.Int64
	for i := 0; i < min(4, len(jobs)); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for job := range queue {
				if ctx.Err() != nil {
					return
				}
				cache.mu.RLock()
				allowed := cache.policy == policy && cache.scopes[job.key] == job.scope
				cache.mu.RUnlock()
				if !allowed {
					continue
				}
				attempted.Add(1)
				// Anchor remote lease duration before network I/O. Cache authorization
				// uses scope identity independently of this clock observation.
				started := time.Now()
				requestCtx, stop := context.WithTimeout(ctx, coordinationPeerRequestTimeout)
				snapshot, state := s.fetchCoordinationSnapshot(requestCtx, job)
				stop()
				now := time.Now().UTC()
				observation := plane.PeerView{Server: job.peer.ID, Name: job.peer.Name, Node: job.peer.Identity.NodeID, Owner: job.peer.Identity.Owner, Project: job.project, Mode: "read-only", State: state}
				cache.mu.Lock()
				if cache.scopes[job.scope.key] != job.scope {
					cache.mu.Unlock()
					continue
				}
				if state == "unauthorized" || state == "disabled" || state == "invalid" {
					// Every response already in flight belongs to the old scope.
					// New requests can recover without wall-clock ordering checks.
					cache.scopes[job.key] = newCoordinationPeerScope(job.key)
				}
				if state == "current" {
					expires := now.Add(coordinationPeerAge)
					requested := started.UTC()
					observation.Requested = &requested
					observation.Observed = &now
					observation.Expires = &expires
					observation.Snapshot = &snapshot
					job.scope.lastCurrent = started
				} else if old, ok := cache.values[job.key]; ok && state == "unavailable" && old.Expires != nil && now.Before(*old.Expires) && old.Snapshot != nil {
					// An older transport failure cannot invalidate the newer observation.
					if old.State == "current" && started.Before(job.scope.lastCurrent) {
						cache.mu.Unlock()
						continue
					}
					observation = old
					observation.State = "stale"
				}
				encoded, _ := json.Marshal(observation.Snapshot)
				cache.total -= cache.sizes[job.key]
				cache.sizes[job.key] = len(encoded)
				cache.total += len(encoded)
				cache.values[job.key] = observation
				// Bound untrusted remote context independently of the local ledger.
				for cache.total > 16<<20 {
					oldest := ""
					var when time.Time
					for key, value := range cache.values {
						if value.Snapshot != nil && value.Observed != nil && (oldest == "" || value.Observed.Before(when)) {
							oldest = key
							when = *value.Observed
						}
					}
					if oldest == "" {
						break
					}
					value := cache.values[oldest]
					value.Snapshot = nil
					value.State = "unavailable"
					value.Reason = "cache-capacity"
					cache.values[oldest] = value
					cache.total -= cache.sizes[oldest]
					cache.sizes[oldest] = 0
				}
				cache.mu.Unlock()
			}
		}()
	}
	workers.Wait()
	cache.mu.Lock()
	cache.cursor = (offset + max(1, int(attempted.Load()))) % len(jobs)
	cache.mu.Unlock()
	return nil
}
func (s *Server) attachCoordinationPeers(view *plane.View, owner string) {
	if !view.Enabled {
		return
	}
	inputs := []plane.MemberInput{}
	if view.Self != nil {
		inputs = append(inputs, view.Self.MemberInput)
	} else {
		for _, member := range view.Members {
			inputs = append(inputs, member.MemberInput)
		}
	}
	jobs, err := s.coordinationPeerJobs(inputs)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	cache := &s.sessionCoord.peers
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	budget := 3 << 20
	for _, job := range jobs {
		if job.peer.CoordinationOwner != owner {
			continue
		}
		observation, ok := cache.values[job.key]
		if !ok {
			observation = plane.PeerView{Server: job.peer.ID, Name: job.peer.Name, Node: job.peer.Identity.NodeID, Owner: job.peer.Identity.Owner, Project: job.project, Mode: "read-only", State: "pending"}
		}
		if observation.Expires != nil && !now.Before(*observation.Expires) {
			observation.State = "unavailable"
			observation.Snapshot = nil
		}
		if observation.Snapshot != nil {
			encoded, _ := json.Marshal(observation.Snapshot)
			if len(encoded) > budget {
				observation.Snapshot = nil
				observation.State = "unavailable"
				observation.Reason = "view-capacity"
			} else {
				budget -= len(encoded)
			}
		}
		view.Peers = append(view.Peers, observation)
	}
}

// Claim context is assembled outside the broker/ledger lock. Agents cannot
// nominate a source, account mapping, snapshot, route or source clock.
func (s *Server) coordinationClaimPeers(owner string, inputs []plane.MemberInput) []plane.ClaimPeer {
	own := []plane.MemberInput{}
	for _, input := range inputs {
		if input.Ref.Owner == owner {
			own = append(own, input)
		}
	}
	jobs, err := s.coordinationPeerJobs(own)
	if err != nil {
		unavailable := []plane.ClaimPeer{}
		seen := map[string]bool{}
		for _, input := range own {
			if input.Project != nil && !seen[input.Project.ID] {
				unavailable = append(unavailable, plane.ClaimPeer{State: "unavailable", Project: input.Project.ID})
				seen[input.Project.ID] = true
			}
		}
		return unavailable
	}
	out := []plane.ClaimPeer{}
	cache := &s.sessionCoord.peers
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	now := time.Now().UTC()
	for _, job := range jobs {
		peer := plane.ClaimPeer{Node: job.peer.Identity.NodeID, Owner: job.peer.Identity.Owner, Project: job.project, State: "pending"}
		if view, ok := cache.values[job.key]; ok {
			peer.State = view.State
			peer.Snapshot = view.Snapshot
			if view.Requested != nil {
				peer.Started = *view.Requested
			}
			if view.Expires != nil {
				peer.Expires = *view.Expires
			}
			if peer.State == "current" && (peer.Started.IsZero() || !now.Before(peer.Expires)) {
				peer.State = "unavailable"
			}
			if job.peer.CoordinationMessages && peer.Snapshot != nil {
				peer.Route = &plane.RemoteRoute{Project: job.project, Peer: job.peer.ID, Node: peer.Node, Owner: peer.Owner, TLSKey: job.peer.Identity.TLSKey, Epoch: peer.Snapshot.HistoryEpoch}
			}
		}
		out = append(out, peer)
	}
	return out
}
