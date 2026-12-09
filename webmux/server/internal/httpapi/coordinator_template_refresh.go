package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/auth"
)

type managedTemplateRefresh func(context.Context, string, string, string, string, func() error) (bool, error)

type templateRefreshAttempt struct {
	key  string
	done bool
	next time.Time
}

func (s *Server) templateRefreshOwners() ([]string, error) {
	c, err := auth.LoadConfig(s.store)
	if err != nil {
		return nil, err
	}
	if c.Auth.Mode == "none" {
		return []string{"anonymous"}, nil
	}
	owners := make([]string, 0, len(c.Auth.Users))
	for _, u := range c.Auth.Users {
		owners = append(owners, u.Username)
	}
	return owners, nil
}

func (s *Server) managedTemplateMaintenance() func(context.Context) error {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return func(context.Context) error { return nil }
	}
	helper, err := os.Executable()
	if err != nil {
		return func(context.Context) error { return errCodexUnavailable }
	}
	return s.newManagedTemplateMaintenance(helper, refreshManagedCoordinationTemplate, time.Now)
}

// Owned by the session coordination goroutine. Success is remembered only for
// this service incarnation and enrollment revision. Missing ownership records
// and transient failures use bounded backoff; no model or SSH call is involved.
func (s *Server) newManagedTemplateMaintenance(helper string, refresh managedTemplateRefresh, now func() time.Time) func(context.Context) error {
	attempts := map[string]templateRefreshAttempt{}
	return func(ctx context.Context) error {
		if ctx.Err() != nil || !s.coordinatorEnabled() {
			return nil
		}
		node, err := s.coordinationNode()
		if err != nil {
			return errCodexUnavailable
		}
		enabled, err := s.sessionCoord.service.Enabled(node)
		if err != nil {
			return errCodexUnavailable
		}
		if !enabled {
			return nil
		}
		owners, err := s.templateRefreshOwners()
		if err != nil {
			return errCodexUnavailable
		}
		present := map[string]bool{}
		var first error
		for _, owner := range owners {
			present[owner] = true
			p, key, err := s.codexRuntimeProfile(owner)
			if err != nil || !p.AllowMessages || p.NativeUID == nil || *p.NativeUID != uint32(os.Geteuid()) {
				delete(attempts, owner)
				continue
			}
			previous := attempts[owner]
			if previous.key == key && (previous.done || now().Before(previous.next)) {
				continue
			}
			home := filepath.Dir(filepath.Dir(p.SocketPath))
			if p.SocketPath != filepath.Join(home, "app-server-control", "app-server-control.sock") {
				continue
			}
			permit := func() error {
				if ctx.Err() != nil || !s.coordinatorEnabled() {
					return errCodexUnavailable
				}
				fresh, revision, err := s.codexRuntimeProfile(owner)
				if err != nil || revision != key || !fresh.AllowMessages {
					return errCodexUnavailable
				}
				enabled, err := s.sessionCoord.service.Enabled(node)
				if err != nil || !enabled {
					return errCodexUnavailable
				}
				owners, err := s.templateRefreshOwners()
				if err != nil {
					return errCodexUnavailable
				}
				for _, current := range owners {
					if current == owner {
						return nil
					}
				}
				return errCodexUnavailable
			}
			cycle, cancel := context.WithTimeout(ctx, 15*time.Second)
			managed, err := refresh(cycle, p.SocketPath, home, home, helper, permit)
			cancel()
			attempts[owner] = templateRefreshAttempt{key: key, done: managed && err == nil, next: now().Add(time.Minute)}
			if err != nil {
				first = errors.New("managed_coordination_template_refresh_unavailable")
			}
		}
		for owner := range attempts {
			if !present[owner] {
				delete(attempts, owner)
			}
		}
		return first
	}
}
