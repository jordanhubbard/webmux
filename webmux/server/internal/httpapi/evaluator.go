package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/auth"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/session"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

// Evaluator models have no shell, SSH keys, arbitrary tools or account JWT. Their
// private native client goes through the same owner/runtime/scoped router as an
// external client, including native privacy exclusions and current selections.
func (s *Server) evaluatorFor(owner string) (*evaluator.Engine, error) {
	s.operation.effects.RLock()
	defer s.operation.effects.RUnlock()
	return s.evaluatorForUnderEffectGate(owner)
}

// Caller holds the coordinator effect read gate. Reacquiring that RWMutex
// while a mode-change writer is waiting would deadlock the existing reader.
func (s *Server) evaluatorForUnderEffectGate(owner string) (*evaluator.Engine, error) {
	if !s.coordinatorEnabled() {
		return nil, errors.New("coordinator_disabled")
	}
	s.evaluatorMu.Lock()
	defer s.evaluatorMu.Unlock()
	if e := s.evaluators[owner]; e != nil {
		return e, nil
	}
	if s.evaluators == nil {
		s.evaluators = map[string]*evaluator.Engine{}
	}
	g, err := s.evaluatorNativeGrant(owner)
	if err != nil {
		return nil, err
	}
	grantID, token := g.ID, g.Credential
	handler := s.routes().ServeMux
	api := func(ctx context.Context, method, path string, input, out any) error {
		var body io.Reader
		if input != nil {
			raw, err := json.Marshal(input)
			if err != nil {
				return err
			}
			body = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://webmux.internal"+path, body)
		if err != nil {
			return err
		}
		req.RemoteAddr = "127.0.0.1:0"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(catalogCoverageHeader, "v1")
		w := &evaluatorResponse{header: http.Header{}}
		handler.ServeHTTP(w, req)
		if w.status != 200 && w.status != 202 {
			return fmt.Errorf("native API HTTP %d", w.status)
		}
		return json.Unmarshal(w.body.Bytes(), out)
	}
	authorized := func() bool {
		config, err := auth.LoadConfig(s.store)
		if err != nil {
			return false
		}
		if config.Auth.Mode == "none" {
			return owner == "anonymous"
		}
		for _, u := range config.Auth.Users {
			if u.Username == owner {
				return true
			}
		}
		return false
	}
	observe := func(ctx context.Context, position map[string]uint64) ([]evaluator.Observation, error) {
		if !s.coordinatorEnabled() {
			return nil, errors.New("coordinator_disabled")
		}
		if !authorized() {
			return nil, errors.New("owner authority revoked")
		}
		values := []session.Session{}
		for _, value := range s.sessions.List(owner) {
			if value.State == "connected" && value.ManagedThread == "" { // Managed views share their native task; never steer the TUI as a second agent.
				values = append(values, value)
			}
		}
		sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
		terminalLimit, claudeReserve := 16, 0
		piReserve := min(4, len(s.piProviders(owner)))
		openCodeReserve := min(4, len(s.openCodeProviders(owner)))
		terminalLimit -= piReserve + openCodeReserve
		if profile, _, e := s.claudeProfile(owner); e == nil {
			claudeReserve = min(4, len(profile.SessionIDs))
			if _, _, e = s.codexRuntimeProfile(owner); e == nil {
				terminalLimit -= claudeReserve
			}
		}
		var view plane.View
		_ = s.sessions.WithCoordinationSnapshot(func(all []session.Session) error {
			node, e := s.coordinationNode()
			if e != nil {
				return e
			}
			view, e = s.sessionCoord.service.OwnerView(node, owner, s.coordinationInputs(node, all))
			return e
		})
		observations := []evaluator.Observation{}
		// Bound all task probes together, independent of pane count. Missing or
		// ambiguous proof leaves a target readable without granting write authority.
		subjects := map[string][]string{}
		proposalBindings := map[string]bool{}
		taskProbe, stopTasks := context.WithTimeout(ctx, 3*time.Second)
		defer stopTasks()
		for scanned := 0; scanned < len(values) && len(observations) < terminalLimit; scanned++ {
			v := values[observationIndex(position, "terminals", len(values))]
			text, err := s.sessions.Scrollback(owner, v.ID)
			if err != nil {
				continue
			}
			text = cleanEvaluatorEvidence(terminalReviewText(text, false), 8000)
			text += workerProgressEvidence(view, v)
			logs, logErr := s.sessions.Logs(owner, v.ID, "", 100)
			if logErr == nil && len(logs.Logs) > 0 {
				latest := logs.Logs[len(logs.Logs)-1]
				if f, err := s.sessions.OpenLog(owner, v.ID, latest.Name); err == nil {
					tail, readErr := evaluatorRecordedTail(f, latest.Size, 8000)
					f.Close()
					if readErr == nil {
						text += "\nRecorded transcript tail (not tool timing):\n" + tail
					}
				}
			}
			var native session.CoordinatorTaskEvidence
			if taskProbe.Err() == nil {
				if current, e := s.sessions.ObserveCoordinatorTask(taskProbe, owner, v.ID); e == nil && current.State == "in-progress" {
					native = current
					subjects[current.Runtime+":"+current.NativeSession] = append(subjects[current.Runtime+":"+current.NativeSession], v.ID)
					if coordinationLocal(v) {
						proposalBindings[v.ID] = true
					}
				}
			}
			binding := ""
			probe, stop := context.WithTimeout(ctx, 2*time.Second)
			target, targetErr := s.sessions.EvaluatorTarget(probe, owner, v.ID)
			stop()
			// Codex uses its scoped native API; only Claude needs this guarded local transport.
			if targetErr == nil && target.CLI == "claude" && native.Runtime == "claude" {
				binding = target.Selection
			}
			observations = append(observations, evaluator.Observation{SteeringUnavailable: terminalTaskSteeringReason(binding), BrokerSession: v.ID, Binding: binding, ID: "terminal:" + v.ID, Kind: "terminal", Host: v.Hostname, State: v.State, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Evidence: text, CanSteer: binding != ""})
		}
		// The directory only selects candidates. Fresh native reads establish
		// the actual target/status and authorization; CWD is never write authority.
		if ctx.Err() == nil {
			nativeCtx, stopNative := context.WithTimeout(ctx, 8*time.Second)
			defer stopNative()
			g := serverGrant{ID: grantID, Owner: owner, Kind: sessionClientGrantKind, Credential: token}
			_ = g.Scopes.assign([]string{"session.read", "session.message", "operation.read"})
			_ = g.Runtimes.assign([]string{"codex"})
			r, _ := http.NewRequestWithContext(nativeCtx, "GET", "http://webmux.internal/", nil)
			r.Header.Set("Authorization", "Bearer "+token)
			r = r.WithContext(context.WithValue(r.Context(), sessionClientRouteKey{}, true))
			if view, err := s.commonCodexRuntime(r, owner, g); err == nil {
				assert := s.codexAssertion(r, owner, g, view)
				var inventory codexNativeInventory
				var inventoryErr error
				if live, ok := view.catalog.(codexLoadedCatalog); ok {
					inventory, inventoryErr = live.Loaded(nativeCtx, owner, assert)
				} else {
					inventory, inventoryErr = view.catalog.Inventory(nativeCtx, owner, assert)
				}
				if inventoryErr == nil {
					candidates := []codexNativeThread{}
					for _, page := range inventory.Pages {
						candidates = append(candidates, page...)
					}
					sort.Slice(candidates, func(i, j int) bool { return candidates[i].ID < candidates[j].ID })
					for checked := 0; checked < min(12, len(candidates)) && nativeCtx.Err() == nil && len(observations) < 20-claudeReserve-piReserve-openCodeReserve; checked++ {
						candidate := candidates[observationIndex(position, "codex", len(candidates))]

						base := "/session-access/v1/runtimes/codex/sessions/" + url.PathEscape(candidate.ID)
						var status struct {
							Session commonSession `json:"session"`
						}
						if api(nativeCtx, "GET", base, nil, &status) != nil || (status.Session.NativeStatus != "active" && status.Session.NativeStatus != "idle") {
							continue
						}
						var history commonTranscriptPage
						if api(nativeCtx, "GET", base+"/items", nil, &history) != nil {
							continue
						}
						raw := evaluatorNativeHistory(history.Items, 6000)
						// Native task identity and counters are independent of optional
						// terminal logging. Do not hash observation timestamps as work.
						nativeReady := false
						resumeReady := false
						resumeBinding := ""
						admissionReason := ""
						if adapter, ok := view.catalog.(codexTaskCoordinator); ok && containsCapability(status.Session.Capabilities, "session.task") {
							if proof, e := adapter.CoordinatorTask(nativeCtx, owner, candidate, assert); e == nil {
								metadata := evaluatorNativeTaskMetadata(proof.Metadata)
								metadata["scope"] = proof.Scope
								advice, allowed, reason := s.nativeCoordinatorAdvice(nativeCtx, owner, candidate, proof, assert)
								metadata["coordination"] = advice
								admissionReason = reason
								nativeReady = proof.CanSteer && allowed
								policy, policyErr := s.loadEvaluatorConfiguration()
								resumeReady = policyErr == nil && policy.ResumePausedGoals && proof.CanResumeGoal && allowed
								resumeBinding = proof.ResumeBinding
								if allowed && proof.CanResumeGoal && !resumeReady {
									admissionReason = "Paused-goal resume authorization is disabled in Settings."
								}
								taskJSON, _ := json.Marshal(metadata)
								raw = append(append(raw, []byte("\nNative task metadata (usage counters are not CPU/tool timing):\n")...), taskJSON...)
							}
						}
						binding, reason := nativeTaskSteeringBinding(subjects["codex:"+candidate.ID], containsCapability(status.Session.Capabilities, "session.message"))
						permitted := containsCapability(status.Session.Capabilities, "session.message")
						if (nativeReady || resumeReady) && permitted {
							reason = ""
						} else if permitted && admissionReason != "" {
							reason = admissionReason
						} else if permitted {
							reason = "Native task is inactive or exact-turn evidence is unavailable; observation only."
						}
						observations = append(observations, evaluator.Observation{BrokerSession: binding, SteeringUnavailable: reason, ID: "codex:" + candidate.ID, Kind: "codex", Host: view.runtime.DisplayName, State: status.Session.NativeStatus, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Evidence: cleanEvaluatorEvidence(string(raw), 12000), CanSteer: nativeReady && permitted, CanProposeWork: nativeReady && permitted && binding != "" && proposalBindings[binding], CanResumeGoal: resumeReady && permitted, ResumeGoalBinding: resumeBinding})
					}
				}
			}
		}
		observations = append(observations, s.claudeEvaluatorObservations(ctx, owner, 20-len(observations)-piReserve-openCodeReserve, position)...)
		observations = append(observations, s.piEvaluatorObservations(ctx, owner, 20-len(observations)-openCodeReserve, position)...)
		observations = append(observations, s.openCodeEvaluatorObservations(ctx, owner, 20-len(observations), position)...)
		observations = append(observations, s.workPlacementObservations(ctx, owner, position)...)
		observations = append(observations, s.migrationPlacementObservations(ctx, owner, position, observations)...)
		// Hardware is context for existing work, never a reason to spend model
		// tokens on an idle server. There are at most 30 total observations including placement.
		if len(observations) > 0 {
			if sample := s.hardwareObservation(); sample != nil && sample.Fresh(time.Now()) {
				raw, _ := json.Marshal(sample)
				observations = append(observations, evaluator.Observation{ID: "hardware:local", Kind: "hardware", Host: s.name, State: "fresh", ObservedAt: sample.ObservedAt.Format(time.RFC3339Nano), Evidence: string(raw), CanSteer: false})
			}
			s.attachCoordinationPeers(&view, owner)
			for _, peer := range view.Peers {
				if len(observations) >= 30 {
					break
				}
				if peer.State != "current" || peer.Snapshot == nil {
					raw, _ := json.Marshal(map[string]string{"server_id": peer.Server, "project_id": peer.Project, "state": peer.State, "reason": peer.Reason, "coverage": "Remote context is incomplete; no absence of work, claims or capacity is established."})
					observations = append(observations, evaluator.Observation{ID: "peer:" + peer.Server + ":" + peer.Project, Kind: "peer_project", Host: peer.Node, State: peer.State, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Evidence: string(raw), CanSteer: false})
					continue
				}
				summary := *peer.Snapshot
				// An expired hardware observation conveys no capacity, even
				// when the surrounding project summary is still current.
				if summary.Native != nil && !summary.Native.Fresh(time.Now()) {
					summary.Native = nil
				}
				if summary.Hardware != nil && !summary.Hardware.Fresh(time.Now()) {
					summary.Hardware = nil
				}
				raw, _ := json.Marshal(summary)
				observations = append(observations, evaluator.Observation{ID: "peer:" + peer.Server + ":" + peer.Project, Kind: "peer_project", Host: peer.Node, State: "read-only; absent hardware is unknown", ObservedAt: summary.AuthorityTime.Format(time.RFC3339Nano), Evidence: cleanEvaluatorEvidence(string(raw), 16000), CanSteer: false})
			}
		}
		return observations, nil
	}
	cb := evaluator.Callbacks{Configuration: func(ctx context.Context) (evaluator.Configuration, error) {
		return s.loadReviewerConfiguration()
	}, ObserveWindow: observe, Complete: func(ctx context.Context, mission, data string, settings evaluator.Settings) (string, error) {
		if !authorized() {
			return "", errors.New("owner authority revoked")
		}
		scoped, stop, modeErr := s.coordinatorContext(ctx)
		if modeErr != nil {
			return "", modeErr
		}
		defer stop()
		ctx = scoped
		connection, err := s.loadEvaluatorConnection()
		if err != nil {
			return "", errors.New("model configuration unavailable")
		}
		result, err := s.ai.CompleteConnection(ctx, connection, mission, data, 4096)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return result.Reply, err
	}, Steer: func(ctx context.Context, o evaluator.Observation, message, requestID string) (string, error) {
		s.operation.effects.RLock()
		defer s.operation.effects.RUnlock()
		scoped, stop, modeErr := s.coordinatorContext(ctx)
		if modeErr != nil {
			return "", modeErr
		}
		defer stop()
		ctx = scoped
		if !authorized() {
			return "", errors.New("owner authority revoked")
		}
		configurationCurrent := func() error {
			if o.ConfigurationRevision == "" {
				return nil
			}
			configuration, e := s.loadReviewerConfiguration()
			if e != nil || configuration.Revision != o.ConfigurationRevision {
				return errors.New("model configuration changed during review")
			}
			return nil
		}
		if configurationCurrent() != nil {
			return "", evaluatorRefused("Model configuration changed; the older review will not steer a session.")
		}
		if o.Kind == "migration-placement" || strings.HasPrefix(o.ID, "migration-placement:") {
			if message != evaluator.Interventions["migrate_work"] {
				return "", evaluatorRefused("Only bound migration placement is permitted for this observation.")
			}
			return s.migrateObservedWork(ctx, owner, o, requestID, configurationCurrent)
		}
		if o.Kind == "work-placement" || strings.HasPrefix(o.ID, "work-placement:") {
			if message != evaluator.Interventions["place_work"] {
				return "", evaluatorRefused("Only bounded placement is permitted for this observation.")
			}
			return s.placeObservedWork(ctx, owner, o, configurationCurrent)
		}
		if o.Intervention == "resume_goal" {
			nativeID, ok := nativeTaskReference(o.ID)
			if !ok || !o.CanResumeGoal {
				return "", evaluatorRefused("Goal resume requires an eligible native Codex goal.")
			}
			return s.resumeNativeCoordinatorTask(ctx, owner, nativeID, message, requestID, o.ResumeGoalBinding, configurationCurrent)
		}
		if strings.HasPrefix(o.ID, "claude:") {
			return s.steerNativeCoordinatorSubject(ctx, owner, "claude", strings.TrimPrefix(o.ID, "claude:"), message, requestID, configurationCurrent)
		}
		if strings.HasPrefix(o.ID, "opencode:") {
			return s.steerNativeCoordinatorSubject(ctx, owner, "opencode", strings.TrimPrefix(o.ID, "opencode:"), message, requestID, configurationCurrent)
		}
		if strings.HasPrefix(o.ID, "pi:") {
			return s.steerNativeCoordinatorSubject(ctx, owner, "pi", strings.TrimPrefix(o.ID, "pi:"), message, requestID, configurationCurrent)
		}
		if nativeID, ok := nativeTaskReference(o.ID); ok {
			return s.steerNativeCoordinatorTask(ctx, owner, nativeID, message, requestID, configurationCurrent)
		}
		return s.fencedEvaluatorSteer(ctx, owner, o, message, requestID, func() (string, error) {
			if strings.HasPrefix(o.ID, "terminal:") && o.Binding != "" {
				return s.sessions.SteerEvaluator(ctx, owner, strings.TrimPrefix(o.ID, "terminal:"), o.Binding, message)
			}
			if !strings.HasPrefix(o.ID, "codex:") {
				return "", errors.New("safe steering is unavailable for this provider or binding")
			}
			id := strings.TrimPrefix(o.ID, "codex:")
			base := "/session-access/v1/runtimes/codex/sessions/" + url.PathEscape(id)
			var status struct {
				Session commonSession `json:"session"`
			}
			if err := api(ctx, "GET", base, nil, &status); err != nil {
				return "", err
			}
			if !containsCapability(status.Session.Capabilities, "session.message") {
				return "", errors.New("native message authority unavailable")
			}
			var result json.RawMessage
			err := api(ctx, "POST", base+"/messages", map[string]any{"request_id": requestID, "selection": status.Session.Selection, "message": "WebMux independent evaluator: " + message}, &result)
			return string(result), err
		})
	}}
	e, err := evaluator.New(s.store.Home, owner, cb)
	if err != nil {
		return nil, err
	}
	if err := e.RefreshConfiguration(context.Background()); err != nil {
		return nil, err
	}
	s.evaluators[owner] = e
	return e, nil
}

// evaluatorNativeGrant is trusted coordinator setup; caller holds effects.RLock.
// Its private credential is never a model input or an account credential.
func (s *Server) evaluatorNativeGrant(owner string) (serverGrant, error) {
	if !s.coordinatorEnabled() {
		return serverGrant{}, errors.New("coordinator_disabled")
	}
	hash := sha256.Sum256([]byte(owner))
	grantID := "evaluator-" + hex.EncodeToString(hash[:12])
	token := ""

	if directory, e := s.serverDirectory(); e == nil {
		for _, g := range directory.Grants {
			if g.ID == grantID {
				if !validEvaluatorNativeGrant(g, owner) {
					return serverGrant{}, errors.New("evaluator grant was changed; operator reconciliation required")
				}
				return g, nil
			}
		}
	}
	err := storage.UpdateConfigOrCreate(s.store, "servers.yaml", serverDirectory{Version: 1, Servers: []serverPeer{}, Grants: []serverGrant{}}, func(d *serverDirectory) error {
		if err := validateServerDirectory(*d); err != nil {
			return err
		}
		for _, g := range d.Grants {
			if g.ID == grantID {
				if !validEvaluatorNativeGrant(g, owner) {
					return errors.New("evaluator grant was changed; operator reconciliation required")
				}
				token = g.Credential
				return nil
			}
		}
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return err
		}
		token = hex.EncodeToString(secret[:])
		g := serverGrant{ID: grantID, Owner: owner, Kind: sessionClientGrantKind, Credential: token}
		_ = g.Scopes.assign([]string{"session.read", "session.message", "operation.read"})
		_ = g.Runtimes.assign([]string{"codex"})
		d.Grants = append(d.Grants, g)
		return validateServerDirectory(*d)
	})
	if err != nil {
		return serverGrant{}, err
	}

	g := serverGrant{ID: grantID, Owner: owner, Kind: sessionClientGrantKind, Credential: token}
	_ = g.Scopes.assign([]string{"session.read", "session.message", "operation.read"})
	_ = g.Runtimes.assign([]string{"codex"})
	return g, nil
}

func validEvaluatorNativeGrant(g serverGrant, owner string) bool {
	return g.Kind == sessionClientGrantKind && g.Owner == owner && g.TokenEnv == "" && len(g.Scopes.values()) == 3 && g.Scopes.has("session.read") && g.Scopes.has("session.message") && g.Scopes.has("operation.read") && len(g.Runtimes.values()) == 1 && g.Runtimes.has("codex") && g.ExpiresAt == ""
}

type evaluatorResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *evaluatorResponse) Header() http.Header { return r.header }
func (r *evaluatorResponse) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}
func (r *evaluatorResponse) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = 200
	}
	if r.body.Len()+len(p) > 8<<20 {
		return 0, errors.New("native response limit")
	}
	return r.body.Write(p)
}

// Native items arrive newest first; retaining the byte tail would feed the
// reviewer older items while discarding the latest work or failure.
func cleanEvaluatorEvidence(text string, limit int) string {
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "[webmux-") {
			continue
		}
		kept = append(kept, line)
	}
	text = strings.Join(kept, "\n")
	if len(text) > limit {
		text = strings.ToValidUTF8(text[len(text)-limit:], "")
	}
	return text
}
func (s *Server) registerEvaluator(mux *router) {
	s.registerEvaluatorConfig(mux)
	mux.Handle("GET /api/evaluator/audit", s.protected(false, s.coordinatorHandler(s.evaluatorAudit)))
	mux.Handle("GET /api/evaluator", s.protected(false, s.getEvaluator))
	mux.Handle("POST /api/evaluator/questions", s.protected(false, s.coordinatorHandler(s.evaluatorQuestion)))
	mux.Handle("POST /api/evaluator/intervention", s.protected(false, s.coordinatorHandler(s.evaluatorIntervention)))
}
func (s *Server) getEvaluator(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.coordinatorEnabled() {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"mode": "terminal", "status": "disabled", "mission": evaluator.Mission, "entries": []evaluator.Entry{}, "calls_this_hour": 0, "omitted": 0})
		return
	}
	e, err := s.evaluatorFor(owner)
	if err != nil {
		writeError(w, 503, "Evaluator worker/storage unavailable; operator repair required")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, e.View())
}
func (s *Server) evaluatorQuestion(w http.ResponseWriter, r *http.Request, owner string) {
	var input struct {
		Question string `json:"question"`
	}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	e, err := s.evaluatorFor(owner)
	if err != nil {
		writeError(w, 503, "Evaluator unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err = e.Question(ctx, input.Question); err != nil {
		writeError(w, 409, "Evaluator busy, blocked, or question unavailable; inspect its status")
		return
	}
	writeJSON(w, 200, e.View())
}
func (s *Server) evaluatorIntervention(w http.ResponseWriter, r *http.Request, owner string) {
	var settings evaluator.Settings
	if !decodeEvaluatorJSON(w, r, &settings) {
		return
	}
	e, err := s.evaluatorFor(owner)
	if err != nil {
		writeError(w, 503, "Evaluator worker/storage unavailable")
		return
	}
	if settings.Provider != "" || settings.Model != "" || settings.Key != "" {
		writeError(w, 400, "Model connections are server settings. Use /api/evaluator/config with administrator authentication.")
		return
	}
	if err = e.Recover(settings); err != nil {
		writeError(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, e.View())
}

// StartEvaluators runs without a browser or native terminal attachment. All work
// has finite deadlines; shutdown joins it before provider/session teardown.
func (s *Server) StartEvaluators() {
	if !s.coordinatorEnabled() {
		return
	}
	s.evaluatorMu.Lock()
	if s.evaluatorCancel != nil {
		s.evaluatorMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.evaluatorCancel = cancel
	s.evaluatorDone = make(chan struct{})
	done := s.evaluatorDone
	s.evaluatorMu.Unlock()
	go func() {
		defer close(done)
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			config, err := auth.LoadConfig(s.store)
			if err == nil {
				owners := []string{}
				if config.Auth.Mode == "none" {
					owners = append(owners, "anonymous")
				} else {
					for _, u := range config.Auth.Users {
						owners = append(owners, u.Username)
					}
				}
				for _, owner := range owners {
					if ctx.Err() != nil {
						return
					}
					e, err := s.evaluatorFor(owner)
					if err != nil {
						s.logger.Warn("evaluator unavailable", "owner", owner)
						continue
					}
					cycle, stop := context.WithTimeout(ctx, 90*time.Second)
					e.Tick(cycle)
					stop()
				}
			}
			timer.Reset(30 * time.Second)
		}
	}()
}

func (s *Server) evaluatorAudit(w http.ResponseWriter, r *http.Request, owner string) {
	e, err := s.evaluatorFor(owner)
	if err != nil {
		writeError(w, 503, "Evaluator unavailable")
		return
	}
	f, err := e.OpenAudit()
	if err != nil {
		writeError(w, 503, "Audit unavailable")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeError(w, 503, "Audit unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="evaluator-audit.jsonl"`)
	_, _ = io.CopyN(w, f, info.Size())
}

func decodeEvaluatorJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		jsonError(w, err)
		return false
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, 400, "Invalid JSON request body")
		return false
	}
	return true
}

// Observation timestamps remain in the authorized task API. The review's outer
// observation carries freshness; nested sampling times are not progress and
// must not invalidate successful review coverage on every metadata read.
func evaluatorNativeTaskMetadata(raw json.RawMessage) map[string]any {
	metadata := map[string]any{}
	_ = json.Unmarshal(raw, &metadata)
	delete(metadata, "observed_at")
	if background, ok := metadata["managed_background_terminals"].(map[string]any); ok {
		delete(background, "observed_at")
	}
	return metadata
}
