package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/jordanhubbard/webmux/server/internal/evaluator"
)

const evaluatorGuidanceFile = "AGENTS.md"

type evaluatorGuidanceView struct {
	Content        string `json:"content"`
	Revision       string `json:"revision"`
	Path           string `json:"path"`
	DefaultContent string `json:"default_content"`
}

func guidanceView(content string) evaluatorGuidanceView {
	return evaluatorGuidanceView{Content: content, Revision: evaluatorDigest(content), Path: "config/AGENTS.md", DefaultContent: evaluator.DefaultGuidance}
}

func (s *Server) loadEvaluatorGuidance() (evaluatorGuidanceView, error) {
	content, err := s.store.ReadTextConfig(evaluatorGuidanceFile, evaluator.MaxGuidanceBytes)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(s.store.ConfigPath(evaluatorGuidanceFile)); errors.Is(statErr, os.ErrNotExist) {
			content, err = evaluator.DefaultGuidance, nil
		}
	}
	if err != nil {
		return evaluatorGuidanceView{}, err
	}
	if err = evaluator.ValidateGuidance(content); err != nil {
		return evaluatorGuidanceView{}, err
	}
	return guidanceView(content), nil
}

// Model connection and guidance are independent editable documents, but one
// review revision fences both. Editing either invalidates an in-flight decision.
func (s *Server) loadReviewerConfiguration() (evaluator.Configuration, error) {
	c, err := s.loadEvaluatorConfiguration()
	if err != nil {
		return evaluator.Configuration{}, err
	}
	g, err := s.loadEvaluatorGuidance()
	if err != nil {
		return evaluator.Configuration{}, err
	}
	return evaluator.Configuration{Revision: evaluatorDigest(c.Revision + "\n" + g.Revision), Provider: c.Provider, Model: c.Model, Configured: c.Configured(), ModelCallsPerHour: c.ModelCallsPerHour, Guidance: g.Content}, nil
}

func (s *Server) getEvaluatorGuidance(w http.ResponseWriter, r *http.Request, owner string) {
	g, err := s.loadEvaluatorGuidance()
	if err != nil {
		writeError(w, 503, "Steering guidance cannot be read; repair config/AGENTS.md")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, g)
}

func (s *Server) putEvaluatorGuidance(w http.ResponseWriter, r *http.Request, owner string) {
	var input struct {
		Content  *string `json:"content"`
		Revision *string `json:"revision"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4*evaluator.MaxGuidanceBytes+1024))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF || input.Content == nil {
		writeError(w, 400, "Expected guidance content and optional current revision")
		return
	}
	if err := evaluator.ValidateGuidance(*input.Content); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	s.operation.effects.Lock()
	defer s.operation.effects.Unlock()
	err := s.store.UpdateTextConfig(evaluatorGuidanceFile, evaluator.MaxGuidanceBytes, evaluator.DefaultGuidance, func(current string) (string, error) {
		if input.Revision != nil && *input.Revision != evaluatorDigest(current) {
			return "", errors.New("guidance_changed")
		}
		return *input.Content, nil
	})
	if err != nil {
		if err.Error() == "guidance_changed" {
			writeError(w, 409, "Steering guidance changed; reload before saving")
		} else {
			writeError(w, 503, "Cannot save steering guidance; repair the server configuration store")
		}
		return
	}
	s.refreshReviewerConfiguration(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, guidanceView(*input.Content))
}

func (s *Server) refreshReviewerConfiguration(ctx context.Context) {
	s.evaluatorMu.Lock()
	workers := []*evaluator.Engine{}
	for _, worker := range s.evaluators {
		workers = append(workers, worker)
	}
	s.evaluatorMu.Unlock()
	for _, worker := range workers {
		if err := worker.RefreshConfiguration(ctx); err != nil {
			s.logger.Warn("reviewer will refresh steering guidance on its next cycle")
		}
	}
}
