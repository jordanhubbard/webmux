package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/auth"
	native "github.com/jordanhubbard/webmux/server/internal/clauderuntime"
)

const claudeProfileFile = "claude-runtime.yaml"

type claudeRuntimeProfile struct {
	Version       int      `json:"version" yaml:"version"`
	Enabled       bool     `json:"enabled" yaml:"enabled"`
	Owner         string   `json:"owner" yaml:"owner"`
	UID           uint32   `json:"native_uid" yaml:"native_uid"`
	ConfigDir     string   `json:"config_directory" yaml:"config_directory"`
	SessionIDs    []string `json:"session_ids" yaml:"session_ids"`
	AllowMessages bool     `json:"allow_advice" yaml:"allow_advice"`
}

func (p claudeRuntimeProfile) enrollment() native.Enrollment {
	return native.Enrollment{Owner: p.Owner, UID: p.UID, ConfigDir: p.ConfigDir, SessionIDs: p.SessionIDs, AllowMessages: p.AllowMessages}
}
func (s *Server) claudeProfile(owner string) (claudeRuntimeProfile, string, error) {
	var p claudeRuntimeProfile
	if err := s.store.ReadConfig(claudeProfileFile, &p); err != nil {
		return p, "", err
	}
	if p.Version != 1 || !p.Enabled || p.Owner != owner {
		return p, "", errors.New("claude_not_enrolled")
	}
	revision, err := s.nativeSessionHash("claude-enrollment/v1", p)
	return p, revision, err
}
func (s *Server) claudeCatalog(ctx context.Context, owner string) (*native.Catalog, claudeRuntimeProfile, func() error, error) {
	p, revision, err := s.claudeProfile(owner)
	if err != nil {
		return nil, p, nil, err
	}
	assert := func() error {
		if ctx.Err() != nil || !s.coordinatorEnabled() {
			return errors.New("coordinator_disabled")
		}
		_, current, e := s.claudeProfile(owner)
		if e != nil || current != revision {
			return errors.New("claude_enrollment_changed")
		}
		accounts, e := auth.LoadConfig(s.store)
		if e != nil {
			return e
		}
		if accounts.Auth.Mode == "none" {
			if owner == "anonymous" {
				return nil
			}
			return errors.New("owner_revoked")
		}
		for _, user := range accounts.Auth.Users {
			if user.Username == owner {
				return nil
			}
		}
		return errors.New("owner_revoked")
	}
	if assert() != nil {
		return nil, p, nil, errors.New("claude_owner_unavailable")
	}
	catalog, err := native.New(p.enrollment())
	return catalog, p, assert, err
}
func (s *Server) registerClaudeCoordinator(mux *router) {
	mux.Handle("GET /api/coordinator/claude/config", s.protected(true, s.getClaudeCoordinatorConfig))
	mux.Handle("PUT /api/coordinator/claude/config", s.protected(true, s.putClaudeCoordinatorConfig))
	mux.Handle("GET /api/coordinator/claude/sessions", s.protected(false, s.coordinatorHandler(s.getClaudeCoordinatorSessions)))
	mux.Handle("GET /api/coordinator/claude/sessions/{id}/logs", s.protected(false, s.coordinatorHandler(s.getClaudeCoordinatorLogs)))
}
func (s *Server) getClaudeCoordinatorConfig(w http.ResponseWriter, r *http.Request, owner string) {
	var p claudeRuntimeProfile
	if err := s.store.ReadConfig(claudeProfileFile, &p); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			writeError(w, 503, "Native Claude configuration is unreadable.")
			return
		}
		home, _ := os.UserHomeDir()
		p = claudeRuntimeProfile{Version: 1, Owner: owner, UID: uint32(os.Geteuid()), ConfigDir: filepath.Join(home, ".claude"), SessionIDs: []string{}}
	}
	// Administrator configuration is visible in Terminal mode, but never activates
	// a native capability or worker there. Peer keys are not configuration fields.
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"profile": p, "supported": runtime.GOOS == "linux", "mode_active": s.coordinatorEnabled(), "scope": "conversation_advice", "native_version": "2.1.339"})
}
func (s *Server) putClaudeCoordinatorConfig(w http.ResponseWriter, r *http.Request, owner string) {
	var p claudeRuntimeProfile
	if !decodeEvaluatorJSON(w, r, &p) {
		return
	}
	if runtime.GOOS != "linux" {
		writeError(w, 409, "Native Claude advice is not qualified on this platform.")
		return
	}
	if p.Version != 1 || p.UID != uint32(os.Geteuid()) {
		writeError(w, 400, "Enrollment must use version 1 and the service OS user.")
		return
	}
	accounts, err := auth.LoadConfig(s.store)
	known := false
	if err == nil {
		if accounts.Auth.Mode == "none" {
			known = p.Owner == "anonymous"
		} else {
			for _, user := range accounts.Auth.Users {
				known = known || user.Username == p.Owner
			}
		}
	}
	if !known {
		writeError(w, 400, "Select an existing WebMux account for native session ownership.")
		return
	}
	if p.Enabled {
		if _, err := native.New(p.enrollment()); err != nil {
			writeError(w, 400, "Cannot enroll Claude: verify the configuration directory, native UID, explicit session IDs and private file/directory permissions.")
			return
		}
	}
	s.operation.effects.Lock()
	defer s.operation.effects.Unlock()
	if err := s.store.WriteConfig(claudeProfileFile, p); err != nil {
		s.internalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, p)
}
func (s *Server) getClaudeCoordinatorSessions(w http.ResponseWriter, r *http.Request, owner string) {
	ctx, stop := context.WithTimeout(r.Context(), 3*time.Second)
	defer stop()
	catalog, p, assert, err := s.claudeCatalog(ctx, owner)
	if err != nil {
		writeError(w, 503, "Claude native sessions are not enrolled or their authority is unavailable.")
		return
	}
	rows := []native.Snapshot{}
	partial := false
	for _, id := range p.SessionIDs {
		snapshot, e := catalog.Read(ctx, owner, id, assert)
		if e != nil {
			partial = true
			continue
		}
		rows = append(rows, snapshot)
	}
	if assert() != nil {
		writeError(w, 409, "Claude enrollment or owner authority changed.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"sessions": rows, "partial": partial, "scope": "conversation_advice", "allow_advice": p.AllowMessages})
}
func (s *Server) getClaudeCoordinatorLogs(w http.ResponseWriter, r *http.Request, owner string) {
	if r.URL.RawQuery != "" {
		writeError(w, 400, "Unknown native log query.")
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 3*time.Second)
	defer stop()
	catalog, _, assert, err := s.claudeCatalog(ctx, owner)
	if err != nil {
		writeError(w, 503, "Claude enrollment unavailable.")
		return
	}
	snapshot, err := catalog.Read(ctx, owner, r.PathValue("id"), assert)
	if err != nil {
		writeError(w, 404, "Native session unavailable.")
		return
	}
	history, err := catalog.History(ctx, owner, snapshot, assert)
	if err != nil {
		writeError(w, 503, "Native logs unreadable or authority changed.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-WebMux-Log-Available", strconv.FormatBool(history.Available))
	w.Header().Set("X-WebMux-Log-Truncated", strconv.FormatBool(history.Truncated))
	writeJSON(w, 200, history)
}
