package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/ai"
	"github.com/jordanhubbard/webmux/server/internal/evaluator"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

const evaluatorConfigFile = "evaluator.yaml"

// Reviewer policy belongs to WebMux, independently of the provider transport.
// Inline fields preserve existing file-managed evaluator.yaml installations.
type evaluatorServerConfiguration struct {
	ResumePausedGoals bool `json:"resume_paused_goals" yaml:"resume_paused_goals,omitempty"`
	ai.Connection     `yaml:",inline"`
	ModelCallsPerHour int `json:"model_calls_per_hour" yaml:"model_calls_per_hour,omitempty"`
}

func (c *evaluatorServerConfiguration) validate() error {
	if c.ModelCallsPerHour == 0 {
		c.ModelCallsPerHour = evaluator.ModelCallsPerHour
	}
	if c.ModelCallsPerHour < 1 || c.ModelCallsPerHour > evaluator.MaxModelCallsPerHour {
		return errors.New("Model calls per hour must be an integer from 1 to 120")
	}
	return c.Connection.Validate()
}
func evaluatorServerRevision(c evaluatorServerConfiguration) string {
	revision := evaluatorConnectionRevision(c.Connection)
	if c.ModelCallsPerHour == evaluator.ModelCallsPerHour && !c.ResumePausedGoals {
		return revision
	}
	raw, _ := json.Marshal([]any{revision, c.ModelCallsPerHour, c.ResumePausedGoals})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type evaluatorConnectionView struct {
	ResumePausedGoals bool   `json:"resume_paused_goals"`
	ModelCallsPerHour int    `json:"model_calls_per_hour"`
	Version           int    `json:"version"`
	Revision          string `json:"revision"`
	Provider          string `json:"provider"`
	BaseURL           string `json:"base_url"`
	Model             string `json:"model"`
	KeyConfigured     bool   `json:"key_configured"`
	Configured        bool   `json:"configured"`
}

func connectionView(c evaluatorServerConfiguration) evaluatorConnectionView {
	return evaluatorConnectionView{c.ResumePausedGoals, c.ModelCallsPerHour, c.Version, c.Revision, c.Provider, c.BaseURL, c.Model, c.APIKey != "", c.Configured()}
}
func (s *Server) loadEvaluatorConnection() (ai.Connection, error) {
	c, err := s.loadEvaluatorConfiguration()
	return c.Connection, err
}
func (s *Server) loadEvaluatorConfiguration() (evaluatorServerConfiguration, error) {
	var c evaluatorServerConfiguration
	err := s.store.ReadConfig(evaluatorConfigFile, &c)
	if errors.Is(err, fs.ErrNotExist) {
		return evaluatorServerConfiguration{Connection: ai.Connection{Version: 1, Revision: "unconfigured"}, ModelCallsPerHour: evaluator.ModelCallsPerHour}, nil
	}
	if err != nil {
		return c, err
	}
	if c.Version == 0 {
		c.Version = 1
	}
	if c.Version != 1 {
		return c, errors.New("unsupported model connection configuration version")
	}
	if err = c.validate(); err != nil {
		return c, err
	}
	c.Revision = evaluatorServerRevision(c)
	return c, nil
}
func evaluatorConnectionRevision(c ai.Connection) string {
	if (c.Revision == "" || c.Revision == "unconfigured") && c.Provider == "" && c.BaseURL == "" && c.Model == "" && c.APIKey == "" {
		return "unconfigured"
	}
	// Include connection contents so file-managed changes are noticed even when
	// the operator does not supply or change an API revision field.
	raw, _ := json.Marshal([]any{c.Version, c.Revision, c.Provider, c.BaseURL, c.Model, c.APIKey})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (s *Server) registerEvaluatorConfig(mux *router) {
	mux.Handle("GET /api/evaluator/guidance", s.protected(true, s.getEvaluatorGuidance))
	mux.Handle("PUT /api/evaluator/guidance", s.protected(true, s.putEvaluatorGuidance))
	mux.Handle("GET /api/evaluator/config", s.protected(true, s.getEvaluatorConfig))
	mux.Handle("PUT /api/evaluator/config", s.protected(true, s.putEvaluatorConfig))
	mux.Handle("POST /api/evaluator/config/test", s.protected(true, s.testEvaluatorConfig))
}
func (s *Server) getEvaluatorConfig(w http.ResponseWriter, r *http.Request, owner string) {
	c, err := s.loadEvaluatorConfiguration()
	if err != nil {
		writeError(w, 503, "Evaluator model configuration cannot be read; repair evaluator.yaml")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, connectionView(c))
}
func (s *Server) putEvaluatorConfig(w http.ResponseWriter, r *http.Request, owner string) {
	var input struct {
		ResumePausedGoals *bool   `json:"resume_paused_goals"`
		ModelCallsPerHour *int    `json:"model_calls_per_hour"`
		Provider          string  `json:"provider"`
		BaseURL           string  `json:"base_url"`
		Model             string  `json:"model"`
		APIKey            *string `json:"api_key"`
		ClearKey          bool    `json:"clear_api_key"`
		Revision          *string `json:"revision"`
	}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	if input.ClearKey && input.APIKey != nil {
		writeError(w, 400, "Choose either replacement or removal of the API key")
		return
	}
	if input.ModelCallsPerHour != nil && (*input.ModelCallsPerHour < 1 || *input.ModelCallsPerHour > evaluator.MaxModelCallsPerHour) {
		writeError(w, 400, "Model calls per hour must be an integer from 1 to 120")
		return
	}
	s.operation.effects.Lock()
	defer s.operation.effects.Unlock()
	var updated evaluatorServerConfiguration
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		writeError(w, 503, "Cannot allocate configuration revision")
		return
	}
	err := storage.UpdateConfigOrCreate(s.store, evaluatorConfigFile, evaluatorServerConfiguration{Connection: ai.Connection{Version: 1, Revision: "unconfigured"}}, func(c *evaluatorServerConfiguration) error {
		if c.Version == 0 {
			c.Version = 1
		}
		if err := c.validate(); err != nil {
			return err
		}
		if input.Revision != nil && *input.Revision != evaluatorServerRevision(*c) {
			return errors.New("configuration_changed")
		}
		next := evaluatorServerConfiguration{Connection: ai.Connection{Version: 1, Revision: hex.EncodeToString(random[:]), Provider: input.Provider, BaseURL: input.BaseURL, Model: input.Model, APIKey: c.APIKey}, ModelCallsPerHour: c.ModelCallsPerHour, ResumePausedGoals: c.ResumePausedGoals}
		if input.ResumePausedGoals != nil {
			next.ResumePausedGoals = *input.ResumePausedGoals
		}
		if input.ModelCallsPerHour != nil {
			next.ModelCallsPerHour = *input.ModelCallsPerHour
		}
		if input.APIKey != nil {
			next.APIKey = *input.APIKey
		}
		if input.ClearKey {
			next.APIKey = ""
		}
		if err := next.validate(); err != nil {
			return err
		}
		// A retained credential is bound to its previously approved origin/protocol.
		if c.APIKey != "" && input.APIKey == nil && !input.ClearKey && (next.Provider != c.Provider || next.BaseURL != c.BaseURL) {
			return errors.New("Changing provider or API URL requires a replacement key or explicit removal of the existing key")
		}
		*c = next
		updated = next
		updated.Revision = evaluatorServerRevision(next)
		return nil
	})
	if err != nil {
		if err.Error() == "configuration_changed" {
			writeError(w, 409, "Configuration changed; reload before saving")
		} else {
			writeError(w, 400, err.Error())
		}
		return
	}
	// Workers read the server file on every cycle and on startup. Refresh cached
	// workers now without waiting for the next observation timer or resetting budgets.
	s.evaluatorMu.Lock()
	workers := []*evaluator.Engine{}
	for _, e := range s.evaluators {
		workers = append(workers, e)
	}
	s.evaluatorMu.Unlock()
	for _, e := range workers {
		if err := e.RefreshConfiguration(r.Context()); err != nil {
			s.logger.Warn("evaluator will refresh configuration on next cycle")
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, connectionView(updated))
}
func (s *Server) testEvaluatorConfig(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.requireCoordinator(w) {
		return
	}
	var input struct{}
	if !decodeEvaluatorJSON(w, r, &input) {
		return
	}
	c, err := s.loadEvaluatorConnection()
	if err != nil {
		writeError(w, 503, "Evaluator model configuration cannot be read")
		return
	}
	scope, release, modeErr := s.coordinatorContext(r.Context())
	if modeErr != nil {
		writeError(w, 409, "Agent coordinator mode is disabled")
		return
	}
	defer release()
	ctx, cancel := context.WithTimeout(scope, 80*time.Second)
	defer cancel()
	_, err = s.ai.CompleteConnection(ctx, c, "Connection test only. Reply with OK. You have no tools or session access.", "Verify the configured connection.", 256)
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		var provider *ai.ConnectionError
		if errors.As(err, &provider) {
			writeJSON(w, 200, map[string]any{"ok": false, "code": provider.Code, "message": provider.Message, "revision": c.Revision})
			return
		}
		writeError(w, 503, "Connection test unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "code": "connected", "message": "Model connection verified. Evaluator workers use this saved connection without restarting coding sessions.", "provider": c.Provider, "model": c.Model, "revision": c.Revision})
}
