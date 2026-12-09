package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Connection is administrator-managed server configuration. Its key is write-only
// over HTTP and must never enter owner journals, model prompts or diagnostics.
type Connection struct {
	Version  int    `json:"version" yaml:"version"`
	Revision string `json:"revision" yaml:"revision"`
	Provider string `json:"provider" yaml:"provider"`
	BaseURL  string `json:"base_url" yaml:"base_url"`
	Model    string `json:"model" yaml:"model"`
	APIKey   string `json:"-" yaml:"api_key,omitempty"`
}

func (c Connection) Configured() bool {
	return c.Provider != "" && c.BaseURL != "" && c.Model != "" && (c.APIKey != "" || c.Provider == "openai-compatible")
}
func (c *Connection) Validate() error {
	if c.Provider == "" && c.BaseURL == "" && c.Model == "" && c.APIKey == "" {
		return nil
	}
	switch c.Provider {
	case "openrouter", "openai", "nvidia", "anthropic", "openai-compatible":
	default:
		return errors.New("Select a supported model provider/protocol")
	}
	if strings.TrimSpace(c.Model) == "" || len(c.Model) > 256 || strings.ContainsFunc(c.Model, unicode.IsControl) {
		return errors.New("A valid model identifier is required")
	}
	if len(c.APIKey) > 8192 || strings.ContainsFunc(c.APIKey, unicode.IsControl) {
		return errors.New("Invalid API key")
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || len(c.BaseURL) > 2048 || strings.ContainsFunc(c.BaseURL, unicode.IsSpace) {
		return errors.New("API base URL must have a host and no credentials, query or fragment")
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return errors.New("API base URL requires HTTPS (HTTP is allowed for loopback services)")
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	return nil
}

type ConnectionError struct{ Code, Message string }

func (e *ConnectionError) Error() string         { return e.Message }
func (e *ConnectionError) EvaluatorCode() string { return e.Code }
func connectionError(code, message string) error { return &ConnectionError{code, message} }

func (s *Service) CompleteConnection(ctx context.Context, c Connection, system, data string, maxTokens int) (Response, error) {
	if err := c.Validate(); err != nil {
		return Response{}, connectionError("invalid_configuration", "Model connection configuration is invalid. Open Settings → Evaluator model connection.")
	}
	if !c.Configured() {
		return Response{}, connectionError("not_configured", "Evaluator model connection is not configured. Open Settings → Evaluator model connection to select a provider, API base URL, model and credential.")
	}
	path := "/chat/completions"
	payload := map[string]any{"model": c.Model, "messages": []Message{{Role: "system", Content: system}, {Role: "user", Content: data}}, "max_tokens": maxTokens}
	if c.Provider == "anthropic" {
		path = "/messages"
		payload = map[string]any{"model": c.Model, "system": system, "messages": []Message{{Role: "user", Content: data}}, "max_tokens": maxTokens}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return Response{}, connectionError("invalid_request", "Unable to encode the model request")
	}
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return Response{}, connectionError("invalid_configuration", "Invalid provider API URL")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Provider == "anthropic" {
		req.Header.Set("x-api-key", c.APIKey)
		req.Header.Set("anthropic-version", "2026-10-21")
	} else if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	response, err := s.credentialClient.Do(req)
	if err != nil {
		return Response{}, connectionError("connection_failed", "Cannot connect securely to the model provider. Check its API URL, TLS trust and network access in Settings.")
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		// Never expose response bodies: gateways may echo credentials or request data.
		switch response.StatusCode {
		case 401, 403:
			return Response{}, connectionError("authentication_failed", "Model provider rejected the credential or access. Update the API key in Settings.")
		case 402:
			return Response{}, connectionError("quota_exhausted", "Model provider reports insufficient credits. Restore provider quota or change the connection in Settings.")
		case 429:
			return Response{}, connectionError("rate_limited", "Model provider rate limit reached. Wait for its limit to reset, then retry, or change the connection in Settings.")
		case 404:
			return Response{}, connectionError("model_unavailable", "Provider endpoint or model was not found. Check API base URL and model in Settings.")
		case 400, 422:
			return Response{}, connectionError("invalid_request", "Provider rejected the model request. Check provider/protocol, API base URL and model in Settings.")
		default:
			return Response{}, connectionError("provider_unavailable", "Model provider is unavailable. Retry after recovery or change the connection in Settings.")
		}
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, MaxResponseBytes+1))
	if err != nil || len(raw) > MaxResponseBytes {
		return Response{}, connectionError("invalid_response", "Model provider response was incomplete or too large")
	}
	var result struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return Response{}, connectionError("invalid_response", "Model provider returned an invalid response. Verify its API protocol in Settings.")
	}
	reply := ""
	if c.Provider == "anthropic" {
		for _, part := range result.Content {
			if part.Type == "text" {
				reply += part.Text
			}
		}
	} else if len(result.Choices) == 1 {
		reply = result.Choices[0].Message.Content
	}
	if strings.TrimSpace(reply) == "" {
		return Response{}, connectionError("invalid_response", "Model provider returned no text. Check model compatibility or output-token availability.")
	}
	if c.APIKey != "" {
		reply = strings.ReplaceAll(reply, c.APIKey, "[redacted credential]")
	}
	return Response{Reply: reply, Model: c.Model, Source: c.Provider, Timestamp: time.Now().UnixMilli()}, nil
}
