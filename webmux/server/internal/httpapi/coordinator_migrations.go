package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/auth"
	plane "github.com/jordanhubbard/webmux/server/internal/coordination"
	checkpoint "github.com/jordanhubbard/webmux/server/internal/handoffcheckpoint"
	"github.com/jordanhubbard/webmux/server/internal/handoffpolicy"
)

type migrationRuntime struct {
	mu          sync.Mutex
	gates       map[string]*sync.Mutex
	diagnostics map[string]string
	cursor      int
}
type migrationView struct {
	Plan         plane.MigrationPlan `json:"plan"`
	State        string              `json:"state"`
	Prerequisite string              `json:"prerequisite,omitempty"`
	Message      string              `json:"message,omitempty"`
}

func (s *Server) registerMigrations(mux *router) {
	s.registerManagedSources(mux)
	mux.Handle("GET /api/coordinator/migrations", s.protected(true, s.getMigrations))
	mux.Handle("POST /api/coordinator/migrations", s.protected(true, s.coordinatorHandler(s.proposeMigration)))
	mux.Handle("POST /api/coordinator/migrations/{id}/advance", s.protected(true, s.coordinatorHandler(s.advanceMigration)))
}
func (s *Server) migrationOwnerAuthorized(owner string) bool {
	c, err := auth.LoadConfig(s.store)
	return err == nil && c.Auth.Mode != "none" && c.HasUser(owner) && auth.IsAdmin(c.Auth.Users, owner)
}
func (s *Server) migrationView(owner string, plan plane.MigrationPlan) (migrationView, error) {
	out := migrationView{Plan: plan, State: "proposed"}
	node, err := s.coordinationNode()
	if err != nil {
		return out, err
	}
	task, err := s.sessionCoord.service.MigrationTask(node, owner, plan.Proposal.ID)
	if err != nil {
		return out, err
	}
	if task.Handoff != nil {
		out.State = task.Handoff.State
	}
	s.migrations.mu.Lock()
	out.Prerequisite = s.migrations.diagnostics[owner+"\x00"+plan.Proposal.ID]
	s.migrations.mu.Unlock()
	if out.Prerequisite != "" {
		out.Message = (migrationPrerequisiteError{out.Prerequisite}).Error()
	}
	return out, nil
}
func (s *Server) getMigrations(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected migration query")
		return
	}
	rows, err := s.sessionCoord.service.MigrationPlans(owner)
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	out := []migrationView{}
	for _, plan := range rows {
		v, err := s.migrationView(owner, plan)
		if err != nil {
			s.coordinatorTaskError(w, err)
			return
		}
		out = append(out, v)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"migrations": out})
}
func (s *Server) proposeMigration(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected migration query")
		return
	}
	var input struct {
		Request string `json:"request_id"`
		Session string `json:"session_id"`
		Peer    string `json:"peer_id"`
	}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	if len(input.Request) < 8 || len(input.Request) > 128 || len(input.Session) > 256 || input.Peer == "" {
		writeError(w, 400, "A request ID, native session and approved peer are required")
		return
	}
	rows, err := s.sessionCoord.service.MigrationPlans(owner)
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	for _, plan := range rows {
		if plan.Request == input.Request {
			if input.Session != "codex:"+plan.Proposal.Spec.NativeSession || input.Peer != plan.Proposal.Route.Peer {
				s.coordinatorTaskError(w, plane.ErrTaskConflict)
				return
			}
			view, err := s.migrationView(owner, plan)
			if err != nil {
				s.coordinatorTaskError(w, err)
				return
			}
			writeJSON(w, 200, view)
			return
		}
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	defer stop()
	plan, err := s.proposeManagedMigration(ctx, owner, input.Session, input.Peer, input.Request, false)
	if err != nil {
		s.migrationError(w, err)
		return
	}
	view, err := s.migrationView(owner, plan)
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	writeJSON(w, 202, view)
}
func (s *Server) advanceMigration(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unexpected migration query")
		return
	}
	var input struct{}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	ctx, stop, err := s.coordinatorContext(r.Context())
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, err = s.advanceSourceMigration(ctx, owner, r.PathValue("id"))
	if err != nil {
		s.migrationError(w, err)
		return
	}
	plan, err := s.sessionCoord.service.MigrationPlan(owner, r.PathValue("id"))
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	view, err := s.migrationView(owner, plan)
	if err != nil {
		s.coordinatorTaskError(w, err)
		return
	}
	writeJSON(w, 200, view)
}
func (s *Server) migrationError(w http.ResponseWriter, err error) {
	if writeMigrationPrerequisite(w, err) {
		return
	}
	if errors.Is(err, checkpoint.ErrLimit) {
		writeError(w, 409, "Workspace exceeds checkpoint size or entry limits. Inspect retained migration state before recovery.")
		return
	}
	if errors.Is(err, checkpoint.ErrUnsupported) {
		writeError(w, 409, "Workspace layout or checkpoint data is unsupported. Linked metadata and external object stores are not yet migratable. Inspect the retained migration state before recovery.")
		return
	}
	if errors.Is(err, handoffpolicy.ErrDenied) {
		writeError(w, 409, "Current owner policy or receiver worker configuration does not permit this migration")
		return
	}
	s.coordinatorTaskError(w, err)
}
func (s *Server) migrationPlanGate(owner, id string) *sync.Mutex {
	s.migrations.mu.Lock()
	defer s.migrations.mu.Unlock()
	if s.migrations.gates == nil {
		s.migrations.gates = map[string]*sync.Mutex{}
	}
	key := owner + "\x00" + id
	gate := s.migrations.gates[key]
	if gate == nil {
		gate = &sync.Mutex{}
		s.migrations.gates[key] = gate
	}
	return gate
}
func (s *Server) migrationGuard(ctx context.Context, owner string, plan plane.MigrationPlan) (func() error, error) {
	p := plan.Proposal
	profileCurrent, err := s.migrationProfileGuard(owner)
	if err != nil {
		return nil, err
	}
	policy, err := handoffpolicy.Load(s.store, owner)
	if err != nil || !policy.Allows(p.Route.Peer, false) {
		return nil, handoffpolicy.ErrDenied
	}
	peer, credential, ok := s.handoffSourceConnection(owner, p.Route)
	if !ok {
		return nil, errPeerHandoffScope
	}
	current := func() error {
		if ctx.Err() != nil || !s.coordinatorEnabled() || !s.migrationOwnerAuthorized(owner) {
			return plane.ErrUnauthorized
		}
		if err := profileCurrent(); err != nil {
			return err
		}
		fresh, err := handoffpolicy.Load(s.store, owner)
		if err != nil || fresh.Revision != policy.Revision || !fresh.Allows(p.Route.Peer, false) {
			return handoffpolicy.ErrDenied
		}
		now, secret, ok := s.handoffSourceConnection(owner, p.Route)
		if !ok || now != peer || secret != credential {
			return errPeerHandoffScope
		}
		task, err := s.sessionCoord.service.MigrationTask(p.Source.Node, owner, p.ID)
		if err != nil {
			return err
		}
		if task.Handoff == nil {
			v, err := fresh.ForScope(p.Spec.NativeRevision)
			if err != nil || v.Digest() != p.Policy || p.Automatic && !fresh.Automatic {
				return handoffpolicy.ErrDenied
			}
		}
		return nil
	}
	if err = current(); err != nil {
		return nil, err
	}
	return current, nil
}

// A separate bounded maintenance worker keeps migration IO off the reviewer and
// coordination-message loops. Every effect has its own retained once journal.
func (s *Server) runMigrationMaintenance(ctx context.Context) {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		config, err := auth.LoadConfig(s.store)
		if err == nil && s.coordinatorEnabled() {
			type item struct{ owner, id string }
			items := []item{}
			for _, user := range config.Auth.Users {
				if !auth.IsAdmin(config.Auth.Users, user.Username) {
					continue
				}
				rows, err := s.sessionCoord.service.MigrationPlans(user.Username)
				if err != nil {
					continue
				}
				for _, r := range rows {
					v, err := s.migrationView(user.Username, r)
					if err == nil && !r.ReceiverClosed && v.State != "complete" {
						items = append(items, item{user.Username, r.Proposal.ID})
					}
				}
			}
			if len(items) > 0 {
				var wg sync.WaitGroup
				for i := 0; i < min(2, len(items)); i++ {
					entry := items[s.migrations.cursor%len(items)]
					s.migrations.cursor = (s.migrations.cursor + 1) % len(items)
					wg.Add(1)
					go func() {
						defer wg.Done()
						step, cancel := context.WithTimeout(ctx, 2*time.Minute)
						defer cancel()
						_, _ = s.advanceSourceMigration(step, entry.owner, entry.id)
					}()
				}
				wg.Wait()
			}
		}
		timer.Reset(5 * time.Second)
	}
}

func migrationConfiguration(v ...any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
